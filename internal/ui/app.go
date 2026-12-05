//go:build windows

package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"github.com/mevdschee/scan4win/internal/config"
	"github.com/mevdschee/scan4win/internal/demo"
	"github.com/mevdschee/scan4win/internal/device"
	"github.com/mevdschee/scan4win/internal/scan"
	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"
)

const (
	appName = "scan4win"
	repoURL = "https://github.com/mevdschee/scan4win"
	author  = "Maurits van der Schee"
	iconId  = 1 // RT_GROUP_ICON "#1" in winres/winres.json

	windowClass = "scan4win"

	maxDevices = 32 // in the menu
)

// Menu, toolbar and accelerator commands. The devices, the sources and so on
// follow each other, as their menus need.
const (
	cmdNew uint16 = 0x9000 + iota
	cmdImport
	cmdSave
	cmdSaveAs
	cmdExit
	cmdUndo
	cmdRedo
	cmdCopy
	cmdDelete
	cmdMoveUp
	cmdMoveDown
	cmdTurnLeft
	cmdTurnRight
	cmdCrop
	cmdCorners
	cmdPrevious
	cmdNext
	cmdScan
	cmdRefresh
	cmdAuto
	cmdCancel
	cmdApply
	cmdHelp
	cmdUpdate
	cmdAbout
	cmdDevice   // the menu of the Device button
	cmdSettings // the menu of the Settings button
	cmdDeviceFirst
	cmdSourceFirst = cmdDeviceFirst + maxDevices
	cmdDPIFirst    = cmdSourceFirst + 4 // as many as config.Resolutions
	cmdModeFirst   = cmdDPIFirst + 8    // as many as scan.Modes
	cmdPaperAuto   = cmdModeFirst + 4
	cmdPaperFirst  = cmdPaperAuto + 1 // as many as scan.Papers
	cmdLast        = cmdPaperFirst + 12
)

// Options are the command line arguments.
type Options struct {
	Demo  bool     // a scanner and a webcam that are made up, and no settings
	Files []string // to import
}

// tool is what the mouse does on the page.
type tool int

const (
	toolNone tool = iota
	toolCrop
	toolCorners
)

// App is the main window with its document.
type App struct {
	wnd     *ui.Main
	bar     *Toolbar
	strip   *Strip
	view    *Canvas
	menu    win.HMENU
	cfg     *config.Settings
	cfgDir  string
	version string
	opts    Options

	system  device.System
	devices []device.Device
	looking bool // for devices

	doc   scan.Document
	dirty bool   // the document is not saved as it is
	path  string // the file it was saved in
	saved int    // with how many pages
	tool  tool

	live *live // the webcam that is on, nil for none

	job     context.CancelFunc // stops the scan or the import that runs, nil for none
	status  string             // what it tells
	making  int                // pictures of the webcam that become pages
	closing bool               // close the window when all of that is done

	mu    sync.Mutex
	queue []func() // what other goroutines ask to do here, see post

	dpi   int     // of the screen the window is on
	font  uintptr // of the toolbar and of what is drawn
	title string
}

const (
	wmStart = co.WM(wmUser + 100) // the window is up
	wmQueue = co.WM(wmUser + 101) // there is something in the queue
)

// Run shows the main window and returns the exit code.
func Run(version string, opts Options) int {
	a := &App{version: version, opts: opts, dpi: 96, system: realSystem{}}
	a.cfgDir, _ = config.Dir()
	a.cfg = config.Default()
	if opts.Demo {
		a.system = demo.System{}
	} else {
		a.cfg = config.Load(a.cfgDir)
	}
	initTheme()

	a.menu = a.buildMenu()
	a.wnd = ui.NewMain(ui.OptsMain().
		ClassName(windowClass).
		Title(appName).
		ClassIconId(iconId).
		ClassBrush(win.HBRUSH(0)).
		Menu(a.menu).
		AccelTable(accelerators()).
		Size(ui.Dpi(900, 680)).
		CmdShow(a.showCommand()).
		Style(co.WS_OVERLAPPEDWINDOW | co.WS_CLIPCHILDREN))
	a.bar = newToolbar(a.wnd, a)
	a.strip = newStrip(a.wnd, a)
	a.view = newCanvas(a.wnd, a)
	a.events()
	return a.wnd.RunAsMain()
}

