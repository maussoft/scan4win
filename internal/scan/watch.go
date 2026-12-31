package scan

import (
	"math"
	"sort"
	"time"
)

// Watcher looks at the pictures of a webcam as the scanner of a phone does. It
// follows the paper, and once that is held still it collects pictures, of
// which Merge makes one that is sharper than each of them.
type Watcher struct {
	Auto bool // take a picture when the paper is held still

	still   Quad      // where the paper was when it came to rest
	since   time.Time // and when that was, zero when it moves
	lost    time.Time // since when it moves or is gone
	done    bool      // this sheet was taken: wait for it to go
	forced  time.Time // when the user asked for a picture
	frames  []*frame
	started time.Time // of the collecting
}

// frame is a picture that was collected.
type frame struct {
	bits  *Bitmap
	quad  Quad
	sharp float64
}

const (
	settleTime  = 500 * time.Millisecond  // still for so long: start to collect
	collectTime = 1300 * time.Millisecond // collect for so long
	lostTime    = 400 * time.Millisecond  // gone for so long: the next sheet
	stillMoves  = 0.012                   // of the longest side of the picture
	maxFrames   = 12
	maxMemory   = 256 << 20
)

// Sight is what a Watcher sees.
type Sight struct {
	Quad     Quad
	Found    bool                         // there is paper, at Quad
	Progress float64                      // how much of the picture is taken, 0 to 1
	Taken    bool                         // this sheet was taken already
	Picture  func() (*Bitmap, Quad, bool) // set once there is a picture: it is made when this is called
}

// Force takes a picture now, with or without paper in it.
func (w *Watcher) Force(now time.Time) { w.forced, w.frames = now, nil }

// Look looks at the next picture of the webcam. The picture is kept, and must
// not be changed after it.
func (w *Watcher) Look(b *Bitmap, now time.Time) Sight {
	q, value := find(b)
	found := value > enough
	s := Sight{Quad: q, Found: found}
	if !w.forced.IsZero() {
		if len(w.frames) == 0 {
			w.started = now
		}
		w.collect(b, q, found)
		return w.finish(s, now)
	}
	// A webcam sees a room, with windows, doors and screens in it. Only what
	// is paper for sure is followed, and once it is, for as long as it may
	// be paper.
	if found && value <= sure && w.since.IsZero() {
		found, s.Found = false, false
	}

	moves := !found || w.since.IsZero()
	if !moves {
		for i := range q {
			moves = moves || q[i].dist(w.still[i]) > stillMoves*float64(max(b.W, b.H))
		}
	}
	if moves {
		if w.lost.IsZero() {
			w.lost = now
		}
		// A single picture in which the paper is not found, or not well, is
		// not a movement.
		if now.Sub(w.lost) < lostTime && !w.since.IsZero() {
			s.Taken = w.done
			return s
		}
		if now.Sub(w.lost) >= lostTime {
			w.done = false
		}
		w.frames, w.since = nil, time.Time{}
		if found {
			w.still, w.since = q, now
		}
		s.Taken = w.done
		return s
	}
	w.lost = time.Time{}
	s.Taken = w.done
	if w.done || !w.Auto || now.Sub(w.since) < settleTime {
		return s
	}
	if len(w.frames) == 0 {
		w.started = now
	}
	w.collect(b, q, true)
	return w.finish(s, now)
}

// finish tells how far the collecting is, and ends it when there is enough.
func (w *Watcher) finish(s Sight, now time.Time) Sight {
	s.Progress = min(float64(now.Sub(w.started))/float64(collectTime), 1)
	if s.Progress < 1 || len(w.frames) < 3 && now.Sub(w.started) < 3*collectTime {
		return s
	}
	frames := w.frames
	w.frames, w.forced, w.done = nil, time.Time{}, true
	w.lost = time.Time{}
	if s.Found {
		w.still, w.since = s.Quad, now
	}
	s.Taken = true
	s.Picture = func() (*Bitmap, Quad, bool) { return merge(frames) }
	return s
}

