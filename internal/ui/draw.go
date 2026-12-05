//go:build windows

package ui

// Pictures and icons, as Windows draws them.

import (
	"image"
	"image/color"
	"unsafe"

	"github.com/mevdschee/scan4win/internal/icons"
	"github.com/rodrigocfd/windigo/win"
)

// picture is a bitmap of 32 bits per pixel, selected in a memory DC from
// which it is drawn.
type picture struct {
	dc, bmp, old uintptr
	w, h         int
	pix          []byte // rows from the top down of blue, green, red and an unused byte
}

// newPicture makes a bitmap. It returns nil when Windows has no room for
// it.
func newPicture(w, h int) *picture {
	if w <= 0 || h <= 0 || w > 1<<15 || h > 1<<15 {
		return nil
	}
	dc, _, _ := procCreateCompatibleDC.Call(0)
	if dc == 0 {
		return nil
	}
	bi := bitmapInfoHeader{width: int32(w), height: -int32(h), planes: 1, bitCount: 32} // top down
	bi.size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIBSection.Call(dc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bmp == 0 || bits == nil {
		procDeleteDC.Call(dc)
		return nil
	}
	old, _, _ := procSelectObject.Call(dc, bmp)
	return &picture{dc: dc, bmp: bmp, old: old, w: w, h: h, pix: unsafe.Slice((*byte)(bits), w*h*4)}
}

func (p *picture) free() {
	if p == nil {
		return
	}
	procSelectObject.Call(p.dc, p.old)
	procDeleteObject.Call(p.bmp)
	procDeleteDC.Call(p.dc)
	p.pix = nil
}

// set copies a part of an image of the same size to the picture. An image
// has red first, Windows blue.
func (p *picture) set(img *image.RGBA, r image.Rectangle) {
	r = r.Intersect(img.Rect).Intersect(image.Rect(0, 0, p.w, p.h))
	if r.Empty() {
		return
	}
	procGdiFlush.Call() // before the pixels are written
	for y := r.Min.Y; y < r.Max.Y; y++ {
		src := img.Pix[img.PixOffset(r.Min.X, y):img.PixOffset(r.Max.X, y)]
		dst := p.pix[(y*p.w+r.Min.X)*4:]
		for i := 0; i+3 < len(src); i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 0xFF
		}
	}
}

// pictureOf makes a picture of an image, nil for none.
func pictureOf(img *image.RGBA) *picture {
	if img == nil {
		return nil
	}
	p := newPicture(img.Rect.Dx(), img.Rect.Dy())
	if p != nil {
		p.set(img, img.Rect)
	}
	return p
}

// blit draws a part of the picture: the rectangle src of it, at x, y.
func (p *picture) blit(hdc uintptr, x, y int32, src win.RECT) {
	procBitBlt.Call(hdc, uintptr(x), uintptr(y), uintptr(src.Right-src.Left), uintptr(src.Bottom-src.Top),
		p.dc, uintptr(src.Left), uintptr(src.Top), srcCopy)
}

// buffer is a memory device context, to paint a part of a window without
// flicker: what is drawn in it shows at once.
type buffer struct {
	hdc, bmp, old uintptr
	rc            win.RECT // the part of the window that it is
}

// newBuffer makes a buffer for a part of a window. What is drawn in it is
// drawn at the places of the window.
func newBuffer(hdc uintptr, rc win.RECT) *buffer {
	b := &buffer{rc: rc}
	b.hdc, _, _ = procCreateCompatibleDC.Call(hdc)
	b.bmp, _, _ = procCreateCompatibleBmp.Call(hdc, uintptr(max(1, rc.Right-rc.Left)), uintptr(max(1, rc.Bottom-rc.Top)))
	b.old, _, _ = procSelectObject.Call(b.hdc, b.bmp)
	procSetViewportOrgEx.Call(b.hdc, uintptr(-rc.Left), uintptr(-rc.Top), 0)
	return b
}

// show copies the buffer to the window and frees it.
func (b *buffer) show(hdc uintptr) {
	procSetViewportOrgEx.Call(b.hdc, 0, 0, 0)
	procBitBlt.Call(hdc, uintptr(b.rc.Left), uintptr(b.rc.Top), uintptr(b.rc.Right-b.rc.Left), uintptr(b.rc.Bottom-b.rc.Top),
		b.hdc, 0, 0, srcCopy)
	procSelectObject.Call(b.hdc, b.old)
	procDeleteObject.Call(b.bmp)
	procDeleteDC.Call(b.hdc)
}

// iconKey is an icon of a size in a colour.
type iconKey struct {
	name  string
	size  int
	color uint32
}

// iconCache holds the icons that were drawn, as bitmaps of 32 bits per
// pixel with the colours multiplied by how opaque they are, which is what
// AlphaBlend asks.
var iconCache = map[iconKey]*picture{}

// clearIcons frees the icons, which are made again when they are drawn.
func clearIcons() {
	for key, p := range iconCache {
		p.free()
		delete(iconCache, key)
	}
}

func getIcon(name string, size int, c uint32) *picture {
	key := iconKey{name, size, c}
	if p, ok := iconCache[key]; ok {
		return p
	}
	var p *picture
	if img, err := icons.Render(name, size, color.RGBA{uint8(c), uint8(c >> 8), uint8(c >> 16), 0xFF}); err == nil {
		if p = newPicture(size, size); p != nil {
			for i := 0; i+3 < len(p.pix); i += 4 {
				p.pix[i], p.pix[i+1], p.pix[i+2], p.pix[i+3] = img.Pix[i+2], img.Pix[i+1], img.Pix[i], img.Pix[i+3]
			}
		}
	}
	iconCache[key] = p
	return p
}

// drawIcon draws a Fluent icon of a size in a colour.
func drawIcon(hdc uintptr, name string, x, y int32, size int, c uint32) {
	p := getIcon(name, size, c)
	if p == nil {
		return
	}
	const blend = 0x01FF0000 // AC_SRC_OVER, all of it, AC_SRC_ALPHA
	procGdiAlphaBlend.Call(hdc, uintptr(x), uintptr(y), uintptr(size), uintptr(size), p.dc, 0, 0, uintptr(size), uintptr(size), blend)
}
