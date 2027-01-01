//go:build windows

package ui

// Scanning: the devices, a scan with a scanner, and the import of pictures.
// All of it runs in goroutines, which tell the window through App.post.

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"unsafe"

	"github.com/maussoft/scan4win/internal/device"
	"github.com/maussoft/scan4win/internal/scan"
	"github.com/maussoft/scan4win/internal/wia"
	"github.com/rodrigocfd/windigo/co"
)

// realSystem has the scanners of this computer.
type realSystem struct{}

func (realSystem) List() ([]device.Device, error) { return wia.List() }

func (realSystem) Scan(ctx context.Context, id string, s device.Settings, on device.Events) error {
	return wia.Scan(ctx, id, s, on)
}

// device is the scanner that is used: the one that was chosen, or else the
// first one.
func (a *App) device() (device.Device, bool) {
	for _, d := range a.devices {
		if d.ID == a.cfg.Device {
			return d, true
		}
	}
	if len(a.devices) > 0 {
		return a.devices[0], true
	}
	return device.Device{}, false
}

// findDevices looks for scanners, and then calls then.
func (a *App) findDevices(then func(error)) {
	if a.looking {
		return
	}
	a.looking = true
	a.update()
	go func() {
		found, err := a.system.List()
		a.post(func() {
			a.looking, a.devices = false, found
			a.update()
			if a.doc.Len() == 0 {
				invalidate(a.view.Hwnd())
			}
			if then != nil {
				then(err)
			}
		})
	}()
}

func (a *App) chooseDevice(d device.Device) {
	a.cfg.Device = d.ID
	a.keepSettings()
	a.update()
}

// scan scans with the scanner.
func (a *App) scan() {
	if d, found := a.device(); found {
		a.startScan(d)
		return
	}
	// It may have been turned on since.
	a.findDevices(func(err error) {
		if d, found := a.device(); found && a.job == nil {
			a.startScan(d)
		} else if !found {
			text := "No scanner was found.\n\nConnect one and turn it on. It needs a driver for Windows (WIA). You can also import pictures."
			if err != nil {
				text += "\n\n" + err.Error()
			}
			a.wnd.Hwnd().MessageBox(text, appName, co.MB_ICONINFORMATION)
		}
	})
}

// ---- jobs: a scan or an import ----

// startJob runs something that adds pages, while the window tells how far it
// is.
func (a *App) startJob(status string, run func(ctx context.Context) error) {
	if a.job != nil {
		return
	}
	a.tool = toolNone
	ctx, cancel := context.WithCancel(context.Background())
	a.job = cancel
	a.setStatus(status)
	a.show()
	go func() {
		err := run(ctx)
		a.post(func() {
			cancel()
			a.job = nil
			a.setStatus("")
			a.update()
			if a.closing { // the window waited for the last pages
				a.closing = false
				a.wnd.Hwnd().PostMessage(co.WM_CLOSE, 0, 0)
				return
			}
			if err != nil && !errors.Is(err, device.ErrCancelled) && !errors.Is(err, context.Canceled) {
				a.wnd.Hwnd().MessageBox(err.Error(), appName, co.MB_ICONEXCLAMATION)
			}
		})
	}()
}

func (a *App) stopJob() {
	if a.job != nil {
		a.job()
		a.setStatus("Cancelling...")
	}
}

func (a *App) setStatus(s string) {
	a.status = s
	invalidate(a.view.Hwnd())
}

// addFromJob adds a page that a job made.
func (a *App) addFromJob(p *scan.Page) {
	p.Bits() // here, and not on the thread of the window
	a.post(func() { a.add(p) })
}

func (a *App) startScan(d device.Device) {
	s := device.Settings{Source: a.cfg.Source, DPI: a.cfg.DPI, Mode: a.cfg.Mode}
	paper, ok := scan.PaperOf(a.cfg.Paper)
	if !ok {
		paper = usualPaper()
	}
	s.W, s.H = paper.W, paper.H
	a.startJob("Starting the scanner...", func(ctx context.Context) error {
		n := 0
		return a.system.Scan(ctx, d.ID, s, device.Events{
			Page: func(b *scan.Bitmap, dpi int) {
				n++
				a.addFromJob(scan.NewScan(b, dpi, s.Mode))
			},
			Progress: func(percent int) {
				text := fmt.Sprintf("Scanning page %d, %d%%. Esc cancels.", n+1, percent)
				a.post(func() {
					if a.job != nil && ctx.Err() == nil {
						a.setStatus(text)
					}
				})
			},
		})
	})
}

// usualPaper is the paper that is used where the user lives.
func usualPaper() scan.Paper {
	id := "a4"
	var buf [8]uint16
	// LOCALE_IPAPERSIZE is "1" for Letter and "5" for Legal.
	procGetLocaleInfoEx.Call(0, 0x100A, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if (buf[0] == '1' || buf[0] == '5') && buf[1] == 0 {
		id = "letter"
	}
	p, _ := scan.PaperOf(id)
	return p
}

// importFiles adds pictures: the paper that is in them, or all of them.
func (a *App) importFiles(files []string) {
	if a.job != nil || len(files) == 0 {
		return
	}
	if abs, err := filepath.Abs(files[0]); err == nil {
		a.cfg.ImportDir = filepath.Dir(abs)
		a.keepSettings()
	}
	cfg := *a.cfg
	a.startJob("Importing...", func(ctx context.Context) error {
		var failed error
		for i, file := range files {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			a.post(func() { a.setStatus(fmt.Sprintf("Importing picture %d of %d. Esc cancels.", i+1, len(files))) })
			data, err := os.ReadFile(file)
			var b *scan.Bitmap
			if err == nil {
				b, err = scan.Decode(data)
			}
			if err != nil {
				failed = errors.Join(failed, fmt.Errorf("Cannot import %s.\n%s\n", file, reason(err)))
				continue
			}
			a.addFromJob(scan.NewPhoto(b, cfg.DPI, cfg.Mode, cfg.Paper))
		}
		return failed
	})
}

// fitIn is the largest size of a shape that fits in a room.
func fitIn(w, h, roomW, roomH int) image.Point {
	roomW, roomH = max(roomW, 1), max(roomH, 1)
	if w*roomH > h*roomW {
		return image.Pt(roomW, max(h*roomW/w, 1))
	}
	return image.Pt(max(w*roomH/h, 1), roomH)
}
