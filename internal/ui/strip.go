//go:build windows

package ui

// The pages of the document, small and below each other, at the left of the
// window. A click shows a page, and a page can be dragged to another place.

import (
	"strconv"

	"github.com/maussoft/scan4win/internal/scan"
	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"
)

// Strip is the window with the pages.
type Strip struct {
	app    *App
	ctl    *ui.Control
	sy     int32 // how far it is scrolled
	shown  int   // the page that was shown last
	count  int   // and how many there were
	thumbs map[*scan.Page]*picture
	held   *held    // the page that the mouse is down on
	noMenu bool     // the right button gave a page up, and opens no menu
	black  *picture // one pixel, for the shadow of a page that is dragged
}

// held is a page that the mouse is down on. It comes loose once the mouse
// moves, and is then dragged to another place: the other pages make room for
// it, and when it is let go it moves to the place that it is over.
type held struct {
	from  int       // its place
	to    int       // the place that it is over
	down  win.POINT // where the mouse went down
	loose bool      // it is dragged
	let   bool      // it was let go, and is on its way to its place
	grip  int32     // where it is held, from the top of the first page
	at    int32     // where the mouse is, from the top of the window
	by    int32     // how far it is from its own place
	shift []int32   // how far the other pages are from theirs
}

const (
	dragTimer = 1  // moves the pages while one is dragged
	dragTick  = 15 // ms between two steps of that
	// shadowBlend makes what is drawn a little darker, see shadow.
	shadowBlend = 0x00120000
)

func newStrip(parent ui.Parent, app *App) *Strip {
	s := &Strip{app: app, thumbs: map[*scan.Page]*picture{}}
	s.ctl = ui.NewControl(parent, ui.OptsControl().
		ClassName("scan4win.strip").
		ClassBrush(win.HBRUSH(0)).
		Style(co.WS_CHILD|co.WS_VISIBLE|co.WS_CLIPSIBLINGS|co.WS_VSCROLL).
		ExStyle(co.WS_EX_LEFT).
		Position(0, 40).Size(10, 60))
	on := s.ctl.On()
	on.WmSize(func(_ ui.WmSize) { s.scrollTo(s.sy) })
	on.WmEraseBkgnd(func(_ ui.WmEraseBkgnd) int { return 1 })
	on.WmPaint(s.paint)
	on.WmLButtonDown(func(p ui.WmMouse) { s.down(mousePos(p.Raw.LParam)) })
	on.WmLButtonDblClk(func(p ui.WmMouse) { s.down(mousePos(p.Raw.LParam)) }) // the second of two fast clicks
	on.WmMouseMove(func(p ui.WmMouse) { s.move(mousePos(p.Raw.LParam)) })
	on.WmLButtonUp(func(p ui.WmMouse) { s.up(mousePos(p.Raw.LParam)) })
	on.WmRButtonDown(func(_ ui.WmMouse) {
		s.noMenu = s.dragging()
		s.drop()
	})
	on.WmCaptureChanged(func(_ ui.WmCaptureChanged) {
		if h := s.held; h != nil && !h.let { // another window took the mouse
			s.forget()
		}
	})
	on.WmTimer(dragTimer, s.tick)
	on.Wm(co.WM_CONTEXTMENU, func(p ui.Wm) uintptr {
		quiet := s.noMenu
		s.noMenu = false
		if quiet {
			return 0
		}
		if pt, at := mousePos(p.LParam), mousePos(p.LParam); s.app.job == nil && s.Hwnd().ScreenToClientPt(&pt) == nil {
			if i := int((pt.Y + s.sy) / s.step()); i < s.app.doc.Len() {
				s.app.selectPage(i)
				s.app.contextMenu(at)
			}
		}
		return 0
	})
	on.Wm(co.WM_VSCROLL, func(p ui.Wm) uintptr {
		var si win.SCROLLINFO
		si.SetCbSize()
		si.Mask = co.SIF_ALL
		if s.Hwnd().GetScrollInfo(co.SBB_VERT, &si) != nil {
			return 0
		}
		pos := si.Pos
		switch uint16(p.WParam) {
		case 0: // SB_LINEUP
			pos -= s.step() / 3
		case 1: // SB_LINEDOWN
			pos += s.step() / 3
		case 2: // SB_PAGEUP
			pos -= int32(si.Page)
		case 3: // SB_PAGEDOWN
			pos += int32(si.Page)
		case 4, 5: // SB_THUMBPOSITION, SB_THUMBTRACK
			pos = si.TrackPos
		case 6: // SB_TOP
			pos = 0
		case 7: // SB_BOTTOM
			pos = si.Max
		}
		s.scrollTo(pos)
		return 0
	})
	on.WmDestroy(s.clear)
	return s
}

