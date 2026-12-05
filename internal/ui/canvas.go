//go:build windows

package ui

// The largest part of the window: the page that is shown, as large as fits, the
// picture that it comes from with the corners of the paper, or what the webcam
// sees.

import (
	"image"
	"math"

	"github.com/mevdschee/scan4win/internal/scan"
	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"
)

const (
	// Colours, as Windows counts them: blue first.
	boxLine   = 0x00D77800 // around the box of a crop, and between the corners
	foundLine = 0x00209AFF // around paper that the webcam sees
	takenLine = 0x0040B020 // and that is being taken, or was
	bannerBg  = 0x00303030
	bannerFg  = 0x00FFFFFF

	// paleBlend makes what is drawn paler: two fifths of the way to the
	// white that is blended over it. It is a BLENDFUNCTION.
	paleBlend = 0x00660000
)

// Canvas is the window with the page.
type Canvas struct {
	app *App
	ctl *ui.Control

	pic  *picture     // what is shown, in the size that it is shown in
	bits *scan.Bitmap // and what it was made of
	at   win.POINT    // where it is in the window

	boxing         bool // a box is being drawn
	boxFrom, boxTo image.Point

	quad scan.Quad // the corners, on the picture that the page comes from
	held int       // the corner that is moved, -1 for none

	white  *picture // a white pixel, to make what is cut off paler
	noMenu bool     // the right button gave something up, and opens no menu
}

func newCanvas(parent ui.Parent, app *App) *Canvas {
	c := &Canvas{app: app, held: -1}
	c.ctl = ui.NewControl(parent, ui.OptsControl().
		ClassName("scan4win.canvas").
		ClassBrush(win.HBRUSH(0)).
		Style(co.WS_CHILD|co.WS_VISIBLE|co.WS_CLIPSIBLINGS).
		ExStyle(co.WS_EX_LEFT).
		Position(10, 40).Size(400, 60))
	c.events()
	return c
}

func (c *Canvas) Hwnd() win.HWND { return c.ctl.Hwnd() }

// Refresh shows the document, the corners or the webcam as they are now.
func (c *Canvas) Refresh() {
	c.drop()
	p := c.app.page()
	if p != nil && c.app.tool == toolCorners {
		c.quad = p.Quad
	}
	c.fit()
}

// fit makes what is shown in the size of the window.
func (c *Canvas) fit() {
	h := c.Hwnd()
	if h == 0 {
		return
	}
	defer invalidate(h)
	rc, _ := h.GetClientRect()
	if l := c.app.live; l != nil {
		l.resize(rc.Right, rc.Bottom)
	}
	p := c.app.page()
	if p == nil {
		c.pic.free()
		c.pic, c.bits = nil, nil
		return
	}
	bits := p.Bits()
	if c.app.tool == toolCorners {
		bits = p.Source()
	}
	m := c.app.px(16)
	size := fitIn(bits.W, bits.H, int(rc.Right-2*m), int(rc.Bottom-2*m))
	if c.bits != bits || c.pic == nil || c.pic.w != size.X || c.pic.h != size.Y {
		c.pic.free()
		c.pic, c.bits = pictureOf(bits.RGBA(size.X, size.Y)), bits
	}
	c.at = win.POINT{X: (rc.Right - int32(size.X)) / 2, Y: (rc.Bottom - int32(size.Y)) / 2}
}

// ---- the mouse ----

