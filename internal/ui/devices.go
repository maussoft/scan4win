//go:build windows

package ui

// Scanning: the devices, a scan with a scanner, and the webcam that looks for
// paper. All of it runs in goroutines, which tell the window through App.post.

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"github.com/mevdschee/scan4win/internal/config"
	"github.com/mevdschee/scan4win/internal/device"
	"github.com/mevdschee/scan4win/internal/scan"
	"github.com/mevdschee/scan4win/internal/webcam"
	"github.com/mevdschee/scan4win/internal/wia"
	"github.com/rodrigocfd/windigo/co"
)

// realSystem has the scanners and webcams of this computer.
type realSystem struct{}

func (realSystem) List() ([]device.Device, error) {
	scanners, err1 := wia.List()
	cameras, err2 := webcam.List()
	return append(scanners, cameras...), errors.Join(err1, err2)
}

func (realSystem) Scan(ctx context.Context, id string, s device.Settings, on device.Events) error {
	return wia.Scan(ctx, id, s, on)
}

func (realSystem) Watch(ctx context.Context, id string, picture func(*scan.Bitmap)) error {
	return webcam.Watch(ctx, id, picture)
}

// device is the scanner or webcam that is used: the one that was chosen, or
// else the first one, which is a scanner when there is one.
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

// findDevices looks for scanners and webcams, and then calls then.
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
	a.stopLive()
	a.cfg.Device = d.ID
	a.keepSettings()
	if d.Camera {
		a.startLive(d)
	}
	a.show()
}

// scan scans with the scanner, turns the webcam on, or takes a picture with it.
func (a *App) scan() {
	d, found := a.device()
	switch {
	case a.live != nil:
		a.live.force()
	case !found:
		// It may have been turned on since.
		a.findDevices(func(err error) {
			if d, found := a.device(); found && a.job == nil && a.live == nil {
				a.use(d)
			} else if !found {
				text := "No scanner or webcam was found.\n\nConnect one and turn it on. A scanner needs a driver for Windows (WIA). You can also import pictures."
				if err != nil {
					text += "\n\n" + err.Error()
				}
				a.wnd.Hwnd().MessageBox(text, appName, co.MB_ICONINFORMATION)
			}
		})
	default:
		a.use(d)
	}
}