// post runs a function on the thread of the window, later. It does not wait for
// it, so a goroutine that is waited for can call it.
func (a *App) post(f func()) {
	a.mu.Lock()
	a.queue = append(a.queue, f)
	a.mu.Unlock()
	a.wnd.Hwnd().PostMessage(wmQueue, 0, 0)
}

// ---- menus ----

// menuOf makes a menu of items: a command and its text, a menu and its
// text, or nil for a line.
func menuOf(items ...any) win.HMENU {
	m, _ := win.CreatePopupMenu()
	for i := 0; i < len(items); i++ {
		switch item := items[i].(type) {
		case uint16:
			i++
			appendMenu(m, mfString, uintptr(item), items[i].(string))
		case win.HMENU:
			i++
			appendMenu(m, mfPopup, uintptr(item), items[i].(string))
		default:
			appendMenu(m, mfSeparator, 0, "")
		}
	}
	return m
}

func (a *App) buildMenu() win.HMENU {
	bar, _ := win.CreateMenu()
	appendMenu(bar, mfPopup, uintptr(menuOf(
		cmdNew, "&New\tCtrl+N",
		cmdImport, "&Import Pictures...\tCtrl+I",
		nil,
		cmdSave, "&Save\tCtrl+S",
		cmdSaveAs, "Save &As...\tCtrl+Shift+S",
		nil,
		cmdExit, "E&xit")), "&File")
	appendMenu(bar, mfPopup, uintptr(menuOf(
		cmdUndo, "&Undo\tCtrl+Z",
		cmdRedo, "&Redo\tCtrl+Y",
		nil,
		cmdCopy, "&Copy Page\tCtrl+C")), "&Edit")
	appendMenu(bar, mfPopup, uintptr(menuOf(
		cmdTurnLeft, "Turn &Left\tCtrl+L",
		cmdTurnRight, "Turn &Right\tCtrl+R",
		cmdCrop, "&Crop",
		cmdCorners, "C&orners",
		nil,
		cmdPrevious, "&Previous Page\tPgUp",
		cmdNext, "&Next Page\tPgDn",
		cmdMoveUp, "Move &Up\tCtrl+PgUp",
		cmdMoveDown, "Move &Down\tCtrl+PgDn",
		nil,
		cmdDelete, "D&elete Page\tDel")), "&Page")
	appendMenu(bar, mfPopup, uintptr(menuOf(
		cmdScan, "&Scan or Take a Picture\tSpace",
		cmdRefresh, "&Look for Devices\tF5",
		nil,
		a.settingsMenu(), "S&ettings")), "&Scan")
	appendMenu(bar, mfPopup, uintptr(menuOf(
		cmdHelp, "View &Help\tF1",
		cmdUpdate, "Check for &Updates...",
		nil,
		cmdAbout, "&About "+appName)), "&Help")
	return bar
}

// settingsMenu is the menu of how to scan, under the Settings button and in the
// Scan menu.
func (a *App) settingsMenu() win.HMENU {
	items := []any{
		cmdModeFirst + 0, "&Color",
		cmdModeFirst + 1, "&Grayscale",
		cmdModeFirst + 2, "&Black and White",
		nil}
	for i, dpi := range config.Resolutions {
		items = append(items, cmdDPIFirst+uint16(i), strconv.Itoa(dpi)+" dpi")
	}
	items = append(items, nil, cmdPaperAuto, "&Automatic Paper Size")
	for i, p := range scan.Papers {
		items = append(items, cmdPaperFirst+uint16(i), p.Name)
	}
	items = append(items, nil,
		cmdSourceFirst+0, "Scan from the G&lass",
		cmdSourceFirst+1, "Scan from the &Feeder",
		cmdSourceFirst+2, "Scan from the Feeder, Both &Sides",
		nil,
		cmdAuto, "&Webcam Takes Pictures by Itself")
	return menuOf(items...)
}

