// Package scan is what scan4win does with pictures: pages that are cut out of
// what a scanner, a webcam or a JPEG file gave, the search for the paper in a
// photo, the guess of its size, and the PDF and PNG files. It has no user
// interface and works on any platform.
package scan

import (
	"bytes"
	"errors"
	"image"
	"image/draw"
	_ "image/jpeg" // the formats that are imported
	_ "image/png"
	"runtime"
	"sync"
)

// maxPixels is the largest picture that is read, so that a small file that
// says it is a million by a million does not take all memory.
const maxPixels = 1 << 28

// Bitmap is a picture of one byte per pixel (grey) or three (red, green and
// blue), without room between the rows.
type Bitmap struct {
	W, H, N int
	Pix     []byte
}

// NewBitmap makes a black picture of n bytes per pixel.
func NewBitmap(w, h, n int) *Bitmap {
	return &Bitmap{W: w, H: h, N: n, Pix: make([]byte, w*h*n)}
}

// FromImage copies an image. What is transparent in it becomes white.
func FromImage(img image.Image) *Bitmap {
	r := img.Bounds()
	w, h := r.Dx(), r.Dy()
	if g, ok := img.(*image.Gray); ok {
		b := NewBitmap(w, h, 1)
		for y := range h {
			copy(b.Pix[y*w:(y+1)*w], g.Pix[g.PixOffset(r.Min.X, r.Min.Y+y):])
		}
		return b
	}
	b := NewBitmap(w, h, 3)
	// A row at a time: a copy of all of a large photo would take its size
	// in memory again.
	rows(h, func(from, to int) {
		line := image.NewRGBA(image.Rect(0, 0, w, 1))
		for y := from; y < to; y++ {
			draw.Draw(line, line.Rect, image.White, image.Point{}, draw.Src)
			draw.Draw(line, line.Rect, img, image.Pt(r.Min.X, r.Min.Y+y), draw.Over)
			dst := b.Pix[y*w*3 : (y+1)*w*3]
			for x := range w {
				copy(dst[x*3:x*3+3], line.Pix[x*4:])
			}
		}
	})
	return b
}

// Decode reads a JPEG or a PNG file, and turns a photo upright that was taken
// with the camera on its side.
func Decode(data []byte) (*Bitmap, error) {
	c, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("This is not a JPEG or PNG picture.")
	}
	if c.Width <= 0 || c.Height <= 0 || c.Width > maxPixels/c.Height {
		return nil, errors.New("The picture is too large.")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return FromImage(img).orient(Orientation(bytes.NewReader(data))), nil
}

// orient undoes an EXIF orientation.
func (b *Bitmap) orient(o int) *Bitmap {
	if o < 2 || o > 8 {
		return b
	}
	w, h := b.W, b.H
	if o >= 5 {
		w, h = h, w
	}
	out := NewBitmap(w, h, b.N)
	for y := range h {
		for x := range w {
			sx, sy := x, y
			switch o {
			case 2:
				sx = b.W - 1 - x
			case 3:
				sx, sy = b.W-1-x, b.H-1-y
			case 4:
				sy = b.H - 1 - y
			case 5:
				sx, sy = y, x
			case 6:
				sx, sy = y, b.H-1-x
			case 7:
				sx, sy = b.W-1-y, b.H-1-x
			case 8:
				sx, sy = b.W-1-y, x
			}
			copy(out.Pix[(y*w+x)*b.N:(y*w+x+1)*b.N], b.Pix[(sy*b.W+sx)*b.N:])
		}
	}
	return out
}

// Gray returns the picture in shades of grey.
func (b *Bitmap) Gray() *Bitmap {
	if b.N == 1 {
		return b
	}
	g := NewBitmap(b.W, b.H, 1)
	for i := range g.Pix {
		p := b.Pix[i*3 : i*3+3]
		g.Pix[i] = uint8((299*int(p[0]) + 587*int(p[1]) + 114*int(p[2]) + 500) / 1000)
	}
	return g
}

// RGBA returns the picture as an image, scaled to a size. A pixel of a smaller
// picture is the mean of the pixels it covers.
func (b *Bitmap) RGBA(w, h int) *image.RGBA {
	w, h = max(w, 1), max(h, 1)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			y0 := y * b.H / h
			y1 := max((y+1)*b.H/h, y0+1)
			for x := range w {
				x0 := x * b.W / w
				x1 := max((x+1)*b.W/w, x0+1)
				var sum [3]int
				for sy := y0; sy < y1; sy++ {
					line := b.Pix[(sy*b.W+x0)*b.N : (sy*b.W+x1)*b.N]
					if b.N == 1 {
						for _, v := range line {
							sum[0] += int(v)
						}
						continue
					}
					for i := 0; i+2 < len(line); i += 3 {
						sum[0] += int(line[i])
						sum[1] += int(line[i+1])
						sum[2] += int(line[i+2])
					}
				}
				if b.N == 1 {
					sum[1], sum[2] = sum[0], sum[0]
				}
				n := (y1 - y0) * (x1 - x0)
				d := img.Pix[y*img.Stride+x*4:]
				d[0], d[1], d[2], d[3] = uint8((sum[0]+n/2)/n), uint8((sum[1]+n/2)/n), uint8((sum[2]+n/2)/n), 0xFF
			}
		}
	})
	return img
}

// rows divides the rows of a picture over the processors.
func rows(h int, f func(from, to int)) {
	n := min(runtime.GOMAXPROCS(0), max(1, h/16))
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { f(i*h/n, (i+1)*h/n) })
	}
	wg.Wait()
}