func (a *App) use(d device.Device) {
	if d.Camera {
		a.startLive(d)
		a.show()
	} else {
		a.startScan(d)
	}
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
			if a.closing {
				a.closeWhenDone()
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

// busy tells whether pages are still to come.
func (a *App) busy() bool { return a.job != nil || a.making > 0 }

// closeWhenDone closes the window that waited for the last pages.
func (a *App) closeWhenDone() {
	if a.closing && !a.busy() {
		a.closing = false
		a.wnd.Hwnd().PostMessage(co.WM_CLOSE, 0, 0)
	}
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
	a.stopLive()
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

// ---- the webcam ----

// live is a webcam that is on.
type live struct {
	cancel context.CancelFunc
	name   string

	// What the window shows of it, only used on its thread.
	pic   *picture
	quad  [4]scan.Point // in the window, from 0 to 1
	sight scan.Sight

	mu    sync.Mutex
	cfg   config.Settings
	now   bool        // a picture is asked for
	room  image.Point // the size of the window that it shows in
	shown bool        // the last picture was shown: the next one may come
}

func (l *live) set(cfg *config.Settings) {
	l.mu.Lock()
	l.cfg = *cfg
	l.mu.Unlock()
}

func (l *live) force() {
	l.mu.Lock()
	l.now = true
	l.mu.Unlock()
}

func (l *live) resize(w, h int32) {
	l.mu.Lock()
	l.room = image.Pt(int(w), int(h))
	l.mu.Unlock()
}

func (a *App) startLive(d device.Device) {
	a.stopLive()
	a.tool = toolNone
	ctx, cancel := context.WithCancel(context.Background())
	l := &live{cancel: cancel, name: d.Name, cfg: *a.cfg, shown: true}
	a.live = l
	if rc, err := a.view.Hwnd().GetClientRect(); err == nil {
		l.resize(rc.Right, rc.Bottom)
	}
	// The webcam gives pictures as fast as it can. The newest one waits here
	// until the one before it has been looked at.
	newest := make(chan *scan.Bitmap, 1)
	go func() {
		err := a.system.Watch(ctx, d.ID, func(b *scan.Bitmap) {
			select {
			case <-newest:
			default:
			}
			newest <- b
		})
		close(newest)
		a.post(func() {
			if a.live == l { // it was not turned off here
				a.stopLive()
				a.show()
				if err != nil {
					a.wnd.Hwnd().MessageBox(err.Error(), appName, co.MB_ICONEXCLAMATION)
				}
			}
		})
	}()
	go func() {
		var w scan.Watcher
		for b := range newest {
			if ctx.Err() == nil {
				a.look(ctx, l, &w, b)
			}
		}
	}()
}

// look looks for paper in a picture of the webcam and shows it.
func (a *App) look(ctx context.Context, l *live, w *scan.Watcher, b *scan.Bitmap) {
	l.mu.Lock()
	cfg, now, room, shown := l.cfg, l.now, l.room, l.shown
	l.now, l.shown = false, false
	l.mu.Unlock()
	w.Auto = cfg.Auto
	if now {
		w.Force(time.Now())
	}
	s := w.Look(b, time.Now())
	if s.Picture != nil {
		a.post(func() { a.making++ })
		go func() {
			bits, quad, found := s.Picture()
			p := scan.NewPicture(bits, quad, found, cfg.DPI, cfg.Mode, cfg.Paper)
			p.Bits()
			a.post(func() {
				a.making--
				// A picture that was taken is kept, also when the webcam was
				// turned off just after it.
				a.add(p)
				a.closeWhenDone()
			})
		}()
	}
	if !shown { // the window is behind: skip this one
		return
	}
	fit := fitIn(b.W, b.H, room.X, room.Y)
	img := b.RGBA(fit.X, fit.Y)
	a.post(func() {
		l.mu.Lock()
		l.shown = true
		l.mu.Unlock()
		if ctx.Err() != nil || a.live != l {
			return
		}
		if l.pic == nil || l.pic.w != fit.X || l.pic.h != fit.Y {
			l.pic.free()
			l.pic = newPicture(fit.X, fit.Y)
		}
		if l.pic != nil {
			l.pic.set(img, img.Rect)
		}
		l.sight = s
		for i, p := range s.Quad {
			l.quad[i] = scan.Point{X: p.X / float64(b.W), Y: p.Y / float64(b.H)}
		}
		invalidate(a.view.Hwnd())
	})
}

// stopLive turns the webcam off.
func (a *App) stopLive() {
	if l := a.live; l != nil {
		a.live = nil
		l.cancel()
		l.pic.free()
		l.pic = nil
	}
}

// text tells what to do.
func (l *live) text(making int) string {
	switch s := l.sight; {
	case l.pic == nil:
		return "Starting the webcam..."
	case s.Progress > 0 && s.Picture == nil && !s.Taken:
		return fmt.Sprintf("Hold still... %d%%", int(s.Progress*100))
	case making > 0:
		return "Making the page..."
	case s.Taken:
		return "Done. Put the next sheet under the webcam, or press Esc to stop."
	case !s.Found:
		return "Put a sheet of paper under the webcam, on something darker."
	case !l.autoOn():
		return "Press Space to take the picture."
	}
	return "Hold still..."
}

func (l *live) autoOn() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg.Auto
}

// fitIn is the largest size of a shape that fits in a room.
func fitIn(w, h, roomW, roomH int) image.Point {
	roomW, roomH = max(roomW, 1), max(roomH, 1)
	if w*roomH > h*roomW {
		return image.Pt(roomW, max(h*roomW/w, 1))
	}
	return image.Pt(max(w*roomH/h, 1), roomH)
}