// dropMenu shows the menu of a toolbar button under it, and returns the
// command that is chosen, 0 for none.
func (a *App) dropMenu(id uint16, at win.POINT) uint16 {
	var menu win.HMENU
	switch id {
	case cmdSettings:
		menu = a.settingsMenu()
	case cmdDevice:
		var items []any
		for i, d := range a.devices[:min(len(a.devices), maxDevices)] {
			items = append(items, cmdDeviceFirst+uint16(i), menuText(d.Name))
		}
		if len(items) > 0 {
			items = append(items, nil)
		}
		menu = menuOf(append(items, cmdRefresh, "&Look for Devices\tF5")...)
	default:
		return 0
	}
	defer menu.DestroyMenu()
	a.enableCommands(menu)
	cmd, _ := menu.TrackPopupMenu(co.TPM_RETURNCMD, int(at.X), int(at.Y), a.wnd.Hwnd())
	return uint16(cmd)
}

// menuText is a name as a menu shows it as it is.
func menuText(s string) string {
	out := ""
	for _, r := range s {
		if out += string(r); r == '&' {
			out += "&"
		}
	}
	return out
}

// contextMenu shows the menu of the page, which the right mouse button asks
// for, at a place on the screen.
func (a *App) contextMenu(at win.POINT) {
	menu := menuOf(
		cmdCopy, "&Copy Page\tCtrl+C",
		nil,
		cmdTurnLeft, "Turn &Left\tCtrl+L",
		cmdTurnRight, "Turn &Right\tCtrl+R",
		cmdCrop, "C&rop",
		cmdCorners, "C&orners",
		nil,
		cmdMoveUp, "Move &Up\tCtrl+PgUp",
		cmdMoveDown, "Move &Down\tCtrl+PgDn",
		nil,
		cmdDelete, "D&elete Page\tDel")
	a.enableCommands(menu)
	cmd, _ := menu.TrackPopupMenu(co.TPM_RETURNCMD|co.TPM_RIGHTBUTTON, int(at.X), int(at.Y), a.wnd.Hwnd())
	menu.DestroyMenu()
	if cmd != 0 {
		a.command(uint16(cmd))
	}
}

func accelerators() win.HACCEL {
	const (
		key   = co.ACCELF_VIRTKEY
		ctrl  = co.ACCELF_VIRTKEY | co.ACCELF_CONTROL
		shift = co.ACCELF_VIRTKEY | co.ACCELF_CONTROL | co.ACCELF_SHIFT
		alt   = co.ACCELF_VIRTKEY | co.ACCELF_ALT
	)
	h, _ := win.CreateAcceleratorTable(
		win.ACCEL{FVirt: ctrl, Key: co.VK('N'), Cmd: cmdNew},
		win.ACCEL{FVirt: ctrl, Key: co.VK('I'), Cmd: cmdImport},
		win.ACCEL{FVirt: ctrl, Key: co.VK('O'), Cmd: cmdImport},
		win.ACCEL{FVirt: ctrl, Key: co.VK('S'), Cmd: cmdSave},
		win.ACCEL{FVirt: shift, Key: co.VK('S'), Cmd: cmdSaveAs},
		win.ACCEL{FVirt: ctrl, Key: co.VK('W'), Cmd: cmdExit},
		win.ACCEL{FVirt: ctrl, Key: co.VK('Z'), Cmd: cmdUndo},
		win.ACCEL{FVirt: ctrl, Key: co.VK('Y'), Cmd: cmdRedo},
		win.ACCEL{FVirt: shift, Key: co.VK('Z'), Cmd: cmdRedo},
		win.ACCEL{FVirt: ctrl, Key: co.VK('C'), Cmd: cmdCopy},
		win.ACCEL{FVirt: ctrl, Key: co.VK('L'), Cmd: cmdTurnLeft},
		win.ACCEL{FVirt: ctrl, Key: co.VK('R'), Cmd: cmdTurnRight},
		win.ACCEL{FVirt: key, Key: co.VK(0x2E), Cmd: cmdDelete},   // Del
		win.ACCEL{FVirt: key, Key: co.VK(0x21), Cmd: cmdPrevious}, // PgUp
		win.ACCEL{FVirt: key, Key: co.VK(0x22), Cmd: cmdNext},     // PgDn
		win.ACCEL{FVirt: ctrl, Key: co.VK(0x21), Cmd: cmdMoveUp},
		win.ACCEL{FVirt: ctrl, Key: co.VK(0x22), Cmd: cmdMoveDown},
		win.ACCEL{FVirt: key, Key: co.VK(0x20), Cmd: cmdScan},    // Space
		win.ACCEL{FVirt: key, Key: co.VK(0x0D), Cmd: cmdApply},   // Enter
		win.ACCEL{FVirt: key, Key: co.VK(0x74), Cmd: cmdRefresh}, // F5
		win.ACCEL{FVirt: alt, Key: co.VK('D'), Cmd: cmdDevice},
		win.ACCEL{FVirt: alt, Key: co.VK('T'), Cmd: cmdSettings},
		win.ACCEL{FVirt: key, Key: co.VK_ESCAPE, Cmd: cmdCancel},
		win.ACCEL{FVirt: key, Key: co.VK_F1, Cmd: cmdHelp},
	)
	return h
}

