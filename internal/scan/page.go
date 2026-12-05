package scan

import (
	"image"
	"math"
	"sync"
)

// Mode is what the colours of a page are.
type Mode string

const (
	ModeColor Mode = "color"
	ModeGray  Mode = "gray"
	ModeBW    Mode = "bw"
)

// Modes lists the modes, in the order of the menu.
var Modes = []Mode{ModeColor, ModeGray, ModeBW}

// Look is how a page is made of the picture that it comes from.
type Look struct {
	Quad  Quad    // where the page is on the picture
	W, H  float64 // its size in inches
	Paper string  // the id of its paper, "" for another size
	DPI   int
	Mode  Mode
	Clean bool // take the light and the shadows off the paper
	Edge  bool // make the edge white, where a line of the table can show
}

// Page is a page of a document. It does not change: what is done with a page
// makes another page of the same picture, so nothing gets worse by it, and the
// page that was there is what undo brings back.
type Page struct {
	Look
	src   *Bitmap
	photo bool // of a camera, and not of a scanner

	once sync.Once
	out  *Bitmap
}

// NewScan makes a page of what a scanner gave, all of it.
func NewScan(src *Bitmap, dpi int, mode Mode) *Page {
	p := &Page{src: src, Look: Look{Quad: whole(src), DPI: dpi, Mode: mode}}
	p.W, p.H = float64(src.W)/float64(dpi), float64(src.H)/float64(dpi)
	for _, paper := range Papers {
		w, h := paper.fit(p.W > p.H)
		if math.Abs(w-p.W) < 0.12 && math.Abs(h-p.H) < 0.12 {
			p.Paper = paper.ID
		}
	}
	return p
}

// NewPhoto makes a page of a photo: of the paper in it, or of all of it when
// no paper is found. Paper is the id of its size, or "" to guess that.
func NewPhoto(src *Bitmap, dpi int, mode Mode, paper string) *Page {
	p := &Page{src: src, photo: true, Look: Look{DPI: dpi, Mode: mode}}
	if q, found := Detect(src); found {
		p.Quad, p.Clean, p.Edge = q, true, true
	} else {
		p.Quad = whole(src)
	}
	p.size(paper)
	return p
}

// size gives a page of a photo its size: that of a paper, or a guess.
func (p *Page) size(id string) {
	if paper, ok := PaperOf(id); ok {
		p.Paper = id
		p.W, p.H = paper.fit(p.Quad.aspect(p.src.W, p.src.H) > 1)
		return
	}
	p.Paper, p.W, p.H = guess(p.src, p.Quad)
}

// with makes a page of the same picture with another look.
func (p *Page) with(look Look) *Page {
	return &Page{Look: look, src: p.src, photo: p.photo}
}

// Photo tells whether the page comes from a photo, which has no size and no
// resolution of its own.
func (p *Page) Photo() bool { return p.photo }

// Source is the picture that the page comes from.
func (p *Page) Source() *Bitmap { return p.src }

// Bits returns the page as it is shown and saved. It is made the first time.
func (p *Page) Bits() *Bitmap {
	p.once.Do(func() { p.out = render(p.src, p.Look) })
	return p.out
}

// Turn turns the page a quarter to the right, or to the left.
func (p *Page) Turn(right bool) *Page {
	l := p.Look
	l.W, l.H = l.H, l.W
	if right {
		l.Quad = Quad{l.Quad[3], l.Quad[0], l.Quad[1], l.Quad[2]}
	} else {
		l.Quad = Quad{l.Quad[1], l.Quad[2], l.Quad[3], l.Quad[0]}
	}
	return p.with(l)
}

// Crop keeps a part of the page, in its pixels.
func (p *Page) Crop(r image.Rectangle) *Page {
	b := p.Bits()
	r = r.Intersect(image.Rect(0, 0, b.W, b.H))
	if r.Empty() || r == image.Rect(0, 0, b.W, b.H) {
		return p
	}
	m := p.Quad.homography()
	at := func(x, y int) Point { return m.at(float64(x)/float64(b.W), float64(y)/float64(b.H)) }
	l := p.Look
	l.Quad = Quad{at(r.Min.X, r.Min.Y), at(r.Max.X, r.Min.Y), at(r.Max.X, r.Max.Y), at(r.Min.X, r.Max.Y)}
	l.W, l.H = float64(r.Dx())/float64(l.DPI), float64(r.Dy())/float64(l.DPI)
	l.Paper, l.Edge = "", false
	return p.with(l)
}