// collect keeps a picture when it is one of the sharpest.
func (w *Watcher) collect(b *Bitmap, q Quad, found bool) {
	f := &frame{bits: b}
	if found {
		f.quad = q
	}
	f.sharp = sharpness(b, q, found)
	w.frames = append(w.frames, f)
	if limit := min(maxFrames, max(maxMemory/max(len(b.Pix), 1), 3)); len(w.frames) > limit {
		sort.Slice(w.frames, func(i, j int) bool { return w.frames[i].sharp > w.frames[j].sharp })
		w.frames = w.frames[:limit]
	}
}

// sharpness is how much a picture changes from pixel to pixel, where the paper
// is. Of pictures of the same thing the sharpest has the most of it.
func sharpness(b *Bitmap, q Quad, found bool) float64 {
	x0, y0, x1, y1 := 1.0, 1.0, float64(b.W-1), float64(b.H-1)
	if found {
		x0, x1 = max(x0, min(q[0].X, q[3].X)), min(x1, max(q[1].X, q[2].X))
		y0, y1 = max(y0, min(q[0].Y, q[1].Y)), min(y1, max(q[2].Y, q[3].Y))
	}
	sum, n := 0.0, 0
	c := b.N / 2 // green has the most of the light
	at := func(x, y int) int { return int(b.Pix[(y*b.W+x)*b.N+c]) }
	for y := int(y0); y < int(y1); y += 2 {
		for x := int(x0); x < int(x1); x += 2 {
			d := 4*at(x, y) - at(x-1, y) - at(x+1, y) - at(x, y-1) - at(x, y+1)
			sum, n = sum+float64(d*d), n+1
		}
	}
	return sum / float64(max(n, 1))
}

// merge makes one picture of pictures of the same thing, larger when there are
// enough of them. A hand is never quite still, so every picture has the paper
// at a slightly other place on the pixels of the webcam. Put back on top of
// each other they show more than one of them does, and the noise goes away.
// It returns the picture and where the paper is on it.
func merge(frames []*frame) (*Bitmap, Quad, bool) {
	sort.Slice(frames, func(i, j int) bool { return frames[i].sharp > frames[j].sharp })
	// The sharpest one that has paper is what the others are put on.
	ref, found := frames[0], false
	for _, f := range frames {
		if f.quad != (Quad{}) {
			ref, found = f, true
			break
		}
	}
	base := ref.quad
	if !found {
		base = whole(ref.bits)
	}
	type layer struct {
		bits   *Bitmap
		quad   Quad
		weight float64
	}
	layers := []layer{{ref.bits, base, 1}}
	to := pyramid(ref.bits)
	for _, f := range frames {
		if f == ref || f.sharp < 0.55*ref.sharp || f.bits.W != ref.bits.W || f.bits.H != ref.bits.H || f.bits.N != ref.bits.N {
			continue
		}
		start := base
		if found && f.quad != (Quad{}) {
			start = f.quad
		}
		if q, ok := align(to, pyramid(f.bits), base, start); ok {
			layers = append(layers, layer{f.bits, q, min(f.sharp/ref.sharp, 1)})
		}
	}
	src := ref.bits
	scale := 1
	if len(layers) >= 5 && max(src.W, src.H) <= 2200 {
		scale = 2
	}
	out := NewBitmap(src.W*scale, src.H*scale, src.N)
	back := base.Unmap()
	maps := make([]homography, len(layers))
	for i := range layers {
		maps[i] = layers[i].quad.homography()
	}
	rows(out.H, func(from, to int) {
		for y := from; y < to; y++ {
			for x := range out.W {
				p := Point{(float64(x) + 0.5) / float64(scale), (float64(y) + 0.5) / float64(scale)}
				d := out.Pix[(y*out.W+x)*out.N:]
				var sum [3]float64
				total := 1.0
				if u, v := back(p); u < -0.02 || v < -0.02 || u > 1.02 || v > 1.02 {
					src.sample(p, &sum) // not on the paper: it is cut off later
				} else {
					total = 0
					for i := range layers {
						// What a picture has at a pixel counts for more
						// than what it has between its pixels, which is
						// only a mean of them.
						at := maps[i].at(u, v)
						dx, dy := math.Abs(at.X-math.Floor(at.X)-0.5), math.Abs(at.Y-math.Floor(at.Y)-0.5)
						near := (1 - 2*dx) * (1 - 2*dy)
						weight := layers[i].weight * (0.05 + near*near)
						var one [3]float64
						layers[i].bits.sample(at, &one)
						for c := range sum {
							sum[c] += one[c] * weight
						}
						total += weight
					}
				}
				for c := range out.N {
					d[c] = uint8(sum[c]/total + 0.5)
				}
			}
		}
	})
	if len(layers) >= 3 {
		out = sharpen(out, scale)
	}
	for i := range base {
		base[i].X *= float64(scale)
		base[i].Y *= float64(scale)
	}
	return out, base, found
}