// ---- events ----

func (a *App) events() {
	on := a.wnd.On()
	on.WmCreate(func(_ ui.WmCreate) int {
		a.setDpi(a.wnd.Hwnd().GetDpiForWindow())
		a.applyTheme()
		a.update()
		a.place()
		procDragAcceptFiles.Call(uintptr(a.wnd.Hwnd()), 1)
		// What the command line asks for is done once the window is up.
		a.wnd.Hwnd().PostMessage(wmStart, 0, 0)
		return 0
	})
	on.Wm(wmStart, func(_ ui.Wm) uintptr {
		a.findDevices(nil)
		if len(a.opts.Files) > 0 {
			a.importFiles(a.opts.Files)
		}
		return 0
	})
	on.Wm(wmQueue, func(_ ui.Wm) uintptr {
		a.mu.Lock()
		queue := a.queue
		a.queue = nil
		a.mu.Unlock()
		for _, f := range queue {
			f()
		}
		return 0
	})
	on.WmSize(func(p ui.WmSize) {
		if p.Request() != co.SIZE_REQ_MINIMIZED {
			a.layout()
		}
	})
	on.WmEraseBkgnd(func(_ ui.WmEraseBkgnd) int { return 1 }) // the windows in it fill it
	on.WmClose(func() {
		a.turnOff()
		if a.busy() { // first the pages that are still to come, see closeWhenDone
			a.closing = true
			a.stopJob()
			return
		}
		if !a.confirmSave() {
			return
		}
		a.saveSettings()
		a.wnd.Hwnd().DestroyWindow()
	})
	on.WmDestroy(func() {
		deleteObject(a.font)
		clearIcons()
	})
	on.Wm(co.WM_QUERYENDSESSION, func(_ ui.Wm) uintptr {
		a.saveSettings()
		a.turnOff()
		if a.dirty && a.doc.Len() > 0 {
			return boolArg(a.confirmSave())
		}
		return 1
	})
	on.Wm(co.WM_INITMENUPOPUP, func(p ui.Wm) uintptr {
		a.enableCommands(win.HMENU(p.WParam)) // the menu that opens
		return 0
	})
	on.WmGetMinMaxInfo(func(p ui.WmGetMinMaxInfo) {
		w, h := a.frameSize()
		p.Info().PtMinTrackSize = win.POINT{X: a.bar.Width() + w, Y: a.bar.Height() + a.px(260) + h}
	})
	on.WmDropFiles(func(p ui.WmDropFiles) {
		files, err := p.HDrop().DragQueryFile()
		p.HDrop().DragFinish()
		if err == nil && len(files) > 0 {
			procSetForegroundWindow.Call(uintptr(a.wnd.Hwnd()))
			a.importFiles(files)
		}
	})
	// The window went to a screen with another scale.
	on.Wm(co.WM_DPICHANGED, func(p ui.Wm) uintptr {
		a.setDpi(int(p.WParam & 0xFFFF))
		rc := *(**win.RECT)(unsafe.Pointer(&p.LParam)) // the size for that scale
		a.wnd.Hwnd().SetWindowPos(0, win.POINT{X: rc.Left, Y: rc.Top},
			win.SIZE{Cx: rc.Right - rc.Left, Cy: rc.Bottom - rc.Top}, co.SWP_NOZORDER|co.SWP_NOACTIVATE)
		return 0
	})
	for _, msg := range []co.WM{wmSettingChange, co.WM_SYSCOLORCHANGE, co.WM_THEMECHANGED} {
		on.Wm(msg, func(p ui.Wm) uintptr {
			if loadTheme() || p.Msg != wmSettingChange {
				a.applyTheme()
				a.layout() // the line above the toolbar comes and goes
			}
			return a.wnd.Hwnd().DefWindowProc(p.Msg, p.WParam, p.LParam)
		})
	}
	// The wheel goes to the window with the focus: that is this one.
	on.Wm(co.WM(0x020A), func(p ui.Wm) uintptr {
		a.strip.wheel(int32(int16(uint16(p.WParam >> 16))))
		return 0
	})
	a.menuBarEvents()

	for id := cmdNew; id <= cmdLast; id++ {
		on.WmCommandAccelMenu(id, func() { a.command(id) })
	}
}