func (s *Strip) Hwnd() win.HWND { return s.ctl.Hwnd() }

// Width is how wide the strip is when there are pages.
func (s *Strip) Width() int32 { return s.app.px(124) + metric(2, s.app.dpi) } // SM_CXVSCROLL

// step is the height of a page in the strip.
func (s *Strip) step() int32 { return s.app.px(142) }

func (s *Strip) wheel(turn int32) {
	s.scrollTo(s.sy - turn*s.step()/240)
	if s.dragging() { // the page stays under the mouse
		s.place()
	}
}

func (s *Strip) scrollTo(pos int32) {
	h := s.Hwnd()
	if h == 0 {
		return
	}
	rc, _ := h.GetClientRect()
	all := s.step() * int32(s.app.doc.Len())
	s.sy = max(0, min(pos, all-rc.Bottom))
	var si win.SCROLLINFO
	si.SetCbSize()
	si.Mask = co.SIF_RANGE | co.SIF_PAGE | co.SIF_POS | co.SIF(0x0008) // SIF_DISABLENOSCROLL
	si.Max, si.Page, si.Pos = max(all-1, 0), uint32(max(rc.Bottom, 1)), s.sy
	h.SetScrollInfo(co.SBB_VERT, &si, true)
	invalidate(h)
}

func (s *Strip) clear() {
	s.forget()
	for p, pic := range s.thumbs {
		pic.free()
		delete(s.thumbs, p)
	}
	s.black.free()
	s.black = nil
}

// ---- dragging a page to another place ----

// down shows the page that the mouse goes down on, and holds it.
func (s *Strip) down(pt win.POINT) {
	if h := s.held; h != nil && h.let {
		s.settle() // at once: the pages are where they go
	}
	s.drop()
	a := s.app
	i := int((pt.Y + s.sy) / s.step())
	if a.job != nil || i < 0 || i >= a.doc.Len() {
		return
	}
	a.selectPage(i)
	if a.doc.Len() > 1 {
		s.held = &held{from: i, to: i, down: pt}
		procSetCapture.Call(uintptr(s.Hwnd()))
	}
}

func (s *Strip) move(pt win.POINT) {
	h := s.held
	if h == nil || h.let {
		return
	}
	if !h.loose {
		// A hand that clicks moves a little: SM_CXDRAG and SM_CYDRAG tell
		// how far.
		dx, dy := pt.X-h.down.X, pt.Y-h.down.Y
		if max(dx, -dx) <= metric(68, s.app.dpi) && max(dy, -dy) <= metric(69, s.app.dpi) {
			return
		}
		h.loose = true
		h.grip = h.down.Y + s.sy
		h.shift = make([]int32, s.app.doc.Len())
		s.Hwnd().SetTimer(dragTimer, dragTick)
	}
	h.at = pt.Y
	s.place()
}

// place puts the page that is dragged where the mouse is.
func (s *Strip) place() {
	h := s.held
	step, from, last := s.step(), int32(h.from), int32(len(h.shift)-1)
	// It stays among the pages.
	h.by = max(-from*step, min(h.at+s.sy-h.grip, (last-from)*step))
	// It takes the place of a page once it is over half of it.
	h.to = int((from*step + h.by + step/2) / step)
	invalidate(s.Hwnd())
}

