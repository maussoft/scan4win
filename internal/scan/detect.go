package scan

import (
	"math"
	"sort"
)

// The search for a sheet of paper in a photo. Paper is light and has little
// colour, so the least of red, green and blue is high on it and low on most
// of what it lies on. At a number of levels the picture is cut in light and
// dark, and every large light part is tried: its outline is brought back to
// four corners, the sides are moved to where the picture changes most, and
// the sheet with the clearest sides wins.

const (
	detectSize = 512  // the longest side of the picture that is searched
	minSheet   = 0.12 // the least part of the picture that a sheet takes
	minStep    = 7    // how much lighter than its surroundings paper is
)

// Detect finds the sheet of paper in a photo. It reports false when there is
// none, or when the paper is larger than the photo.
func Detect(src *Bitmap) (Quad, bool) {
	if src.W < 64 || src.H < 64 {
		return Quad{}, false
	}
	long := max(src.W, src.H)
	w, h := src.W, src.H
	if long > detectSize {
		w, h = max(src.W*detectSize/long, 1), max(src.H*detectSize/long, 1)
	}
	small := src.RGBA(w, h)
	g := make([]uint8, w*h)
	for i := range g {
		g[i] = min(small.Pix[i*4], small.Pix[i*4+1], small.Pix[i*4+2])
	}
	g = blur(blur(g, w, h), w, h)

	var best Quad
	bestScore := 0.0
	seen := make([]bool, w*h)
	var stack []int32
	for level := 56; level <= 244; level += 8 {
		clear(seen)
		for i := range g {
			if seen[i] || int(g[i]) < level {
				continue
			}
			// The light part that this pixel is in, and where it begins and
			// ends on every row.
			lo, hi := make([]int32, h), make([]int32, h)
			for y := range lo {
				lo[y], hi[y] = int32(w), -1
			}
			seen[i] = true
			stack = append(stack[:0], int32(i))
			for len(stack) > 0 {
				p := int(stack[len(stack)-1])
				stack = stack[:len(stack)-1]
				x, y := p%w, p/w
				lo[y], hi[y] = min(lo[y], int32(x)), max(hi[y], int32(x))
				try := func(q int, ok bool) {
					if ok && !seen[q] && int(g[q]) >= level {
						seen[q] = true
						stack = append(stack, int32(q))
					}
				}
				try(p-1, x > 0)
				try(p+1, x < w-1)
				try(p-w, y > 0)
				try(p+w, y < h-1)
			}
			hull := hullOf(lo, hi)
			if polygonArea(hull) < minSheet*float64(w*h) {
				continue
			}
			q, ok := fourCorners(hull)
			if !ok || polygonArea(hull) < 0.88*q.area() {
				continue
			}
			q, support, ok := settle(g, w, h, q)
			if !ok {
				continue
			}
			if score := support * (0.6 + 0.4*q.area()/float64(w*h)); score > bestScore {
				best, bestScore = q, score
			}
		}
	}
	if bestScore == 0 {
		return Quad{}, false
	}
	for i := range best {
		best[i].X *= float64(src.W) / float64(w)
		best[i].Y *= float64(src.H) / float64(h)
	}
	return best, true
}

// blur makes every pixel the mean of the nine around it.
func blur(g []uint8, w, h int) []uint8 {
	out := make([]uint8, len(g))
	for y := range h {
		for x := range w {
			sum, n := 0, 0
			for sy := max(y-1, 0); sy <= min(y+1, h-1); sy++ {
				for sx := max(x-1, 0); sx <= min(x+1, w-1); sx++ {
					sum += int(g[sy*w+sx])
					n++
				}
			}
			out[y*w+x] = uint8(sum / n)
		}
	}
	return out
}

// hullOf puts a line around a part that is known by where it begins and ends
// on every row, without dents and clockwise.
func hullOf(lo, hi []int32) []Point {
	var pts []Point
	for y := range lo {
		if hi[y] < 0 {
			continue
		}
		for _, p := range [2]float64{float64(lo[y]), float64(hi[y] + 1)} {
			pts = append(pts, Point{p, float64(y)}, Point{p, float64(y + 1)})
		}
	}
	sort.Slice(pts, func(i, j int) bool {
		return pts[i].X < pts[j].X || pts[i].X == pts[j].X && pts[i].Y < pts[j].Y
	})
	half := func(next func(int) Point) []Point {
		var line []Point
		for i := range pts {
			p := next(i)
			for len(line) >= 2 && line[len(line)-1].sub(line[len(line)-2]).cross(p.sub(line[len(line)-2])) <= 0 {
				line = line[:len(line)-1]
			}
			line = append(line, p)
		}
		return line[:len(line)-1]
	}
	if len(pts) < 3 {
		return nil
	}
	return append(half(func(i int) Point { return pts[i] }), half(func(i int) Point { return pts[len(pts)-1-i] })...)
}

func polygonArea(p []Point) float64 {
	var sum float64
	for i := range p {
		sum += p[i].cross(p[(i+1)%len(p)])
	}
	return sum / 2
}