// index is the place of a command in a group, when it is in it.
func index(id, first uint16, n int) (int, bool) {
	return int(id) - int(first), id >= first && int(id) < int(first)+n
}

// command runs a command of the menu, the toolbar or a key, when the state
// of the window allows it: a key can ask for what its menu item does not
// offer now.
func (a *App) command(id uint16) {
	if !a.allowed(id) {
		return
	}
	if i, ok := index(id, cmdDeviceFirst, len(a.devices)); ok {
		a.chooseDevice(a.devices[i])
		return
	}
	if i, ok := index(id, cmdSourceFirst, len(device.Sources)); ok {
		a.cfg.Source = device.Sources[i]
		a.settingsChanged(nil)
		return
	}
	if i, ok := index(id, cmdDPIFirst, len(config.Resolutions)); ok {
		a.cfg.DPI = config.Resolutions[i]
		a.settingsChanged(func(p *scan.Page) *scan.Page { return p.SetDPI(a.cfg.DPI) })
		return
	}
	if i, ok := index(id, cmdModeFirst, len(scan.Modes)); ok {
		a.cfg.Mode = scan.Modes[i]
		a.settingsChanged(func(p *scan.Page) *scan.Page { return p.SetMode(a.cfg.Mode) })
		return
	}
	if i, ok := index(id, cmdPaperFirst, len(scan.Papers)); ok {
		a.cfg.Paper = scan.Papers[i].ID
		a.settingsChanged(func(p *scan.Page) *scan.Page { return p.SetPaper(a.cfg.Paper) })
		return
	}
	switch id {
	case cmdNew:
		a.newDocument()
	case cmdImport:
		a.importDialog()
	case cmdSave:
		a.save(false)
	case cmdSaveAs:
		a.save(true)
	case cmdExit:
		a.wnd.Hwnd().PostMessage(co.WM_CLOSE, 0, 0)
	case cmdUndo:
		if a.doc.Undo() {
			a.changed()
		}
	case cmdRedo:
		if a.doc.Redo() {
			a.changed()
		}
	case cmdCopy:
		p := a.page()
		if err := copyDIB(a.wnd.Hwnd(), p.Bits().DIB(p.DPI)); err != nil {
			a.warn("The page could not be copied.", err)
		}
	case cmdDelete:
		if a.doc.Delete() {
			a.changed()
		}
	case cmdMoveUp, cmdMoveDown:
		by := 1
		if id == cmdMoveUp {
			by = -1
		}
		if a.doc.Move(by) {
			a.changed()
		}
	case cmdTurnLeft, cmdTurnRight:
		a.edit(func(p *scan.Page) *scan.Page { return p.Turn(id == cmdTurnRight) })
	case cmdCrop:
		a.setTool(toolCrop)
	case cmdCorners:
		if a.tool == toolCorners {
			a.view.apply()
		} else {
			a.setTool(toolCorners)
		}
	case cmdPrevious:
		a.selectPage(a.doc.Index() - 1)
	case cmdNext:
		a.selectPage(a.doc.Index() + 1)
	case cmdScan:
		a.scan()
	case cmdRefresh:
		a.findDevices(nil)
	case cmdAuto:
		a.cfg.Auto = !a.cfg.Auto
		a.settingsChanged(nil)
	case cmdPaperAuto:
		a.cfg.Paper = ""
		a.settingsChanged(func(p *scan.Page) *scan.Page { return p.SetPaper("") })
	case cmdCancel:
		a.cancel()
	case cmdApply:
		a.view.apply()
	case cmdDevice, cmdSettings:
		a.bar.Drop(id)
	case cmdHelp:
		shellOpen(a.wnd.Hwnd(), repoURL+"#readme")
	case cmdUpdate:
		a.checkForUpdates()
	case cmdAbout:
		showAbout(a)
	}
}