// sharpen makes the steps in a picture steeper. The mean of many pictures has
// little noise, so there is little of that to make worse.
func sharpen(b *Bitmap, r int) *Bitmap {
	out := NewBitmap(b.W, b.H, b.N)
	rows(b.H, func(from, to int) {
		for y := from; y < to; y++ {
			for x := range b.W {
				for c := range b.N {
					sum, n := 0, 0
					for sy := max(y-r, 0); sy <= min(y+r, b.H-1); sy++ {
						line := b.Pix[sy*b.W*b.N:]
						for sx := max(x-r, 0); sx <= min(x+r, b.W-1); sx++ {
							sum += int(line[sx*b.N+c])
							n++
						}
					}
					i := (y*b.W+x)*b.N + c
					v := float64(b.Pix[i])
					out.Pix[i] = uint8(min(max(v+(v-float64(sum)/float64(n))*2, 0), 255))
				}
			}
		}
	})
	return out
}

// pyramid is a picture in grey, and at a half and a quarter of its size.
func pyramid(b *Bitmap) [3]*Bitmap {
	var p [3]*Bitmap
	p[0] = b.Gray()
	for i := 1; i < len(p); i++ {
		a := p[i-1]
		s := NewBitmap(max(a.W/2, 1), max(a.H/2, 1), 1)
		for y := range s.H {
			for x := range s.W {
				x1, y1 := min(x*2+1, a.W-1), min(y*2+1, a.H-1)
				s.Pix[y*s.W+x] = uint8((int(a.Pix[y*2*a.W+x*2]) + int(a.Pix[y*2*a.W+x1]) +
					int(a.Pix[y1*a.W+x*2]) + int(a.Pix[y1*a.W+x1]) + 2) / 4)
			}
		}
		p[i] = s
	}
	return p
}

