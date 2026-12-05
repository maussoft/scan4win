package scan

import (
	"math"
	"math/rand/v2"
	"testing"
)

// TestAlign moves a picture a known part of a pixel, and turns and stretches it
// a little.
func TestAlign(t *testing.T) {
	const w, h = 640, 480
	r := rand.New(rand.NewPCG(1, 2))
	// Soft spots all over.
	type spot struct{ x, y, s, v float64 }
	spots := make([]spot, 900)
	for i := range spots {
		spots[i] = spot{r.Float64() * w, r.Float64() * h, 1.5 + 2*r.Float64(), 150 * r.Float64()}
	}
	base := Quad{{60, 40}, {580, 50}, {590, 430}, {50, 440}}
	draw := func(q Quad) *Bitmap {
		b := NewBitmap(w, h, 1)
		back, on := q.Unmap(), base.Map()
		for y := range h {
			for x := range w {
				p := on(back(Point{float64(x) + 0.5, float64(y) + 0.5}))
				v := 220.0
				for _, s := range spots {
					if d := (p.X-s.x)*(p.X-s.x) + (p.Y-s.y)*(p.Y-s.y); d < 9*s.s*s.s {
						v -= s.v * math.Exp(-d/(2*s.s*s.s))
					}
				}
				b.Pix[y*w+x] = uint8(min(max(v+3*r.NormFloat64(), 0), 255))
			}
		}
		return b
	}
	want := base
	for i, d := range []Point{{2.3, -1.6}, {2.9, -1.1}, {3.4, -0.4}, {2.2, -0.9}} {
		want[i].X += d.X
		want[i].Y += d.Y
	}
	// What the search for the paper gives is a pixel or so off.
	start := want
	for i, d := range []Point{{1.2, 0.8}, {-0.9, 1.1}, {0.7, -1.3}, {-1.1, -0.6}} {
		start[i].X += d.X
		start[i].Y += d.Y
	}
	got, ok := align(pyramid(draw(base)), pyramid(draw(want)), base, start)
	if !ok {
		t.Fatal("not aligned")
	}
	for i := range got {
		if d := got[i].dist(want[i]); d > 0.25 {
			t.Errorf("corner %d is %.2f pixels off", i, d)
		}
	}
	if _, ok := align(pyramid(NewBitmap(w, h, 1)), pyramid(draw(want)), base, start); ok {
		t.Error("aligned to nothing")
	}
}