// page is the page that is shown, nil when there is none or when the webcam is
// shown.
func (a *App) page() *scan.Page {
	if a.live != nil {
		return nil
	}
	return a.doc.Current()
}

// allowed tells whether a command can run in the state of the window.
func (a *App) allowed(id uint16) bool {
	switch id {
	case cmdExit, cmdHelp, cmdAbout:
		return true
	case cmdCancel:
		return a.job != nil || a.live != nil || a.tool != toolNone
	case cmdApply:
		return a.tool == toolCorners
	case cmdPrevious:
		return a.page() != nil && a.doc.Index() > 0
	case cmdNext:
		return a.page() != nil && a.doc.Index() < a.doc.Len()-1
	}
	if a.job != nil { // a scan adds pages: nothing else does until it is done
		return false
	}
	switch id {
	case cmdNew:
		return a.making == 0 && (a.doc.Len() > 0 || a.doc.CanUndo())
	case cmdUpdate: // it can end the program
		return a.making == 0
	case cmdScan:
		return len(a.devices) > 0 || !a.looking
	case cmdSave, cmdSaveAs:
		return a.doc.Len() > 0
	case cmdUndo:
		return a.doc.CanUndo()
	case cmdRedo:
		return a.doc.CanRedo()
	case cmdMoveUp:
		return a.page() != nil && a.doc.Index() > 0
	case cmdMoveDown:
		return a.page() != nil && a.doc.Index() < a.doc.Len()-1
	case cmdCopy, cmdDelete, cmdTurnLeft, cmdTurnRight, cmdCrop, cmdCorners:
		return a.page() != nil
	case cmdRefresh:
		return !a.looking
	}
	if _, ok := index(id, cmdSourceFirst, len(device.Sources)); ok {
		d, found := a.device()
		return !found || !d.Camera
	}
	return true
}

// checked tells whether a command shows as being on.
func (a *App) checked(id uint16) bool {
	if i, ok := index(id, cmdDeviceFirst, len(a.devices)); ok {
		d, found := a.device()
		return found && a.devices[i].ID == d.ID
	}
	if i, ok := index(id, cmdSourceFirst, len(device.Sources)); ok {
		return device.Sources[i] == a.cfg.Source
	}
	if i, ok := index(id, cmdDPIFirst, len(config.Resolutions)); ok {
		return config.Resolutions[i] == a.cfg.DPI
	}
	if i, ok := index(id, cmdModeFirst, len(scan.Modes)); ok {
		return scan.Modes[i] == a.cfg.Mode
	}
	if i, ok := index(id, cmdPaperFirst, len(scan.Papers)); ok {
		return scan.Papers[i].ID == a.cfg.Paper
	}
	switch id {
	case cmdPaperAuto:
		return a.cfg.Paper == ""
	case cmdAuto:
		return a.cfg.Auto
	case cmdCrop:
		return a.tool == toolCrop
	case cmdCorners:
		return a.tool == toolCorners
	}
	return false
}

// enableCommands greys the items of a menu that cannot run now and puts a
// mark at those that are on.
func (a *App) enableCommands(menu win.HMENU) {
	for id := cmdNew; id <= cmdLast; id++ {
		flags := uintptr(mfGrayed)
		if a.allowed(id) {
			flags = 0
		}
		procEnableMenuItem.Call(uintptr(menu), uintptr(id), flags)
		flags = 0
		if a.checked(id) {
			flags = mfChecked
		}
		procCheckMenuItem.Call(uintptr(menu), uintptr(id), flags)
	}
	// What is chosen of several, with a dot.
	for _, of := range [][2]uint16{
		{cmdDeviceFirst, cmdSourceFirst - 1}, {cmdSourceFirst, cmdDPIFirst - 1},
		{cmdDPIFirst, cmdModeFirst - 1}, {cmdModeFirst, cmdPaperAuto - 1}, {cmdPaperAuto, cmdLast},
	} {
		for id := of[0]; id <= of[1]; id++ {
			if a.checked(id) {
				procCheckMenuRadioItem.Call(uintptr(menu), uintptr(of[0]), uintptr(of[1]), uintptr(id), 0)
			}
		}
	}
}

