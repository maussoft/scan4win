package scan

import "sort"

// clean makes the paper of a photo white. Light falls on paper unevenly and
// has a colour. How light the paper is, is measured in squares of a quarter of
// an inch, and every pixel is made lighter by as much as the paper around it
// is darker than white.
func clean(b *Bitmap, dpi int) {
	cell := max(dpi/4, 8)
	cw, ch := (b.W+cell-1)/cell, (b.H+cell-1)/cell
	for c := range b.N {
		paper := make([]float64, cw*ch)
		rows(ch, func(from, to int) {
			for cy := from; cy < to; cy++ {
				for cx := range cw {
					var count [256]int
					n := 0
					for y := cy * cell; y < min((cy+1)*cell, b.H); y += 2 {
						for x := cx * cell; x < min((cx+1)*cell, b.W); x += 2 {
							count[b.Pix[(y*b.W+x)*b.N+c]]++
							n++
						}
					}
					// The level that a fifth of the square is above.
					v, above := 255, 0
					for ; v > 0; v-- {
						if above += count[v]; above*5 >= n {
							break
						}
					}
					paper[cy*cw+cx] = float64(v)
				}
			}
		})
		sorted := append([]float64(nil), paper...)
		sort.Float64s(sorted)
		white := sorted[len(sorted)*3/4]
		// A square with a picture or a black bar in it has no paper to
		// measure. It takes the lightest of what is around it, and paper is
		// never taken to be less than half as light as most of it: what is
		// that dark is printed.
		paper = spread(spread(paper, cw, ch, true), cw, ch, false)
		for i := range paper {
			paper[i] = max(paper[i], white*0.5, 24)
		}
		rows(b.H, func(from, to int) {
			for y := from; y < to; y++ {
				fy := max((float64(y)+0.5)/float64(cell)-0.5, 0)
				y0 := min(int(fy), ch-1)
				y1 := min(y0+1, ch-1)
				ay := fy - float64(y0)
				for x := range b.W {
					fx := max((float64(x)+0.5)/float64(cell)-0.5, 0)
					x0 := min(int(fx), cw-1)
					x1 := min(x0+1, cw-1)
					ax := fx - float64(x0)
					level := (paper[y0*cw+x0]*(1-ax)+paper[y0*cw+x1]*ax)*(1-ay) +
						(paper[y1*cw+x0]*(1-ax)+paper[y1*cw+x1]*ax)*ay
					p := &b.Pix[(y*b.W+x)*b.N+c]
					// A little past white, so the grain of the paper goes too.
					*p = uint8(min(float64(*p)*262/level, 255))
				}
			}
		})
	}
}

// spread makes every square the lightest, or the mean, of the nine around it.
func spread(v []float64, w, h int, lightest bool) []float64 {
	out := make([]float64, len(v))
	for y := range h {
		for x := range w {
			most, sum, n := 0.0, 0.0, 0.0
			for sy := max(y-1, 0); sy <= min(y+1, h-1); sy++ {
				for sx := max(x-1, 0); sx <= min(x+1, w-1); sx++ {
					most = max(most, v[sy*w+sx])
					sum, n = sum+v[sy*w+sx], n+1
				}
			}
			if out[y*w+x] = sum / n; lightest {
				out[y*w+x] = most
			}
		}
	}
	return out
}

// blackWhite makes a grey picture black and white. The border between the two
// is between the lightest and the darkest of what is around a pixel, so that
// grey text on a grey background is kept and letters that are not sharp do not
// get fat. Where there is nothing to see, all is what most of it is.
func blackWhite(g *Bitmap, dpi int) *Bitmap {
	r := max(dpi/10, 5)
	low, high := nearby(g, r, false), nearby(g, r, true)
	out := NewBitmap(g.W, g.H, 1)
	for i, v := range g.Pix {
		border := 128
		if l, h := int(low.Pix[i]), int(high.Pix[i]); h-l >= 40 {
			border = l + (h-l)*55/100
		}
		if int(v) >= border {
			out.Pix[i] = 255
		}
	}
	return out
}

// nearby makes every pixel the lightest, or the darkest, of those at most r
// away: along the rows first, and then along the columns.
func nearby(g *Bitmap, r int, lightest bool) *Bitmap {
	across, out := NewBitmap(g.W, g.H, 1), NewBitmap(g.W, g.H, 1)
	most := func(a, b uint8) uint8 {
		if lightest {
			return max(a, b)
		}
		return min(a, b)
	}
	rows(g.H, func(from, to int) {
		for y := from; y < to; y++ {
			line, dst := g.Pix[y*g.W:(y+1)*g.W], across.Pix[y*g.W:(y+1)*g.W]
			for x := range dst {
				v := line[x]
				for _, n := range line[max(x-r, 0):min(x+r+1, g.W)] {
					v = most(v, n)
				}
				dst[x] = v
			}
		}
	})
	rows(g.H, func(from, to int) {
		for y := from; y < to; y++ {
			dst := out.Pix[y*g.W : (y+1)*g.W]
			copy(dst, across.Pix[y*g.W:])
			for sy := max(y-r, 0); sy <= min(y+r, g.H-1); sy++ {
				for x, n := range across.Pix[sy*g.W : (sy+1)*g.W] {
					dst[x] = most(dst[x], n)
				}
			}
		}
	})
	return out
}

// whiteEdge makes a line of about a millimetre along the sides white.
func whiteEdge(b *Bitmap) {
	m := max(b.W, b.H)/250 + 1
	for y := range b.H {
		line := b.Pix[y*b.W*b.N : (y+1)*b.W*b.N]
		if y >= m && y < b.H-m {
			side := min(m, b.W) * b.N
			for i := range side {
				line[i], line[len(line)-1-i] = 255, 255
			}
			continue
		}
		for i := range line {
			line[i] = 255
		}
	}
}