func (c *Canvas) events() {
	on := c.ctl.On()
	on.WmSize(func(_ ui.WmSize) { c.fit() })
	on.WmEraseBkgnd(func(_ ui.WmEraseBkgnd) int { return 1 })
	on.WmPaint(c.paint)
	on.WmDestroy(func() {
		c.pic.free()
		c.white.free()
		c.pic, c.white = nil, nil
	})
	on.WmLButtonDown(func(p ui.WmMouse) { c.down(mousePos(p.Raw.LParam)) })
	on.WmLButtonDblClk(func(p ui.WmMouse) { c.down(mousePos(p.Raw.LParam)) })
	on.WmMouseMove(func(p ui.WmMouse) {
		if c.dragging() {
			c.move(mousePos(p.Raw.LParam))
		}
	})
	on.WmLButtonUp(func(p ui.WmMouse) {
		if c.dragging() {
			c.move(mousePos(p.Raw.LParam))
			c.up()
		}
	})
	on.WmRButtonDown(func(_ ui.WmMouse) {
		c.noMenu = c.dragging()
		c.drop()
	})
	on.Wm(co.WM_CONTEXTMENU, func(p ui.Wm) uintptr {
		quiet := c.noMenu
		c.noMenu = false
		if !quiet && c.app.page() != nil {
			c.app.contextMenu(mousePos(p.LParam))
		}
		return 0
	})
	on.WmCaptureChanged(func(_ ui.WmCaptureChanged) {
		if c.dragging() { // another window took the mouse
			c.boxing, c.held = false, -1
			invalidate(c.Hwnd())
		}
	})
	on.Wm(co.WM_SETCURSOR, func(p ui.Wm) uintptr {
		h := c.Hwnd()
		if win.HWND(p.WParam) == h && uint16(p.LParam) == htClient && c.pic != nil && c.app.job == nil {
			if pt, err := win.GetCursorPos(); err == nil && h.ScreenToClientPt(&pt) == nil {
				cursor := uintptr(0)
				switch {
				case c.app.tool == toolCrop && inRect(c.area(), pt):
					cursor = idcCross
				case c.app.tool == toolCorners && c.corner(pt) >= 0:
					cursor = idcHand
				}
				if cursor != 0 {
					procSetCursor.Call(loadCursor(cursor))
					return 1
				}
			}
		}
		return h.DefWindowProc(p.Msg, p.WParam, p.LParam)
	})
}

// area is where the picture is in the window.
func (c *Canvas) area() win.RECT {
	if c.pic == nil {
		return win.RECT{}
	}
	return win.RECT{Left: c.at.X, Top: c.at.Y, Right: c.at.X + int32(c.pic.w), Bottom: c.at.Y + int32(c.pic.h)}
}

// on is the place on the picture of a place in the window, from 0 to 1 and not
// outside it.
func (c *Canvas) on(pt win.POINT) (float64, float64) {
	return min(max(float64(pt.X-c.at.X)/float64(c.pic.w), 0), 1), min(max(float64(pt.Y-c.at.Y)/float64(c.pic.h), 0), 1)
}

// corners are the corners of the paper in the window.
func (c *Canvas) corners() (pts [4]win.POINT) {
	for i, p := range c.quad {
		pts[i] = win.POINT{X: c.at.X + int32(math.Round(p.X*float64(c.pic.w)/float64(c.bits.W))),
			Y: c.at.Y + int32(math.Round(p.Y*float64(c.pic.h)/float64(c.bits.H)))}
	}
	return pts
}

// corner is the corner that is under the mouse, -1 for none.
func (c *Canvas) corner(pt win.POINT) int {
	best, near := -1, c.app.px(18)*c.app.px(18)
	for i, p := range c.corners() {
		if d := (p.X-pt.X)*(p.X-pt.X) + (p.Y-pt.Y)*(p.Y-pt.Y); d <= near {
			best, near = i, d
		}
	}
	return best
}

func (c *Canvas) down(pt win.POINT) {
	if c.pic == nil || c.app.job != nil {
		return
	}
	switch c.app.tool {
	case toolCrop:
		if !inRect(c.area(), pt) {
			return
		}
		c.boxing = true
		c.boxFrom = c.onPage(pt)
		c.boxTo = c.boxFrom
	case toolCorners:
		if c.held = c.corner(pt); c.held < 0 {
			return
		}
	default:
		return
	}
	procSetCapture.Call(uintptr(c.Hwnd()))
}

// onPage is the pixel of the page that is nearest to a place in the window.
func (c *Canvas) onPage(pt win.POINT) image.Point {
	x, y := c.on(pt)
	return image.Pt(int(x*float64(c.bits.W)+0.5), int(y*float64(c.bits.H)+0.5))
}

func (c *Canvas) move(pt win.POINT) {
	if c.boxing {
		c.boxTo = c.onPage(pt)
	} else {
		x, y := c.on(pt)
		q := c.quad
		q[c.held] = scan.Point{X: x * float64(c.bits.W), Y: y * float64(c.bits.H)}
		if q.Valid() { // it stays a sheet
			c.quad = q
		}
	}
	invalidate(c.Hwnd())
}

