//go:build windows

package ui

// The pages of the document, small and below each other, at the left of the
// window. A click shows a page.

import (
	"strconv"

	"github.com/mevdschee/scan4win/internal/scan"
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
}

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
	on.WmLButtonDown(func(p ui.WmMouse) {
		i := int((mousePos(p.Raw.LParam).Y + s.sy) / s.step())
		if s.app.job == nil {
			s.app.selectPage(i)
		}
	})
	on.Wm(co.WM_CONTEXTMENU, func(p ui.Wm) uintptr {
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

func (s *Strip) wheel(turn int32) { s.scrollTo(s.sy - turn*s.step()/240) }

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
	for p, pic := range s.thumbs {
		pic.free()
		delete(s.thumbs, p)
	}
}

// Refresh shows the pages as they are now.
func (s *Strip) Refresh() {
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
	for i, p := range a.doc.Pages() {
		top := int32(i)*s.step() - s.sy
		if top+s.step() <= 0 || top >= rc.Bottom {
			continue
		}
		cell := win.RECT{Left: a.px(2), Top: top + a.px(2), Right: rc.Right - a.px(2), Bottom: top + s.step() - a.px(2)}
		if i == a.doc.Index() && a.live == nil {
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
	procSelectObject.Call(hdc, old)
	edge := win.RECT{Left: rc.Right - 1, Right: rc.Right, Bottom: rc.Bottom}
	fillRect(hdc, &edge, colors.barLine)
	buf.show(uintptr(hdcW))
}