// ---- the document ----

// edit puts something else in the place of the page that is shown.
func (a *App) edit(f func(*scan.Page) *scan.Page) {
	p := a.page()
	if p == nil {
		return
	}
	defer waitCursor()()
	if n := f(p); n != p {
		n.Bits() // while the hourglass shows
		a.doc.Replace(n)
		a.changed()
	}
}

// settingsChanged keeps the settings, for what is scanned from now on, and does
// the same to the page that is shown.
func (a *App) settingsChanged(f func(*scan.Page) *scan.Page) {
	a.keepSettings()
	if a.live != nil {
		a.live.set(a.cfg)
	}
	if f != nil && a.job == nil {
		a.edit(f)
	}
	a.update()
}

// add puts a page behind the others.
func (a *App) add(p *scan.Page) {
	a.doc.Add(p)
	a.changed()
}

// changed shows the document after a change.
func (a *App) changed() {
	a.dirty = a.doc.Len() > 0
	a.tool = toolNone
	a.show()
}

// show shows the document as it is now.
func (a *App) show() {
	a.strip.Refresh()
	a.view.Refresh()
	a.layout() // the strip comes and goes
	a.update()
}

func (a *App) selectPage(i int) {
	if i < 0 || i >= a.doc.Len() {
		return
	}
	a.stopLive()
	a.tool = toolNone
	a.doc.Select(i)
	a.show()
}

// newDocument begins with an empty document.
func (a *App) newDocument() {
	a.turnOff()
	if !a.confirmSave() {
		return
	}
	a.doc, a.path, a.dirty, a.tool = scan.Document{}, "", false, toolNone
	a.show()
}

func (a *App) setTool(t tool) {
	if a.tool == t {
		t = toolNone
	}
	a.tool = t
	a.view.Refresh()
	a.update()
}

// cancel gives up what is being done, one thing at a time.
func (a *App) cancel() {
	switch {
	case a.job != nil:
		a.stopJob()
	case a.view.dragging():
		a.view.drop()
	case a.tool != toolNone:
		a.setTool(toolNone)
	default:
		a.turnOff()
	}
}

// turnOff turns the webcam off, when it is on, and shows the page again.
func (a *App) turnOff() {
	if a.live != nil {
		a.stopLive()
		a.show()
	}
}

func (a *App) warn(what string, err error) {
	a.wnd.Hwnd().MessageBox(what+"\n\n"+reason(err), appName, co.MB_ICONEXCLAMATION)
}

// ---- window ----

// px is a size of 96 dots per inch at the scale of the window's screen.
func (a *App) px(n int) int32 { return int32(n * a.dpi / 96) }

// setDpi takes over the scale of the screen the window is on.
func (a *App) setDpi(dpi int) {
	if dpi < 96 {
		dpi = 96
	}
	a.dpi = dpi
	lf := messageFont() // at the scale of the main screen
	lf.Height = lf.Height * int32(dpi) / int32(ui.DpiY(96))
	old := a.font
	a.font = createFont(&lf)
	deleteObject(old)
	clearIcons()
	a.strip.Refresh()
	a.layout()
}

// layout places the toolbar, the strip and the page.
func (a *App) layout() {
	h := a.wnd.Hwnd()
	if h == 0 || a.bar.Hwnd() == 0 || a.strip.Hwnd() == 0 || a.view.Hwnd() == 0 {
		return
	}
	rc, _ := h.GetClientRect()
	top, left := a.bar.Height(), int32(0)
	if a.doc.Len() > 0 {
		left = a.strip.Width()
	}
	move(a.bar.Hwnd(), 0, 0, rc.Right, top)
	move(a.strip.Hwnd(), 0, top, left, rc.Bottom-top)
	move(a.view.Hwnd(), left, top, rc.Right-left, rc.Bottom-top)
	a.bar.Layout()
}

// frameSize is what the window is wider and higher than what is in it:
// its borders, its title bar and its menu bar.
func (a *App) frameSize() (int32, int32) {
	h := a.wnd.Hwnd()
	wr, _ := h.GetWindowRect()
	cr, _ := h.GetClientRect()
	return wr.Right - wr.Left - cr.Right, wr.Bottom - wr.Top - cr.Bottom
}