func (c *Canvas) up() {
	boxing := c.boxing
	box := image.Rectangle{Min: c.boxFrom, Max: c.boxTo}.Canon()
	least := max(c.bits.W/c.pic.w, 1) * 4
	c.drop()
	// A box that is no more than a click is a slip of the hand.
	if boxing && box.Dx() >= least && box.Dy() >= least {
		c.app.edit(func(p *scan.Page) *scan.Page { return p.Crop(box) })
	}
}

func (c *Canvas) dragging() bool { return c.boxing || c.held >= 0 }

// drop gives up what is being done with the mouse.
func (c *Canvas) drop() {
	if c.dragging() {
		c.boxing, c.held = false, -1
		procReleaseCapture.Call()
		invalidate(c.Hwnd())
	}
}

// apply makes the page of what is between the corners.
func (c *Canvas) apply() {
	if c.app.tool != toolCorners {
		return
	}
	c.drop()
	q := c.quad
	if p := c.app.page(); p == nil || p.Quad == q {
		c.app.setTool(toolNone)
		return
	}
	c.app.edit(func(p *scan.Page) *scan.Page { return p.SetCorners(q, c.app.cfg.Paper) })
}

// ---- painting ----

func (c *Canvas) paint() {
	h := c.Hwnd()
	var ps win.PAINTSTRUCT
	hdcW, err := h.BeginPaint(&ps)
	if err != nil {
		return
	}
	defer h.EndPaint(&ps)
	rc, _ := h.GetClientRect()
	if rc.Right <= 0 || rc.Bottom <= 0 {
		return
	}
	a := c.app
	buf := newBuffer(uintptr(hdcW), rc)
	hdc := buf.hdc
	old, _, _ := procSelectObject.Call(hdc, a.font)
	procSetBkMode.Call(hdc, 1) // TRANSPARENT
	fillRect(hdc, &rc, colors.window)
	switch {
	case a.live != nil:
		c.paintLive(hdc, rc)
	case c.pic != nil:
		c.paintPage(hdc)
	case a.status == "":
		c.paintText(hdc, rc)
	}
	switch {
	case a.status != "":
		c.banner(hdc, rc, a.status, 0)
	case a.live != nil:
		c.banner(hdc, rc, a.live.text(a.making), a.live.sight.Progress)
	case a.tool == toolCorners:
		c.banner(hdc, rc, "Drag the corners to those of the paper. Enter applies, Esc cancels.", 0)
	case a.tool == toolCrop && !c.boxing:
		c.banner(hdc, rc, "Drag a box around what is to stay. Esc cancels.", 0)
	}
	procSelectObject.Call(hdc, old)
	buf.show(uintptr(hdcW))
}

func (c *Canvas) paintPage(hdc uintptr) {
	rc := c.area()
	frame(hdc, win.RECT{Left: rc.Left - 1, Top: rc.Top - 1, Right: rc.Right + 1, Bottom: rc.Bottom + 1}, 1, colors.textDisabled)
	c.pic.blit(hdc, rc.Left, rc.Top, win.RECT{Right: int32(c.pic.w), Bottom: int32(c.pic.h)})
	if c.boxing {
		r := image.Rectangle{Min: c.boxFrom, Max: c.boxTo}.Canon()
		band := win.RECT{
			Left: int32(r.Min.X * c.pic.w / c.bits.W), Top: int32(r.Min.Y * c.pic.h / c.bits.H),
			Right: int32(r.Max.X * c.pic.w / c.bits.W), Bottom: int32(r.Max.Y * c.pic.h / c.bits.H)}
		if band.Right > band.Left && band.Bottom > band.Top {
			c.pale(hdc, rc)
			c.pic.blit(hdc, rc.Left+band.Left, rc.Top+band.Top, band)
			frame(hdc, win.RECT{Left: rc.Left + band.Left, Top: rc.Top + band.Top, Right: rc.Left + band.Right, Bottom: rc.Top + band.Bottom}, 1, boxLine)
		}
	}
	if c.app.tool == toolCorners {
		pts := c.corners()
		outline(hdc, pts, c.app.px(2), boxLine)
		r := c.app.px(7)
		for _, p := range pts {
			pen, _, _ := procCreatePen.Call(0, uintptr(c.app.px(2)), boxLine)
			oldPen, _, _ := procSelectObject.Call(hdc, pen)
			oldBrush, _, _ := procSelectObject.Call(hdc, solidBrush(0x00FFFFFF))
			procEllipse.Call(hdc, uintptr(p.X-r), uintptr(p.Y-r), uintptr(p.X+r), uintptr(p.Y+r))
			procSelectObject.Call(hdc, oldPen)
			procSelectObject.Call(hdc, oldBrush)
			procDeleteObject.Call(pen)
		}
	}
}