// up lets the page go. A page that was not dragged was clicked: it is shown
// already.
func (s *Strip) up(pt win.POINT) {
	h := s.held
	if h == nil || h.let {
		return
	}
	if !h.loose {
		s.drop()
		return
	}
	h.at = pt.Y
	s.place()
	h.let = true // tick brings it to its place
	procReleaseCapture.Call()
}

// tick moves the pages a step on their way: the ones that make room, and the
// one that was let go. Near an end of the strip a page that is dragged
// scrolls the pages.
func (s *Strip) tick() {
	h := s.held
	if h == nil || !h.loose {
		s.Hwnd().KillTimer(dragTimer)
		return
	}
	a, step := s.app, s.step()
	if rc, err := s.Hwnd().GetClientRect(); err == nil && !h.let {
		edge, by := a.px(40), int32(0)
		if h.at < edge {
			by = -min((edge-h.at+2)/3, a.px(14))
		} else if h.at > rc.Bottom-edge {
			by = min((h.at-rc.Bottom+edge+2)/3, a.px(14))
		}
		if before := s.sy; by != 0 {
			if s.scrollTo(s.sy + by); s.sy != before {
				s.place()
			}
		}
	}
	// Fast at first and slower near the end.
	moved := false
	nearer := func(v *int32, to int32) {
		if d := to - *v; d != 0 {
			by := max((max(d, -d)+2)/3, min(max(d, -d), a.px(3)))
			if d < 0 {
				by = -by
			}
			*v += by
			moved = true
		}
	}
	for i := range h.shift {
		to := int32(0)
		if i > h.from && i <= h.to {
			to = -step
		} else if i < h.from && i >= h.to {
			to = step
		}
		nearer(&h.shift[i], to)
	}
	if h.let {
		if nearer(&h.by, int32(h.to-h.from)*step); !moved {
			s.settle()
			return
		}
	}
	if moved {
		invalidate(s.Hwnd())
	}
}

// settle puts the page that was let go at its place in the document.
func (s *Strip) settle() {
	h, a := s.held, s.app
	s.forget()
	if h.to != h.from && a.job == nil && a.doc.Index() == h.from && a.doc.Len() == len(h.shift) {
		a.doc.Move(h.to - h.from)
		a.changed()
	}
}

// dragging tells whether a page is dragged.
func (s *Strip) dragging() bool { return s.held != nil && s.held.loose && !s.held.let }

// drop gives up the page that is held: it stays where it was.
func (s *Strip) drop() {
	if h := s.held; h != nil {
		s.forget()
		if !h.let {
			procReleaseCapture.Call()
		}
	}
}

// forget is drop for when the mouse was let go or taken already.
func (s *Strip) forget() {
	if h := s.held; h != nil {
		s.held = nil
		if h.loose {
			s.Hwnd().KillTimer(dragTimer)
			invalidate(s.Hwnd())
		}
	}
}

// ---- showing the pages ----

// Refresh shows the pages as they are now.
func (s *Strip) Refresh() {
	s.drop() // the pages are where the document has them
	doc := &s.app.doc
	keep := map[*scan.Page]bool{}
	size := int(s.app.px(112))
	for _, p := range doc.Pages() {
		keep[p] = true
	}
	for p, pic := range s.thumbs {
		if !keep[p] || max(pic.size()) != size {
			pic.free()
			delete(s.thumbs, p)
		}
	}
	for _, p := range doc.Pages() {
		if s.thumbs[p] == nil {
			b := p.Bits()
			at := fitIn(b.W, b.H, size, size)
			s.thumbs[p] = pictureOf(b.RGBA(at.X, at.Y))
		}
	}
	// The page that is shown is in sight, when it is another one than before.
	pos := s.sy
	if rc, err := s.Hwnd().GetClientRect(); err == nil && (s.shown != doc.Index() || s.count != doc.Len()) {
		top := int32(doc.Index()) * s.step()
		pos = max(min(pos, top), top+s.step()-rc.Bottom)
	}
	s.shown, s.count = doc.Index(), doc.Len()
	s.scrollTo(pos)
}