// place puts the window, which is still hidden, where it was, or in the
// middle of the screen the first time.
func (a *App) place() {
	h := a.wnd.Hwnd()
	wr, _ := h.GetWindowRect()
	at := win.POINT{X: int32(a.cfg.X), Y: int32(a.cfg.Y)}
	size := win.SIZE{Cx: int32(a.cfg.W), Cy: int32(a.cfg.H)}
	if a.cfg.W == 0 {
		work := workArea(wr)
		size = win.SIZE{Cx: min(wr.Right-wr.Left, work.Right-work.Left), Cy: min(wr.Bottom-wr.Top, work.Bottom-work.Top)}
		at = win.POINT{X: (work.Left + work.Right - size.Cx) / 2, Y: (work.Top + work.Bottom - size.Cy) / 2}
	}
	h.SetWindowPos(0, at, size, co.SWP_NOZORDER|co.SWP_NOACTIVATE)
	keepOnScreen(h)
}

// showCommand tells how the window appears: as a shortcut asks, or as it was.
func (a *App) showCommand() co.SW {
	var si syscall.StartupInfo
	if syscall.GetStartupInfo(&si) == nil && si.Flags&1 != 0 { // STARTF_USESHOWWINDOW
		switch co.SW(si.ShowWindow) {
		case co.SW_SHOWMINIMIZED, co.SW_SHOWMAXIMIZED, co.SW_MINIMIZE, co.SW_SHOWMINNOACTIVE:
			return co.SW(si.ShowWindow)
		}
	}
	if a.cfg.Maximized {
		return co.SW_SHOWMAXIMIZED
	}
	return co.SW_SHOWNORMAL
}

func (a *App) saveSettings() {
	h := a.wnd.Hwnd()
	if wp, err := h.GetWindowPlacement(); err == nil {
		rc := wp.RcNormalPosition
		a.cfg.X, a.cfg.Y, a.cfg.W, a.cfg.H = int(rc.Left), int(rc.Top), int(rc.Right-rc.Left), int(rc.Bottom-rc.Top)
		a.cfg.Maximized = h.IsZoomed()
	}
	a.keepSettings()
}

// keepSettings writes the settings to their file. The demo does not: it
// runs with the settings of a first run and leaves those of the user alone.
func (a *App) keepSettings() {
	if !a.opts.Demo {
		a.cfg.Save(a.cfgDir)
	}
}

// update refreshes the title and the toolbar.
func (a *App) update() {
	title := appName
	if a.doc.Len() > 0 {
		name := "Untitled"
		if a.path != "" {
			name = filepath.Base(a.path)
		}
		if a.dirty {
			name = "*" + name
		}
		title = name + " - " + appName
		if p := a.page(); p != nil {
			title = fmt.Sprintf("%s (page %d of %d, %s) - %s", name, a.doc.Index()+1, a.doc.Len(), describe(p), appName)
		}
	}
	if title != a.title {
		a.title = title
		a.wnd.Hwnd().SetWindowText(title)
	}
	d, found := a.device()
	name := "No device"
	switch {
	case found:
		name = shorten(d.Name, 28)
	case a.looking:
		name = "Looking for devices..."
	}
	a.bar.SetLabel(cmdDevice, "", name, "The scanner or webcam (Alt+D)")
	switch {
	case found && d.Camera && a.live != nil:
		a.bar.SetLabel(cmdScan, "camera", "Take Picture", "Take a picture now (Space)")
	case found && d.Camera:
		a.bar.SetLabel(cmdScan, "camera", "Start Webcam", "Turn the webcam on (Space)")
	default:
		a.bar.SetLabel(cmdScan, "scan", "Scan", "Scan a page (Space)")
	}
	a.bar.Layout()
}

// describe tells the size and the resolution of a page.
func describe(p *scan.Page) string {
	if paper, ok := scan.PaperOf(p.Paper); ok {
		return fmt.Sprintf("%s, %d dpi", paper.Name, p.DPI)
	}
	return fmt.Sprintf("%.0f × %.0f mm, %d dpi", p.W*25.4, p.H*25.4, p.DPI)
}

// shorten cuts a long name off.
func shorten(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
