//go:build windows

// Package ui is the scan4win window: a toolbar, the pages of the document in a
// strip at the left and the page that is shown, or what the webcam sees, next
// to it.
package ui

import (
	"syscall"
	"unsafe"

	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/win"
	"golang.org/x/sys/windows"
)

// Win32 functions that windigo does not wrap, or not in the form needed.
var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	uxtheme  = windows.NewLazySystemDLL("uxtheme.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	ntdll    = windows.NewLazySystemDLL("ntdll.dll")

	procAppendMenuW           = user32.NewProc("AppendMenuW")
	procEnableMenuItem        = user32.NewProc("EnableMenuItem")
	procCheckMenuItem         = user32.NewProc("CheckMenuItem")
	procCheckMenuRadioItem    = user32.NewProc("CheckMenuRadioItem")
	procSetMenuInfo           = user32.NewProc("SetMenuInfo")
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	procGetSysColor           = user32.NewProc("GetSysColor")
	procLoadImageW            = user32.NewProc("LoadImageW")
	procDrawIconEx            = user32.NewProc("DrawIconEx")
	procDestroyIcon           = user32.NewProc("DestroyIcon")
	procGetMenuBarInfo        = user32.NewProc("GetMenuBarInfo")
	procGetMenuItemInfoW      = user32.NewProc("GetMenuItemInfoW")
	procDrawTextW             = user32.NewProc("DrawTextW")
	procFillRect              = user32.NewProc("FillRect")
	procSetForegroundWindow   = user32.NewProc("SetForegroundWindow")
	procSetCursor             = user32.NewProc("SetCursor")
	procLoadCursorW           = user32.NewProc("LoadCursorW")
	procRedrawWindow          = user32.NewProc("RedrawWindow")
	procIsWindowEnabled       = user32.NewProc("IsWindowEnabled")
	procRegisterClassExW      = user32.NewProc("RegisterClassExW")
	procCreateWindowExW       = user32.NewProc("CreateWindowExW")
	procDefWindowProcW        = user32.NewProc("DefWindowProcW")
	procDestroyWindow         = user32.NewProc("DestroyWindow")
	procGetMessageW           = user32.NewProc("GetMessageW")
	procTranslateMessage      = user32.NewProc("TranslateMessage")
	procDispatchMessageW      = user32.NewProc("DispatchMessageW")
	procSetCapture            = user32.NewProc("SetCapture")
	procReleaseCapture        = user32.NewProc("ReleaseCapture")
	procSetFocus              = user32.NewProc("SetFocus")
	procMonitorFromRect       = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW       = user32.NewProc("GetMonitorInfoW")
	procGetAsyncKeyState      = user32.NewProc("GetAsyncKeyState")
	procSendMessageW          = user32.NewProc("SendMessageW")
	procTrackMouseEvent       = user32.NewProc("TrackMouseEvent")
	procInvalidateRect        = user32.NewProc("InvalidateRect")
	procRegisterHotKey        = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey      = user32.NewProc("UnregisterHotKey")
	procOpenClipboard         = user32.NewProc("OpenClipboard")
	procCloseClipboard        = user32.NewProc("CloseClipboard")
	procEmptyClipboard        = user32.NewProc("EmptyClipboard")
	procSetClipboardData      = user32.NewProc("SetClipboardData")
	procGetSystemMetrics      = user32.NewProc("GetSystemMetrics")
	procGetSystemMetricsDpi   = user32.NewProc("GetSystemMetricsForDpi")

	procGetTextExtentPoint32W = gdi32.NewProc("GetTextExtentPoint32W")
	procCreateFontIndirectW   = gdi32.NewProc("CreateFontIndirectW")
	procSelectObject          = gdi32.NewProc("SelectObject")
	procDeleteObject          = gdi32.NewProc("DeleteObject")
	procDeleteDC              = gdi32.NewProc("DeleteDC")
	procSetTextColor          = gdi32.NewProc("SetTextColor")
	procSetBkColor            = gdi32.NewProc("SetBkColor")
	procSetBkMode             = gdi32.NewProc("SetBkMode")
	procCreateSolidBrush      = gdi32.NewProc("CreateSolidBrush")
	procCreatePen             = gdi32.NewProc("CreatePen")
	procMoveToEx              = gdi32.NewProc("MoveToEx")
	procLineTo                = gdi32.NewProc("LineTo")
	procRoundRect             = gdi32.NewProc("RoundRect")
	procCreateCompatibleDC    = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBmp   = gdi32.NewProc("CreateCompatibleBitmap")
	procCreateDIBSection      = gdi32.NewProc("CreateDIBSection")
	procBitBlt                = gdi32.NewProc("BitBlt")
	procGdiAlphaBlend         = gdi32.NewProc("GdiAlphaBlend")
	procGdiFlush              = gdi32.NewProc("GdiFlush")
	procSetViewportOrgEx      = gdi32.NewProc("SetViewportOrgEx")
	procEllipse               = gdi32.NewProc("Ellipse")

	procGetLocaleInfoEx = kernel32.NewProc("GetLocaleInfoEx")

	procGlobalAlloc  = kernel32.NewProc("GlobalAlloc")
	procGlobalLock   = kernel32.NewProc("GlobalLock")
	procGlobalUnlock = kernel32.NewProc("GlobalUnlock")
	procGlobalFree   = kernel32.NewProc("GlobalFree")

	procShellExecuteW   = shell32.NewProc("ShellExecuteW")
	procDragAcceptFiles = shell32.NewProc("DragAcceptFiles")

	procSetWindowTheme   = uxtheme.NewProc("SetWindowTheme")
	procDwmSetWindowAttr = dwmapi.NewProc("DwmSetWindowAttribute")
	procDwmFlush         = dwmapi.NewProc("DwmFlush")
	procWineGetVersion   = ntdll.NewProc("wine_get_version")
)