// meet is where the line through a and b meets the line through c and d.
func meet(a, b, c, d Point) (Point, bool) {
	u, v := b.sub(a), d.sub(c)
	den := u.cross(v)
	if math.Abs(den) < 1e-6*math.Hypot(u.X, u.Y)*math.Hypot(v.X, v.Y) {
		return Point{}, false
	}
	t := c.sub(a).cross(v) / den
	return Point{a.X + t*u.X, a.Y + t*u.Y}, true
}

// fourCorners takes sides off an outline until four are left. The sides next
// to the one that goes are made longer until they meet, and the side goes of
// which that adds the least.
func fourCorners(hull []Point) (Quad, bool) {
	p := append([]Point(nil), hull...)
	for len(p) > 4 {
		n := len(p)
		least, at, corner := math.Inf(1), -1, Point{}
		for i := range p {
			a, b, c, d := p[(i+n-1)%n], p[i], p[(i+1)%n], p[(i+2)%n]
			m, ok := meet(a, b, c, d)
			if !ok || b.sub(a).cross(c.sub(b)) <= 0 {
				continue
			}
			add := c.sub(b).cross(m.sub(b)) / -2
			if add >= 0 && add < least && m.sub(b).X*b.sub(a).X+m.sub(b).Y*b.sub(a).Y >= 0 {
				least, at, corner = add, i, m
			}
		}
		if at < 0 {
			return Quad{}, false
		}
		p[at] = corner
		next := (at + 1) % n
		p = append(p[:next], p[next+1:]...)
	}
	if len(p) != 4 {
		return Quad{}, false
	}
	q := inOrder(Quad(p))
	return q, q.Valid()
}

// inOrder starts the corners, which are clockwise, with the top left one.
func inOrder(q Quad) Quad {
	first := 0
	for i := range q {
		if q[i].X+q[i].Y < q[first].X+q[first].Y {
			first = i
		}
	}
	return Quad{q[first], q[(first+1)%4], q[(first+2)%4], q[(first+3)%4]}
}

// settle moves the sides of a sheet to where the picture goes from dark to
// light, and returns how much of the sides is clear, from 0 to 1.
func settle(g []uint8, w, h int, q Quad) (Quad, float64, bool) {
	const steps, reach = 48, 6
	level := func(x, y float64) (float64, bool) {
		if x < 0 || y < 0 || x >= float64(w) || y >= float64(h) {
			return 0, false
		}
		return float64(g[int(y)*w+int(x)]), true
	}
	total, least := 0.0, 1.0
	var sides [4][2]Point
	for i := range q {
		a, b := q[i], q[(i+1)%4]
		l := a.dist(b)
		out := Point{(b.Y - a.Y) / l, (a.X - b.X) / l} // away from the sheet
		var found []Point
		for s := range steps {
			t := 0.05 + 0.9*float64(s)/(steps-1)
			at := Point{a.X + t*(b.X-a.X), a.Y + t*(b.Y-a.Y)}
			most, where := 0.0, 0.0
			for d := -float64(reach); d <= reach; d += 0.5 {
				in, ok1 := level(at.X+(d-2)*out.X, at.Y+(d-2)*out.Y)
				off, ok2 := level(at.X+(d+2)*out.X, at.Y+(d+2)*out.Y)
				if ok1 && ok2 && in-off > most {
					most, where = in-off, d
				}
			}
			if most >= minStep {
				found = append(found, Point{at.X + where*out.X, at.Y + where*out.Y})
			}
		}
		// A line through what was found, and once more without what is far
		// from it: a finger, a shadow, a pen at the side of the paper.
		var from, dir Point
		keep := found
		for _, limit := range []float64{3, 1.5, 1.5} {
			if len(keep) < steps/3 {
				return q, 0, false
			}
			from, dir = fitLine(keep)
			keep = nil
			for _, p := range found {
				if math.Abs(dir.cross(p.sub(from))) <= limit {
					keep = append(keep, p)
				}
			}
		}
		support := float64(len(keep)) / steps
		total += support / 4
		least = min(least, support)
		sides[i] = [2]Point{from, {from.X + dir.X, from.Y + dir.Y}}
	}
	if least < 0.45 || total < 0.65 {
		return q, 0, false
	}
	var r Quad
	for i := range r {
		p, ok := meet(sides[(i+3)%4][0], sides[(i+3)%4][1], sides[i][0], sides[i][1])
		mx, my := 0.04*float64(w), 0.04*float64(h)
		if !ok || p.X < -mx || p.Y < -my || p.X > float64(w)+mx || p.Y > float64(h)+my {
			return q, 0, false
		}
		r[i] = p
	}
	return r, total, r.Valid() && r.area() >= minSheet*float64(w*h)
}

// fitLine is the line with the least squared distance to points: a point of it
// and its direction.
func fitLine(pts []Point) (Point, Point) {
	var c Point
	for _, p := range pts {
		c.X += p.X / float64(len(pts))
		c.Y += p.Y / float64(len(pts))
	}
	var xx, xy, yy float64
	for _, p := range pts {
		d := p.sub(c)
		xx, xy, yy = xx+d.X*d.X, xy+d.X*d.Y, yy+d.Y*d.Y
	}
	angle := math.Atan2(2*xy, xx-yy) / 2
	return c, Point{math.Cos(angle), math.Sin(angle)}
}