// SetMode gives the page other colours.
func (p *Page) SetMode(m Mode) *Page {
	l := p.Look
	l.Mode = m
	return p.with(l)
}

// SetDPI gives a page of a photo another resolution. That of a scan is what it
// was scanned at.
func (p *Page) SetDPI(dpi int) *Page {
	if !p.photo {
		return p
	}
	l := p.Look
	l.DPI = dpi
	return p.with(l)
}

// SetPaper gives a page of a photo another size, or with "" the size that it
// seems to have.
func (p *Page) SetPaper(id string) *Page {
	if !p.photo {
		return p
	}
	n := p.with(p.Look)
	n.size(id)
	return n
}

// SetCorners tells where the paper is on the photo.
func (p *Page) SetCorners(q Quad, paper string) *Page {
	if !q.Valid() {
		return p
	}
	l := p.Look
	l.Quad, l.Clean, l.Edge = q, p.photo, p.photo
	n := p.with(l)
	if p.photo {
		n.size(paper)
	} else { // a scan has a resolution: the size follows from it
		n.W = (q[0].dist(q[1]) + q[3].dist(q[2])) / 2 / float64(l.DPI)
		n.H = (q[0].dist(q[3]) + q[1].dist(q[2])) / 2 / float64(l.DPI)
		n.Paper = ""
	}
	return n
}

// render makes a page of the picture that it comes from.
func render(src *Bitmap, l Look) *Bitmap {
	w := max(int(math.Round(l.W*float64(l.DPI))), 1)
	h := max(int(math.Round(l.H*float64(l.DPI))), 1)
	out := NewBitmap(w, h, src.N)
	m := l.Quad.homography()
	// How many pixels of the picture go in one of the page. When it is more
	// than one, the mean is taken of as many places, or thin lines would be
	// broken.
	dense := max(l.Quad[0].dist(l.Quad[1]), l.Quad[3].dist(l.Quad[2])) / float64(w)
	dense = max(dense, max(l.Quad[0].dist(l.Quad[3]), l.Quad[1].dist(l.Quad[2]))/float64(h))
	n := min(max(int(math.Ceil(dense-0.05)), 1), 8)
	rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			for x := range w {
				var sum [3]float64
				for j := range n {
					for i := range n {
						u := (float64(x) + (float64(i)+0.5)/float64(n)) / float64(w)
						v := (float64(y) + (float64(j)+0.5)/float64(n)) / float64(h)
						src.sample(m.at(u, v), &sum)
					}
				}
				d := out.Pix[(y*w+x)*src.N:]
				for c := range src.N {
					d[c] = uint8(sum[c]/float64(n*n) + 0.5)
				}
			}
		}
	})
	if l.Clean {
		clean(out, l.DPI)
	}
	if l.Edge {
		whiteEdge(out)
	}
	if l.Mode != ModeColor {
		out = out.Gray()
	}
	if l.Mode == ModeBW {
		out = blackWhite(out, l.DPI)
	}
	return out
}

// sample adds the colour at a place on the picture, between the four pixels
// that are nearest to it.
func (b *Bitmap) sample(p Point, sum *[3]float64) {
	x, y := p.X-0.5, p.Y-0.5
	fx, fy := math.Floor(x), math.Floor(y)
	x0, y0 := min(max(int(fx), 0), b.W-1), min(max(int(fy), 0), b.H-1)
	x1, y1 := min(max(int(fx)+1, 0), b.W-1), min(max(int(fy)+1, 0), b.H-1)
	ax, ay := x-fx, y-fy
	p00, p10 := b.Pix[(y0*b.W+x0)*b.N:], b.Pix[(y0*b.W+x1)*b.N:]
	p01, p11 := b.Pix[(y1*b.W+x0)*b.N:], b.Pix[(y1*b.W+x1)*b.N:]
	for c := range b.N {
		top := float64(p00[c])*(1-ax) + float64(p10[c])*ax
		low := float64(p01[c])*(1-ax) + float64(p11[c])*ax
		sum[c] += top*(1-ay) + low*ay
	}
}

// NewPicture makes a page of a picture that a Watcher made, of which it is
// known where the paper is.
func NewPicture(src *Bitmap, q Quad, found bool, dpi int, mode Mode, paper string) *Page {
	if !found {
		return NewPhoto(src, dpi, mode, paper)
	}
	p := &Page{src: src, photo: true, Look: Look{Quad: q, DPI: dpi, Mode: mode, Clean: true, Edge: true}}
	p.size(paper)
	return p
}