// align finds where the sheet that is at base on one picture is on another, to
// a fraction of a pixel, from about where it is. At places all over the sheet
// the two are compared, and moved until they are the same (the method of Lucas
// and Kanade), on the small pictures first.
func align(to, from [3]*Bitmap, base, start Quad) (Quad, bool) {
	const grid, half = 7, 9
	toMap := base.homography()
	q := start
	for level := len(to) - 1; level >= 0; level-- {
		a, b := to[level], from[level]
		s := 1 / float64(int(1)<<level)
		for range 2 {
			fromMap := q.homography()
			type move struct{ u, v, dx, dy float64 }
			var moves []move
			for gy := range grid {
				for gx := range grid {
					u, v := (float64(gx)+0.5)/grid, (float64(gy)+0.5)/grid
					c, o := toMap.at(u, v), fromMap.at(u, v)
					if dx, dy, ok := slide(a, b, Point{c.X * s, c.Y * s}, Point{o.X * s, o.Y * s}, half); ok {
						moves = append(moves, move{u, v, dx / s, dy / s})
					}
				}
			}
			if len(moves) < 6 {
				if level > 0 {
					break // nothing to see when it is this small
				}
				return q, false
			}
			// The middle of all moves first; what is far from it is wrong.
			xs, ys := make([]float64, len(moves)), make([]float64, len(moves))
			for i, m := range moves {
				xs[i], ys[i] = m.dx, m.dy
			}
			sort.Float64s(xs)
			sort.Float64s(ys)
			mx, my := xs[len(xs)/2], ys[len(ys)/2]
			// Then the moves of the four corners that fit them best: least
			// squares of a + b*u + c*v + d*u*v.
			var m [4][6]float64
			n := 0
			for _, w := range moves {
				if math.Hypot(w.dx-mx, w.dy-my) > 3/s {
					continue
				}
				n++
				u, v := w.u-0.5, w.v-0.5
				row := [6]float64{1, u, v, u * v, w.dx, w.dy}
				for i := range 4 {
					for j := range row {
						m[i][j] += row[i] * row[j]
					}
				}
			}
			if n < 6 {
				return q, false
			}
			for i := 1; i < 4; i++ {
				m[i][i] += 0.02 // a few places in a row do not tell all of it
			}
			for i := range 4 {
				for r := range 4 {
					if r != i {
						k := m[r][i] / m[i][i]
						for j := range 6 {
							m[r][j] -= k * m[i][j]
						}
					}
				}
			}
			corners := [4][4]float64{{1, -0.5, -0.5, 0.25}, {1, 0.5, -0.5, -0.25}, {1, 0.5, 0.5, 0.25}, {1, -0.5, 0.5, -0.25}}
			for i, c := range corners {
				for j := range c {
					q[i].X += m[j][4] / m[j][j] * c[j]
					q[i].Y += m[j][5] / m[j][j] * c[j]
				}
			}
		}
	}
	return q, q.Valid()
}

// slide finds how far what is around c on a is from o on b.
func slide(a, b *Bitmap, c, o Point, half int) (dx, dy float64, ok bool) {
	edge := float64(half + 2)
	inside := func(m *Bitmap, p Point) bool {
		return p.X >= edge && p.Y >= edge && p.X < float64(m.W)-edge && p.Y < float64(m.H)-edge
	}
	if !inside(a, c) || !inside(b, o) {
		return 0, 0, false
	}
	at := func(m *Bitmap, x, y float64) float64 {
		var v [3]float64
		m.sample(Point{x, y}, &v)
		return v[0]
	}
	n := 2*half + 1
	val, gx, gy := make([]float64, n*n), make([]float64, n*n), make([]float64, n*n)
	var xx, xy, yy float64
	for i := range val {
		x, y := c.X+float64(i%n-half), c.Y+float64(i/n-half)
		val[i] = at(a, x, y)
		gx[i] = (at(a, x+1, y) - at(a, x-1, y)) / 2
		gy[i] = (at(a, x, y+1) - at(a, x, y-1)) / 2
		xx, xy, yy = xx+gx[i]*gx[i], xy+gx[i]*gy[i], yy+gy[i]*gy[i]
	}
	// Only where there is something to see in both directions.
	if least := (xx + yy - math.Sqrt((xx-yy)*(xx-yy)+4*xy*xy)) / 2; least < 20*float64(n*n) {
		return 0, 0, false
	}
	det := xx*yy - xy*xy
	for range 12 {
		if !inside(b, Point{o.X + dx, o.Y + dy}) || math.Hypot(dx, dy) > float64(half) {
			return 0, 0, false
		}
		var ex, ey, mean float64
		diff := make([]float64, n*n)
		for i := range val {
			diff[i] = val[i] - at(b, o.X+dx+float64(i%n-half), o.Y+dy+float64(i/n-half))
			mean += diff[i] / float64(n*n) // the light changes a little
		}
		for i := range diff {
			ex, ey = ex+(diff[i]-mean)*gx[i], ey+(diff[i]-mean)*gy[i]
		}
		sx, sy := (yy*ex-xy*ey)/det, (xx*ey-xy*ex)/det
		dx, dy = dx+sx, dy+sy
		if math.Hypot(sx, sy) < 0.01 {
			return dx, dy, true
		}
	}
	return dx, dy, false
}