// outline draws lines from corner to corner.
func outline(hdc uintptr, pts [4]win.POINT, width int32, color uint32) {
	for i, p := range pts {
		n := pts[(i+1)%4]
		line(hdc, p.X, p.Y, n.X, n.Y, width, color)
	}
}

// paintLive paints what the webcam sees, with a line around the paper.
func (c *Canvas) paintLive(hdc uintptr, rc win.RECT) {
	l := c.app.live
	if l.pic == nil {
		return
	}
	w, h := int32(l.pic.w), int32(l.pic.h)
	x, y := (rc.Right-w)/2, (rc.Bottom-h)/2
	l.pic.blit(hdc, x, y, win.RECT{Right: w, Bottom: h})
	if !l.sight.Found {
		return
	}
	var pts [4]win.POINT
	for i, p := range l.quad {
		pts[i] = win.POINT{X: x + int32(p.X*float64(w)), Y: y + int32(p.Y*float64(h))}
	}
	color := uint32(foundLine)
	if l.sight.Progress > 0 || l.sight.Taken {
		color = takenLine
	}
	outline(hdc, pts, c.app.px(4), color)
}

// banner paints a text at the bottom, with how far something is.
func (c *Canvas) banner(hdc uintptr, rc win.RECT, text string, progress float64) {
	a := c.app
	w, h := textWidth(hdc, text)+a.px(32), a.px(34)
	x, y := (rc.Right-w)/2, rc.Bottom-h-a.px(14)
	box := win.RECT{Left: x, Top: y, Right: x + w, Bottom: y + h}
	roundRect(hdc, box, a.px(10), bannerBg, noColor)
	if progress > 0 && progress < 1 {
		part := win.RECT{Left: x + a.px(8), Top: box.Bottom - a.px(5), Right: x + a.px(8) + int32(float64(w-a.px(16))*progress), Bottom: box.Bottom - a.px(2)}
		fillRect(hdc, &part, takenLine)
	}
	procSetTextColor.Call(hdc, bannerFg)
	drawText(hdc, text, &box, dtSingleLine|dtCenter|dtVCenter|dtNoPrefix)
}

// pale makes a part of what is painted paler.
func (c *Canvas) pale(hdc uintptr, rc win.RECT) {
	if c.white == nil {
		if c.white = newPicture(1, 1); c.white == nil {
			return
		}
		copy(c.white.pix, []byte{0xFF, 0xFF, 0xFF, 0xFF})
	}
	procGdiAlphaBlend.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right-rc.Left), uintptr(rc.Bottom-rc.Top),
		c.white.dc, 0, 0, 1, 1, paleBlend)
}

// paintText tells what to do when there are no pages.
func (c *Canvas) paintText(hdc uintptr, rc win.RECT) {
	text := "Click Scan to scan a page.\n\nOr drop pictures here: the paper is cut out of them."
	if d, found := c.app.device(); found && d.Camera {
		text = "Click Start Webcam and put a sheet of paper under it.\n\nOr drop pictures here: the paper is cut out of them."
	} else if !found && !c.app.looking {
		text = "No scanner or webcam was found. Connect one and press F5.\n\nOr drop pictures here: the paper is cut out of them."
	}
	m := c.app.px(24)
	all := win.RECT{Left: m, Top: 0, Right: max(m, rc.Right-m), Bottom: rc.Bottom}
	size := all
	h := drawText(hdc, text, &size, dtWordBreak|dtCenter|dtNoPrefix|dtCalcRect)
	all.Top = max((rc.Bottom-h)/2, 0)
	procSetTextColor.Call(hdc, uintptr(colors.text))
	drawText(hdc, text, &all, dtWordBreak|dtCenter|dtNoPrefix)
}