func isWine() bool { return procWineGetVersion.Find() == nil }

// logFont is LOGFONTW.
type logFont struct {
	Height, Width, Escapement, Orientation, Weight int32
	Italic, Underline, StrikeOut, CharSet          byte
	OutPrecision, ClipPrecision, Quality, Pitch    byte
	FaceName                                       [32]uint16
}

type size struct{ cx, cy int32 }

// wndClassEx is WNDCLASSEXW.
type wndClassEx struct {
	size       uint32
	style      uint32
	wndProc    uintptr
	clsExtra   int32
	wndExtra   int32
	instance   uintptr
	icon       uintptr
	cursor     uintptr
	background uintptr
	menuName   *uint16
	className  *uint16
	iconSm     uintptr
}

// message is MSG.
type message struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      win.POINT
	private uint32
}

type monitorInfo struct {
	size          uint32
	monitor, work win.RECT
	flags         uint32
}

type bitmapInfoHeader struct {
	size                         uint32
	width, height                int32
	planes, bitCount             uint16
	compression, sizeImage       uint32
	xPelsPerMeter, yPelsPerMeter int32
	clrUsed, clrImportant        uint32
}

const (
	mfString    = 0x0000
	mfGrayed    = 0x0001
	mfChecked   = 0x0008
	mfPopup     = 0x0010
	mfSeparator = 0x0800

	dtCenter     = 0x0001
	dtRight      = 0x0002
	dtVCenter    = 0x0004
	dtWordBreak  = 0x0010
	dtSingleLine = 0x0020
	dtCalcRect   = 0x0400
	dtNoPrefix   = 0x0800
	dtEndEllipse = 0x8000

	wmSettingChange    = 0x001A
	wmUser             = 0x0400
	spiNonClientMetric = 0x0029
	spiGetHighContrast = 0x0042

	srcCopy  = 0x00CC0020
	htClient = 1
	vkEscape = 0x1B
	vkShift  = 0x10

	noColor = 0xFFFFFFFF // where a colour is asked: none
)

// send sends a message that has an address in its parameters, written as
// uintptr(unsafe.Pointer(&x)) in the call. A window can call back into Go
// while it handles a message, which can move the stack that x would be on,
// and then the window reads and writes where x no longer is. The line
// below puts x where it stays and keeps it alive during the call.
//
//go:uintptrescapes
func send(h win.HWND, msg co.WM, wParam, lParam uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(uintptr(h), uintptr(msg), wParam, lParam)
	return r
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func boolArg(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}

func sysColor(index co.COLOR) uint32 {
	c, _, _ := procGetSysColor.Call(uintptr(index))
	return uint32(c)
}

// brushes caches one solid brush per colour; there are only a few.
var brushes = map[uint32]uintptr{}

func solidBrush(c uint32) uintptr {
	b, ok := brushes[c]
	if !ok {
		b, _, _ = procCreateSolidBrush.Call(uintptr(c))
		brushes[c] = b
	}
	return b
}

func fillRect(hdc uintptr, rc *win.RECT, color uint32) {
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(rc)), solidBrush(color))
}