// size is the width and the height of a picture.
func (p *picture) size() (int, int) {
	if p == nil {
		return 0, 0
	}
	return p.w, p.h
}

func (s *Strip) paint() {
	h := s.Hwnd()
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
	a := s.app
	buf := newBuffer(uintptr(hdcW), rc)
	hdc := buf.hdc
	fillRect(hdc, &rc, colors.bar)
	old, _, _ := procSelectObject.Call(hdc, a.font)
	procSetBkMode.Call(hdc, 1) // TRANSPARENT
	drag := s.held
	if drag != nil && !drag.loose {
		drag = nil
	}
	for i, p := range a.doc.Pages() {
		top := int32(i)*s.step() - s.sy
		if drag != nil && i < len(drag.shift) {
			if i == drag.from {
				continue // it is painted last, over the others
			}
			top += drag.shift[i]
		}
		s.paintPage(hdc, rc, i, p, top, false)
	}
	edge := win.RECT{Left: rc.Right - 1, Right: rc.Right, Bottom: rc.Bottom}
	fillRect(hdc, &edge, colors.barLine)
	if drag != nil && drag.from < a.doc.Len() {
		s.paintPage(hdc, rc, drag.from, a.doc.Pages()[drag.from], int32(drag.from)*s.step()-s.sy+drag.by, !drag.let)
	}
	procSelectObject.Call(hdc, old)
	buf.show(uintptr(hdcW))
}

// paintPage paints a small page with its number, top pixels from the top of
// the window. One that is dragged is loose from the others.
func (s *Strip) paintPage(hdc uintptr, rc win.RECT, i int, p *scan.Page, top int32, loose bool) {
	a := s.app
	if top+s.step() <= 0 || top >= rc.Bottom {
		return
	}
	cell := win.RECT{Left: a.px(2), Top: top + a.px(2), Right: rc.Right - a.px(2), Bottom: top + s.step() - a.px(2)}
	if loose {
		s.shadow(hdc, cell)
		roundRect(hdc, cell, a.px(6), colors.checked, colors.accent)
	} else if i == a.doc.Index() {
		roundRect(hdc, cell, a.px(6), colors.checked, colors.checkedLine)
	}
	if pic := s.thumbs[p]; pic != nil {
		w, hgt := int32(pic.w), int32(pic.h)
		x, y := (rc.Right-w)/2, top+a.px(6)+(a.px(112)-hgt)/2
		frame(hdc, win.RECT{Left: x - 1, Top: y - 1, Right: x + w + 1, Bottom: y + hgt + 1}, 1, colors.textDisabled)
		pic.blit(hdc, x, y, win.RECT{Right: w, Bottom: hgt})
	}
	procSetTextColor.Call(hdc, uintptr(colors.text))
	text := win.RECT{Left: 0, Top: top + a.px(119), Right: rc.Right, Bottom: top + a.px(139)}
	drawText(hdc, strconv.Itoa(i+1), &text, dtSingleLine|dtCenter|dtVCenter|dtNoPrefix)
}

// shadow paints the shadow of a page that is dragged: below it, and darker
// near it.
func (s *Strip) shadow(hdc uintptr, cell win.RECT) {
	if s.black == nil {
		if s.black = newPicture(1, 1); s.black == nil {
			return
		}
		copy(s.black.pix, []byte{0, 0, 0, 0xFF})
	}
	a := s.app
	for d := a.px(6); d > 0; d -= max(a.px(1), 1) {
		rc := win.RECT{Left: cell.Left - d/2, Top: cell.Top + a.px(3) - d/2, Right: cell.Right + d/2, Bottom: cell.Bottom + a.px(3) + d}
		procGdiAlphaBlend.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right-rc.Left), uintptr(rc.Bottom-rc.Top),
			s.black.dc, 0, 0, 1, 1, shadowBlend)
	}
}
