package scan

import (
	"math"
	"sort"
)

// Paper is a size of paper, upright and in inches.
type Paper struct {
	ID, Name string
	W, H     float64
}

// Papers lists the sizes of paper that are known, in the order of the menu.
var Papers = []Paper{
	{"a3", "A3", 297 / 25.4, 420 / 25.4},
	{"a4", "A4", 210 / 25.4, 297 / 25.4},
	{"a5", "A5", 148 / 25.4, 210 / 25.4},
	{"a6", "A6", 105 / 25.4, 148 / 25.4},
	{"letter", "Letter", 8.5, 11},
	{"legal", "Legal", 8.5, 14},
}

// PaperOf returns the paper with an id, and false for an id that has none.
func PaperOf(id string) (Paper, bool) {
	for _, p := range Papers {
		if p.ID == id {
			return p, true
		}
	}
	return Paper{}, false
}

// fit returns the size of the paper for a page, on its side for one that is
// wider than high.
func (p Paper) fit(wide bool) (w, h float64) {
	if wide {
		return p.H, p.W
	}
	return p.W, p.H
}

const (
	// ratioSlack is how far the shape of a sheet can be from that of a size
	// of paper, as a logarithm: 7 percent.
	ratioSlack = 0.07

	// The height of the letters of usual text in millimetres, and where it
	// is too high or too low for the size of paper: the sizes A3 to A6 have
	// the same shape, and only what is on them tells them apart.
	textHeight = 2.0
	textSmall  = 1.45 // on A4: it is A3
	textLarge  = 2.6  // on A4: it is A5
	textHuge   = 3.5  // on A4: it is A6
)

// guess tells the size of a sheet on a picture: the id of its paper, or "" for
// none that is known, and its width and height in inches.
func guess(src *Bitmap, q Quad) (id string, w, h float64) {
	r := q.aspect(src.W, src.H)
	wide := r > 1
	shape := max(r, 1/r)
	nearest, off := "", ratioSlack
	for _, p := range Papers {
		// A4 stands for all that have its shape.
		if p.ID == "a3" || p.ID == "a5" || p.ID == "a6" {
			continue
		}
		if d := math.Abs(math.Log(shape / (p.H / p.W))); d < off {
			nearest, off = p.ID, d
		}
	}
	if nearest != "" && nearest != "a4" {
		p, _ := PaperOf(nearest)
		w, h = p.fit(wide)
		return p.ID, w, h
	}

	// As large as it can be on A4, to measure the letters.
	a4, _ := PaperOf("a4")
	long := min(a4.H, a4.W*shape)
	size := func(long float64) (float64, float64) {
		if wide {
			return long, long / shape
		}
		return long / shape, long
	}
	w, h = size(long)
	letters := letterHeight(src, q, w, h)
	if nearest == "" { // a receipt, a card, a cut sheet
		if letters > 0 {
			w, h = size(min(max(long*textHeight/letters, 2), 17))
		}
		return "", w, h
	}
	id = "a4"
	switch {
	case letters == 0:
	case letters < textSmall:
		id = "a3"
	case letters > textHuge:
		id = "a6"
	case letters > textLarge:
		id = "a5"
	}
	p, _ := PaperOf(id)
	w, h = p.fit(wide)
	return id, w, h
}

// letterHeight is how high most letters on a sheet are, in millimetres, if the
// sheet is of a size in inches. It is 0 when there is too little text to tell.
func letterHeight(src *Bitmap, q Quad, w, h float64) float64 {
	const dpi = 200
	b := render(src, Look{Quad: q, W: w, H: h, DPI: dpi, Mode: ModeBW, Clean: true})
	var heights []int
	var stack []int
	for i, v := range b.Pix {
		if v != 0 {
			continue
		}
		// What is black here and hangs together: a letter, if it has the
		// size and the shape of one.
		x0, y0, x1, y1, n := b.W, b.H, 0, 0, 0
		b.Pix[i] = 255
		stack = append(stack[:0], i)
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			x, y := p%b.W, p/b.W
			x0, y0, x1, y1, n = min(x0, x), min(y0, y), max(x1, x), max(y1, y), n+1
			for sy := max(y-1, 0); sy <= min(y+1, b.H-1); sy++ {
				for sx := max(x-1, 0); sx <= min(x+1, b.W-1); sx++ {
					if s := sy*b.W + sx; b.Pix[s] == 0 {
						b.Pix[s] = 255
						stack = append(stack, s)
					}
				}
			}
		}
		cw, ch := x1-x0+1, y1-y0+1
		if ch >= 6 && ch <= 60 && cw*5 >= ch && cw <= 2*ch && n*6 >= cw*ch {
			heights = append(heights, ch)
		}
	}
	if len(heights) < 60 {
		return 0
	}
	sort.Ints(heights)
	return float64(heights[len(heights)/2]) * 25.4 / dpi
}