// drawText draws text in a rectangle and returns the height of the text.
func drawText(hdc uintptr, s string, rc *win.RECT, flags uintptr) int32 {
	u, _ := syscall.UTF16FromString(s)
	h, _, _ := procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u[0])), ^uintptr(0), uintptr(unsafe.Pointer(rc)), flags)
	return int32(h)
}

// line draws a line of a width from one point to another.
func line(hdc uintptr, x1, y1, x2, y2, width int32, color uint32) {
	pen, _, _ := procCreatePen.Call(0, uintptr(width), uintptr(color)) // PS_SOLID
	old, _, _ := procSelectObject.Call(hdc, pen)
	procMoveToEx.Call(hdc, uintptr(x1), uintptr(y1), 0)
	procLineTo.Call(hdc, uintptr(x2), uintptr(y2))
	procSelectObject.Call(hdc, old)
	procDeleteObject.Call(pen)
}

// roundRect fills a rectangle with round corners, with a line around it
// unless that is noColor.
func roundRect(hdc uintptr, rc win.RECT, radius int32, fill, border uint32) {
	if border == noColor {
		border = fill
	}
	pen, _, _ := procCreatePen.Call(0, 1, uintptr(border))
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	oldBrush, _, _ := procSelectObject.Call(hdc, solidBrush(fill))
	procRoundRect.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right), uintptr(rc.Bottom), uintptr(radius), uintptr(radius))
	procSelectObject.Call(hdc, oldPen)
	procSelectObject.Call(hdc, oldBrush)
	procDeleteObject.Call(pen)
}

// frame draws a line of a width along the inside of a rectangle.
func frame(hdc uintptr, rc win.RECT, width int32, color uint32) {
	for _, side := range []win.RECT{
		{Left: rc.Left, Top: rc.Top, Right: rc.Right, Bottom: rc.Top + width},
		{Left: rc.Left, Top: rc.Bottom - width, Right: rc.Right, Bottom: rc.Bottom},
		{Left: rc.Left, Top: rc.Top, Right: rc.Left + width, Bottom: rc.Bottom},
		{Left: rc.Right - width, Top: rc.Top, Right: rc.Right, Bottom: rc.Bottom},
	} {
		if side.Right > side.Left && side.Bottom > side.Top {
			fillRect(hdc, &side, color)
		}
	}
}

func appendMenu(h win.HMENU, flags uintptr, id uintptr, text string) {
	var p *uint16
	if text != "" {
		p = utf16Ptr(text)
	}
	procAppendMenuW.Call(uintptr(h), flags, id, uintptr(unsafe.Pointer(p)))
}

func loadCursor(id uintptr) uintptr {
	h, _, _ := procLoadCursorW.Call(0, id)
	return h
}

const (
	idcArrow = 32512
	idcWait  = 32514
	idcCross = 32515
	idcHand  = 32649
)

// waitCursor shows the hourglass until the returned function is called.
func waitCursor() func() {
	old, _, _ := procSetCursor.Call(loadCursor(idcWait))
	return func() { procSetCursor.Call(old) }
}

// shellOpen opens a file or URL with its default application.
func shellOpen(owner win.HWND, target string) {
	procShellExecuteW.Call(uintptr(owner), uintptr(unsafe.Pointer(utf16Ptr("open"))),
		uintptr(unsafe.Pointer(utf16Ptr(target))), 0, 0, 1) // SW_SHOWNORMAL
}

// nonClientMetrics is NONCLIENTMETRICSW.
type nonClientMetrics struct {
	size                                   uint32
	borderWidth, scrollWidth, scrollHeight int32
	captionWidth, captionHeight            int32
	captionFont                            logFont
	smCaptionWidth, smCaptionHeight        int32
	smCaptionFont                          logFont
	menuWidth, menuHeight                  int32
	menuFont, statusFont, messageFont      logFont
	paddedBorderWidth                      int32
}

// messageFont returns the font of message boxes.
func messageFont() logFont {
	var ncm nonClientMetrics
	ncm.size = uint32(unsafe.Sizeof(ncm))
	procSystemParametersInfoW.Call(spiNonClientMetric, uintptr(ncm.size), uintptr(unsafe.Pointer(&ncm)), 0)
	return ncm.messageFont
}

func createFont(lf *logFont) uintptr {
	h, _, _ := procCreateFontIndirectW.Call(uintptr(unsafe.Pointer(lf)))
	return h
}

func deleteObject(h uintptr) {
	if h != 0 {
		procDeleteObject.Call(h)
	}
}

func textWidth(hdc uintptr, s string) int32 {
	u, _ := syscall.UTF16FromString(s)
	var sz size
	procGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	return sz.cx
}

func invalidate(h win.HWND) {
	if h != 0 {
		procInvalidateRect.Call(uintptr(h), 0, 0)
	}
}

func invalidateRect(h win.HWND, rc win.RECT) {
	if h != 0 && rc.Right > rc.Left && rc.Bottom > rc.Top {
		procInvalidateRect.Call(uintptr(h), uintptr(unsafe.Pointer(&rc)), 0)
	}
}

// trackLeave asks for WM_MOUSELEAVE.
func trackLeave(h win.HWND) {
	tme := struct {
		size, flags uint32
		hwnd        uintptr
		hover       uint32
	}{flags: 0x0002, hwnd: uintptr(h)} // TME_LEAVE
	tme.size = uint32(unsafe.Sizeof(tme))
	procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
}

func inRect(rc win.RECT, pt win.POINT) bool {
	return pt.X >= rc.Left && pt.X < rc.Right && pt.Y >= rc.Top && pt.Y < rc.Bottom
}

// mousePos is the place of the mouse in a mouse message. It can be left of
// the window or above it while the mouse is captured.
func mousePos(l win.LPARAM) win.POINT {
	return win.POINT{X: int32(int16(uint16(l))), Y: int32(int16(uint16(l >> 16)))}
}

func keyDown(vk uintptr) bool {
	state, _, _ := procGetAsyncKeyState.Call(vk)
	return state&0x8000 != 0
}

// workArea returns the part of the screen a rectangle is on, or nearest
// to, that is not taken by the taskbar.
func workArea(rc win.RECT) win.RECT {
	m, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&rc)), 2) // MONITOR_DEFAULTTONEAREST
	mi := monitorInfo{size: uint32(unsafe.Sizeof(monitorInfo{}))}
	procGetMonitorInfoW.Call(m, uintptr(unsafe.Pointer(&mi)))
	return mi.work
}

// keepOnScreen moves a window that is partly off its screen back on it.
func keepOnScreen(h win.HWND) {
	rc, err := h.GetWindowRect()
	if err != nil {
		return
	}
	work := workArea(rc)
	if work.Right <= work.Left {
		return
	}
	x := max(work.Left, min(rc.Left, work.Right-(rc.Right-rc.Left)))
	y := max(work.Top, min(rc.Top, work.Bottom-(rc.Bottom-rc.Top)))
	if x != rc.Left || y != rc.Top {
		h.SetWindowPos(0, win.POINT{X: x, Y: y}, win.SIZE{}, co.SWP_NOSIZE|co.SWP_NOZORDER|co.SWP_NOACTIVATE)
	}
}

// move places a child window.
func move(h win.HWND, x, y, cx, cy int32) {
	h.SetWindowPos(0, win.POINT{X: x, Y: y}, win.SIZE{Cx: max(cx, 0), Cy: max(cy, 0)},
		co.SWP_NOZORDER|co.SWP_NOACTIVATE)
}

// metric returns a size that Windows uses, such as the width of a scroll
// bar, at the scale of a screen. Before Windows 10 version 1607 it is the
// size at the scale of the main screen.
func metric(index uintptr, dpi int) int32 {
	if procGetSystemMetricsDpi.Find() == nil {
		v, _, _ := procGetSystemMetricsDpi.Call(index, uintptr(dpi))
		return int32(v)
	}
	v, _, _ := procGetSystemMetrics.Call(index)
	return int32(v)
}

// colorRef makes the colour of Windows, blue first, of red, green and blue.
func colorRef(r, g, b uint8) uint32 { return uint32(r) | uint32(g)<<8 | uint32(b)<<16 }
