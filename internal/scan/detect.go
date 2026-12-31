package scan

import (
	"math"
	"slices"
	"sort"
)

// The search for a sheet of paper in a photo. It is done in a small and soft
// copy of the picture, in two ways. The sides of a sheet are straight, and
// across each of them the picture goes from one colour to another: so the
// straight lines are found, and every four of them that can be the sides of a
// sheet are tried. And paper is lighter than most of what it lies on: so the
// light parts are found too, which gives a sheet that is folded or curls, of
// which the sides are not straight. What both ways give is moved to where the
// sides are on the picture at its full size, and the best of all wins, if it
// is good enough.
//
// How good is measured with tools/testset, on photos of which it is known
// where the paper is.

const (
	detectSize = 512  // the longest side of the picture that is searched
	minSheet   = 0.04 // the least part of the picture that a sheet takes
	minStep    = 4    // how much the paper differs from what it lies on
	maxLines   = 60   // the lines that are tried as a side
	maxSheets  = 10   // the sheets of lines that are looked at closer
	across     = 3    // how far from a side the colours are compared
	enough     = -3   // the least value of what is taken for a sheet
	sure       = -1.5 // and of what is a sheet for sure
)

// Detect finds the sheet of paper in a photo. It reports false when there is
// none, or when the paper is larger than the photo.
func Detect(src *Bitmap) (Quad, bool) {
	q, value := find(src)
	return q, value > enough
}

// find finds what looks most like a sheet of paper in a photo, and tells how
// much it does: see value. Without anything the value is very low.
func find(src *Bitmap) (Quad, float64) {
	if src.W < 64 || src.H < 64 {
		return Quad{}, math.Inf(-1)
	}
	long := max(src.W, src.H)
	w, h := src.W, src.H
	if long > detectSize {
		w, h = max(src.W*detectSize/long, 1), max(src.H*detectSize/long, 1)
	}
	v := newView(src, w, h)
	found := append(v.sheets(v.lines()), v.regions()...)
	sx, sy := float64(src.W)/float64(w), float64(src.H)/float64(h)
	var all []sheet
next:
	for i := range found {
		c := found[i]
		for _, t := range found[:i] {
			same := true
			for k := range t.quad {
				same = same && t.quad[k].dist(c.quad[k]) < 3
			}
			if same {
				continue next
			}
		}
		for k := range c.quad {
			c.quad[k].X *= sx
			c.quad[k].Y *= sy
		}
		for range 2 { // twice: a side can be further off than is looked
			var ok bool
			if c.quad, c.straight, ok = settle(src, c.quad, (sx+sy)/2, c.tone); !ok {
				continue next
			}
		}
		c.part = c.quad.area() / float64(src.W*src.H)
		var mx, my float64
		for _, p := range c.quad {
			mx, my = mx+p.X/4, my+p.Y/4
		}
		c.aside = math.Hypot(mx-float64(src.W)/2, my-float64(src.H)/2) / math.Hypot(float64(src.W)/2, float64(src.H)/2)
		all = append(all, c)
	}
	// A sheet that lies within another that is as light is a part of it: a
	// column of text, a picture, half of a folded sheet.
	best := -1
	for i := range all {
		a := &all[i]
		for j := range all {
			b := &all[j]
			if i != j && a.part <= 0.9*b.part && b.light >= a.light-0.08 && b.quad.holds(a.quad) {
				a.held = true
			}
		}
		if best < 0 || a.value() > all[best].value() {
			best = i
		}
	}
	if best < 0 {
		return Quad{}, math.Inf(-1)
	}
	return all[best].quad, all[best].value()
}

// sheet is four corners that can be those of a sheet of paper, and what was
// measured at its sides.
type sheet struct {
	quad     Quad
	tone     [4][3]float64 // how the paper differs from what is around it, at every side
	clear    float64       // how much of the sides has that difference, from 0 to 1
	light    float64       // how light the paper is and how little colour it has, from 0 to 1
	past     int           // how many ends of the sides go on past the corners
	straight float64       // how much of the sides is on a straight line, at full size
	part     float64       // the part of the picture that it takes
	aside    float64       // how far it is from the middle of the picture, from 0 to 1
	held     bool          // it lies within another sheet
}

// value is how much four corners look like a sheet of paper. A sheet has
// clear and straight sides that end at its corners, it is light, it is not
// small, and it is where the camera looks: in the middle. How much each of
// these counts is fitted to the pictures of the test set, so that the sheet
// with the highest value is most often the right one.
func (s *sheet) value() float64 {
	v := -17.12 + 8.48*s.clear + 8.20*s.straight + 4.60*s.light - 1.16*float64(s.past) + 2.88*s.part - 3*s.aside
	if s.held {
		v -= 1.34
	}
	return v
}

// first is a guess of the value, before the sides are moved to their place:
// it chooses the sheets of lines that are looked at closer.
func (s *sheet) first() float64 {
	return s.clear * (0.6 + 0.4*s.part) * (0.8 + 0.2*s.light) * math.Pow(0.9, float64(s.past))
}

// holds tells whether another sheet lies within this one, or nearly.
func (q Quad) holds(o Quad) bool {
	for i := range q {
		a, b := q[i], q[(i+1)%4]
		l := a.dist(b)
		for _, p := range o {
			if b.sub(a).cross(p.sub(a)) < -0.03*l*l {
				return false
			}
		}
	}
	return true
}

// view is a small and soft copy of a photo, in which the search is done.
type view struct {
	w, h int
	rgb  []uint8
}

func newView(src *Bitmap, w, h int) *view {
	small := src.RGBA(w, h)
	rgb := make([]uint8, w*h*3)
	for i := range w * h {
		copy(rgb[i*3:i*3+3], small.Pix[i*4:])
	}
	return &view{w, h, soften(rgb, w, h)}
}

// at is the colour of the pixel at a place, or of the nearest one.
func (v *view) at(x, y float64) []uint8 {
	xi, yi := min(max(int(x), 0), v.w-1), min(max(int(y), 0), v.h-1)
	return v.rgb[(yi*v.w+xi)*3:]
}

// soften makes every pixel the mean of those around it, the nearest the most.
// It takes the noise away, and the letters.
func soften(p []uint8, w, h int) []uint8 {
	wide := make([]uint16, len(p))
	out := make([]uint8, len(p))
	rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			row, dst := p[y*w*3:(y+1)*w*3], wide[y*w*3:]
			for x := range w {
				a, b, c, d := max(x-2, 0)*3, max(x-1, 0)*3, min(x+1, w-1)*3, min(x+2, w-1)*3
				for k := range 3 {
					dst[x*3+k] = uint16(row[a+k]) + 4*uint16(row[b+k]) + 6*uint16(row[x*3+k]) + 4*uint16(row[c+k]) + uint16(row[d+k])
				}
			}
		}
	})
	rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			a, b, c, d := wide[max(y-2, 0)*w*3:], wide[max(y-1, 0)*w*3:], wide[min(y+1, h-1)*w*3:], wide[min(y+2, h-1)*w*3:]
			mid, dst := wide[y*w*3:], out[y*w*3:]
			for i := range w * 3 {
				dst[i] = uint8((uint32(a[i]) + 4*uint32(b[i]) + 6*uint32(mid[i]) + 4*uint32(c[i]) + uint32(d[i]) + 128) >> 8)
			}
		}
	})
	return out
}

// edge is a place where the picture changes: where it is, seen from the middle
// of the picture, the direction in which it changes in degrees, and how much.
type edge struct {
	x, y  float64
	angle float64
	size  float32
	used  bool
}

// leastEdge is what is left of the least step in a soft picture.
const leastEdge = 0.68 * minStep

// edges finds the places where the picture changes most: every one is the
// place with the largest change of those across it.
func (v *view) edges() []edge {
	w, h := v.w, v.h
	gx, gy := make([]int16, w*h), make([]int16, w*h)
	size := make([]float32, w*h)
	rows(h, func(from, to int) {
		for y := from; y < to; y++ {
			up, down := v.rgb[max(y-1, 0)*w*3:], v.rgb[min(y+1, h-1)*w*3:]
			row := v.rgb[y*w*3:]
			for x := range w {
				l, r := max(x-1, 0)*3, min(x+1, w-1)*3
				most := 0
				for k := range 3 { // the colour that changes most
					dx, dy := int(row[r+k])-int(row[l+k]), int(down[x*3+k])-int(up[x*3+k])
					if d := dx*dx + dy*dy; d > most {
						most = d
						gx[y*w+x], gy[y*w+x] = int16(dx), int16(dy)
					}
				}
				size[y*w+x] = float32(math.Sqrt(float64(most)))
			}
		}
	})
	var out []edge
	for y := 1; y < h-1; y++ {
		for x := 1; x < w-1; x++ {
			i := y*w + x
			m := size[i]
			if m < leastEdge {
				continue
			}
			// The two places across it, of the eight around.
			dx, dy := 0, 0
			ax, ay := math.Abs(float64(gx[i])), math.Abs(float64(gy[i]))
			if ax > 0.4142*ay {
				dx = 1
			}
			if ay > 0.4142*ax {
				dy = 1
				if dx == 1 && (gx[i] > 0) != (gy[i] > 0) {
					dy = -1
				}
			}
			before, after := size[i-dy*w-dx], size[i+dy*w+dx]
			if m <= before || m < after {
				continue
			}
			// And where between them the change is largest.
			off := float64(0.5 * (before - after) / (before - 2*m + after))
			out = append(out, edge{
				x:     float64(x) + 0.5 + off*float64(dx) - float64(w)/2,
				y:     float64(y) + 0.5 + off*float64(dy) - float64(h)/2,
				angle: half(math.Atan2(float64(gy[i]), float64(gx[i])) * 180 / math.Pi),
				size:  m,
			})
		}
	}
	// A carpet or a cloth is all edges. The strongest are kept.
	if most := w * h / 6; len(out) > most {
		sort.Slice(out, func(i, j int) bool { return out[i].size > out[j].size })
		out = out[:most]
	}
	return out
}

// half brings an angle in degrees to between 0 and 180: a line has no front
// and no back.
func half(angle float64) float64 {
	if angle < 0 {
		angle += 180
	}
	if angle >= 180 {
		angle -= 180
	}
	return angle
}

// turn is the angle between two directions, in degrees from 0 to 90.
func turn(a, b float64) float64 {
	d := math.Abs(a - b)
	return min(d, 180-d)
}

// line is a straight line in the picture, and what is known of every step of
// a pixel along it, from where it comes into the picture: the colours at both
// sides of it, and whether they differ enough. That is counted for red, green
// and blue, and for more and for less, each on its own: along the side of a
// sheet the difference is the same all the way, and along the grain of wood it
// is not.
type line struct {
	at, dir Point
	angle   float64       // of the direction across it, in degrees from 0 to 180
	from    float64       // where it comes into the picture, in steps from at
	clear   [][6]int32    // the steps with a difference, counted up to each step
	tone    [2][][3]int32 // the colours at its two sides, added up
}

// lines finds the straight lines in the picture, the longest first. Every edge
// votes for the lines that it can be on (the transform of Hough), a strong
// edge with more votes than a weak one. The line with the most votes is taken,
// its edges give their votes back, and so on.
func (v *view) lines() []line {
	edges := v.edges()
	var cos, sin [180]float64
	for i := range cos {
		cos[i], sin[i] = math.Cos(float64(i)*math.Pi/180), math.Sin(float64(i)*math.Pi/180)
	}
	// The edges by their direction, to find those of a line fast.
	sort.Slice(edges, func(i, j int) bool { return edges[i].angle < edges[j].angle })
	var first [181]int
	for i, e := 0, 0; i <= 180; i++ {
		for e < len(edges) && edges[e].angle < float64(i) {
			e++
		}
		first[i] = e
	}
	// A line is known by the direction across it and how far it is from the
	// middle of the picture.
	off := math.Hypot(float64(v.w), float64(v.h))/2 + 2
	far := int(2*off) + 1
	votes := make([]int32, 180*far)
	var most [180]int32 // the most votes for a direction, and where
	var where [180]int
	var stale [180]bool
	vote := func(e *edge, sign int32) {
		base := int(e.angle + 0.5)
		weight := sign * int32(min(max(e.size/leastEdge, 1), 3)+0.5)
		for k := -3; k <= 3; k++ {
			a := (base + k + 180) % 180
			r := int(e.x*cos[a] + e.y*sin[a] + off + 0.5)
			n := weight * int32(4-max(k, -k))
			votes[a*far+r-1] += n
			votes[a*far+r] += 2 * n
			votes[a*far+r+1] += n
			stale[a] = true
		}
	}
	for i := range edges {
		vote(&edges[i], 1)
	}
	// on lists the edges on a line.
	on := func(angle float64, c, s, r, near, wide float64) []int {
		var list []int
		for b := int(math.Floor(angle - wide)); b <= int(angle+wide); b++ {
			a := (b + 180) % 180
			for i := first[a]; i < first[a+1]; i++ {
				e := &edges[i]
				if !e.used && math.Abs(e.x*c+e.y*s-r) <= near && turn(e.angle, angle) <= wide {
					list = append(list, i)
				}
			}
		}
		return list
	}
	short := 0.07 * float64(max(v.w, v.h)) // of a side
	var out []line
	for tries := 0; len(out) < maxLines && tries < 3*maxLines; tries++ {
		best := 0
		for a := range most {
			if stale[a] {
				stale[a], most[a] = false, 0
				for r, n := range votes[a*far : (a+1)*far] {
					if n > most[a] {
						most[a], where[a] = n, r
					}
				}
			}
			if most[a] > most[best] {
				best = a
			}
		}
		if float64(most[best]) < 4*short { // an edge on the line gives some four votes
			break
		}
		a, at := best, best*far+where[best]
		stale[a] = true
		// The edges on it, and the line that fits them best.
		list := on(float64(a), cos[a], sin[a], float64(where[a])-off, 2, 8)
		var c, dir Point
		angle := float64(a)
		for range 3 {
			if len(list) < int(short) {
				break
			}
			pts := make([]Point, len(list))
			for i, e := range list {
				pts[i] = Point{edges[e].x, edges[e].y}
			}
			c, dir = fitLine(pts)
			angle = half(math.Atan2(dir.X, -dir.Y) * 180 / math.Pi)
			list = on(angle, -dir.Y, dir.X, -dir.Y*c.X+dir.X*c.Y, 1.5, 10)
		}
		if len(list) < int(short) {
			votes[at] = 0
			continue
		}
		for _, e := range list {
			vote(&edges[e], -1)
			edges[e].used = true
		}
		votes[at] = min(votes[at], 0)
		l := line{at: Point{c.X + float64(v.w)/2, c.Y + float64(v.h)/2}, dir: dir, angle: angle}
		v.walk(&l)
		out = append(out, l)
	}
	return out
}

// walk looks at the colours at both sides of a line, at every step along it.
func (v *view) walk(l *line) {
	// Where the line is in the picture.
	lo, hi := math.Inf(-1), math.Inf(1)
	for _, c := range [2][3]float64{{l.at.X, l.dir.X, float64(v.w)}, {l.at.Y, l.dir.Y, float64(v.h)}} {
		if math.Abs(c[1]) < 1e-9 {
			continue
		}
		a, b := -c[0]/c[1], (c[2]-c[0])/c[1]
		lo, hi = max(lo, min(a, b)), min(hi, max(a, b))
	}
	if math.IsInf(lo, 0) || math.IsInf(hi, 0) || hi <= lo {
		lo, hi = 0, 0
	}
	l.from = math.Ceil(lo)
	n := max(int(hi-l.from), 0)
	l.clear = make([][6]int32, n+1)
	l.tone = [2][][3]int32{make([][3]int32, n+1), make([][3]int32, n+1)}
	for i := range n {
		t := l.from + float64(i) + 0.5
		x, y := l.at.X+t*l.dir.X, l.at.Y+t*l.dir.Y
		a, b := v.at(x-across*l.dir.Y, y+across*l.dir.X), v.at(x+across*l.dir.Y, y-across*l.dir.X)
		l.clear[i+1] = l.clear[i]
		for k := range 3 {
			l.tone[0][i+1][k] = l.tone[0][i][k] + int32(a[k])
			l.tone[1][i+1][k] = l.tone[1][i][k] + int32(b[k])
			if d := int(a[k]) - int(b[k]); d >= minStep {
				l.clear[i+1][2*k]++
			} else if d <= -minStep {
				l.clear[i+1][2*k+1]++
			}
		}
	}
}

// side tells of the part of a line between two places how much of it is
// clear, from 0 to 1, the mean colours at its two sides, that at the side of
// in first, and how many of its ends go on.
func (l *line) side(p, q, in Point) (clear float64, paper, table [3]float64, past int) {
	const corner = 2 // a corner is round in a soft picture
	a := (p.X-l.at.X)*l.dir.X + (p.Y-l.at.Y)*l.dir.Y - l.from
	b := (q.X-l.at.X)*l.dir.X + (q.Y-l.at.Y)*l.dir.Y - l.from
	if a > b {
		a, b = b, a
	}
	length := b - a - 2*corner
	i, j := min(max(int(a+corner+0.5), 0), len(l.clear)-1), min(max(int(b-corner+0.5), 0), len(l.clear)-1)
	if length < 4 || j <= i {
		return
	}
	near := 0
	if (in.X-l.at.X)*-l.dir.Y+(in.Y-l.at.Y)*l.dir.X < 0 {
		near = 1
	}
	for k := range paper {
		paper[k] = float64(l.tone[near][j][k]-l.tone[near][i][k]) / float64(j-i)
		table[k] = float64(l.tone[1-near][j][k]-l.tone[1-near][i][k]) / float64(j-i)
	}
	most, which := int32(0), 0
	for k := range l.clear[j] {
		if n := l.clear[j][k] - l.clear[i][k]; n > most {
			most, which = n, k
		}
	}
	// The side of a sheet ends at its corners. A line that goes on past them
	// in the same way is of something else: the edge of a table, or a line
	// on the paper.
	reach := max(int(0.15*length), 6)
	for _, e := range [2][2]int{{int(a-corner+0.5) - reach, int(a - corner + 0.5)}, {int(b + corner + 0.5), int(b+corner+0.5) + reach}} {
		from, to := max(e[0], 0), min(e[1], len(l.clear)-1)
		if to-from >= 4 && float64(l.clear[to][which]-l.clear[from][which]) >= 0.8*float64(to-from) {
			past++
		}
	}
	return float64(most) / length, paper, table, past
}

// sheets tries every four lines as the sides of a sheet, and returns the best
// of them, the best first.
func (v *view) sheets(lines []line) []sheet {
	n := len(lines)
	mx, my := 0.04*float64(v.w), 0.04*float64(v.h)
	type crossing struct {
		at Point
		ok bool
	}
	cross := make([]crossing, n*n)
	for i := range lines {
		for j := i + 1; j < n; j++ {
			a, b := &lines[i], &lines[j]
			if turn(a.angle, b.angle) < 30 {
				continue
			}
			p, ok := meet(a.at, Point{a.at.X + a.dir.X, a.at.Y + a.dir.Y}, b.at, Point{b.at.X + b.dir.X, b.at.Y + b.dir.Y})
			ok = ok && p.X >= -mx && p.Y >= -my && p.X <= float64(v.w)+mx && p.Y <= float64(v.h)+my
			cross[i*n+j], cross[j*n+i] = crossing{p, ok}, crossing{p, ok}
		}
	}
	var out []sheet
	var others []int
	for i := range lines {
		for j := i + 1; j < n; j++ {
			// Two lines that do not cross in the picture, and the lines that
			// cross both.
			if turn(lines[i].angle, lines[j].angle) > 45 {
				continue
			}
			others = others[:0]
			for k := i + 1; k < n; k++ {
				if cross[i*n+k].ok && cross[j*n+k].ok {
					others = append(others, k)
				}
			}
			for a, k := range others {
				for _, l := range others[a+1:] {
					q := Quad{cross[i*n+k].at, cross[k*n+j].at, cross[j*n+l].at, cross[l*n+i].at}
					on := [4]int{k, j, l, i}
					if q.area() < 0 {
						q[1], q[3] = q[3], q[1]
						on = [4]int{i, l, j, k}
					}
					part := q.area() / float64(v.w*v.h)
					if part < minSheet || !q.Valid() {
						continue
					}
					s, ok := v.sheet(lines, q, on)
					if !ok {
						continue
					}
					// The best are kept, in order.
					s.part = part
					at := len(out)
					for at > 0 && s.first() > out[at-1].first() {
						at--
					}
					if at < maxSheets {
						out = append(out, sheet{})
						copy(out[at+1:], out[at:])
						out[at] = s
						out = out[:min(len(out), maxSheets)]
					}
				}
			}
		}
	}
	return out
}

// sheet measures the sides of four corners, where side i is on line on[i].
// It reports false when a side is not clear.
func (v *view) sheet(lines []line, q Quad, on [4]int) (sheet, bool) {
	middle := Point{(q[0].X + q[1].X + q[2].X + q[3].X) / 4, (q[0].Y + q[1].Y + q[2].Y + q[3].Y) / 4}
	var s sheet
	var mean [3]float64
	for i := range q {
		clear, paper, table, past := lines[on[i]].side(q[i], q[(i+1)%4], middle)
		if clear < 0.5 {
			return s, false
		}
		s.clear += clear / 4
		s.past += past
		for k := range mean {
			s.tone[i][k] = paper[k] - table[k]
			mean[k] += paper[k] / 4
		}
	}
	if s.clear < 0.7 {
		return s, false
	}
	s.light = min(mean[0], mean[1], mean[2]) / 255
	// Start with the top left corner.
	first := 0
	for i := range q {
		if q[i].X+q[i].Y < q[first].X+q[first].Y {
			first = i
		}
	}
	for i := range q {
		s.quad[i] = q[(first+i)%4]
	}
	s.tone = [4][3]float64{s.tone[first], s.tone[(first+1)%4], s.tone[(first+2)%4], s.tone[(first+3)%4]}
	return s, true
}

// regions finds the light parts of the picture that have four corners. Paper
// is light and has little colour, so the least of red, green and blue is high
// on it and low on most of what it lies on. At a number of levels the picture
// is cut in light and dark, at half its size, and of every large light part
// the outline is brought back to four corners.
func (v *view) regions() []sheet {
	w, h := v.w/2, v.h/2
	g := make([]uint8, w*h)
	for y := range h {
		for x := range w {
			sum := 0
			for _, i := range [4]int{2*y*v.w + 2*x, 2*y*v.w + 2*x + 1, (2*y+1)*v.w + 2*x, (2*y+1)*v.w + 2*x + 1} {
				sum += int(min(v.rgb[i*3], v.rgb[i*3+1], v.rgb[i*3+2]))
			}
			g[y*w+x] = uint8(sum / 4)
		}
	}
	var out []sheet
	seen := make([]bool, w*h)
	lo, hi := make([]int32, h), make([]int32, h)
	var stack []int32
	for level := 56; level <= 244; level += 8 {
		clear(seen)
		for i := range g {
			if seen[i] || int(g[i]) < level {
				continue
			}
			// The light part that this pixel is in, and where it begins and
			// ends on every row.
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
			for k := range q {
				q[k].X *= float64(v.w) / float64(w)
				q[k].Y *= float64(v.h) / float64(h)
			}
			out = append(out, v.measure(q))
		}
	}
	return out
}

// measure looks at the colours at both sides of every side of four corners.
func (v *view) measure(q Quad) sheet {
	s := sheet{quad: q}
	var mean [3]float64
	for i := range q {
		a, b := q[i], q[(i+1)%4]
		l := a.dist(b)
		dir := Point{(b.X - a.X) / l, (b.Y - a.Y) / l}
		var count [6]int
		var in, out [3]float64
		n := 0
		for t := 2.5; t < l-2; t++ {
			x, y := a.X+t*dir.X, a.Y+t*dir.Y
			p, o := v.at(x-across*dir.Y, y+across*dir.X), v.at(x+across*dir.Y, y-across*dir.X)
			for k := range 3 {
				in[k] += float64(p[k])
				out[k] += float64(o[k])
				if d := int(p[k]) - int(o[k]); d >= minStep {
					count[2*k]++
				} else if d <= -minStep {
					count[2*k+1]++
				}
			}
			n++
		}
		if n == 0 {
			continue
		}
		s.clear += float64(slices.Max(count[:])) / float64(n) / 4
		for k := range mean {
			s.tone[i][k] = (in[k] - out[k]) / float64(n)
			mean[k] += in[k] / float64(n) / 4
		}
	}
	s.light = min(mean[0], mean[1], mean[2]) / 255
	return s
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
	// Start with the top left corner.
	first := 0
	for i := range p {
		if p[i].X+p[i].Y < p[first].X+p[first].Y {
			first = i
		}
	}
	q := Quad{p[first], p[(first+1)%4], p[(first+2)%4], p[(first+3)%4]}
	return q, q.Valid()
}

// settle moves the sides of a sheet to where the picture at its full size goes
// from the colour of the paper to another, and returns how much of the sides
// is on a straight line, from 0 to 1. A pixel of the small picture is scale
// pixels here, and tone tells for every side how the paper differs from what
// is around it.
func settle(src *Bitmap, q Quad, scale float64, tone [4][3]float64) (Quad, float64, bool) {
	const (
		steps = 48
		reach = 6 // steps of half a small pixel that a side can be off
		wide  = 4 // and that are compared at each side of it
	)
	h := max(scale/2, 0.5)
	straight := 0.0
	var sides [4][2]Point
	for i := range q {
		a, b := q[i], q[(i+1)%4]
		l := a.dist(b)
		along := Point{(b.X - a.X) / l, (b.Y - a.Y) / l}
		out := Point{along.Y, -along.X} // away from the sheet
		t := tone[i]
		if src.N == 1 {
			t = [3]float64{t[0] + t[1] + t[2], 0, 0}
		}
		if size := math.Sqrt(t[0]*t[0] + t[1]*t[1] + t[2]*t[2]); size > 0 {
			t = [3]float64{t[0] / size, t[1] / size, t[2] / size}
		}
		var found []Point
		var level [2*(reach+wide) + 1][3]float64
		var change [2*reach + 1]float64
		for s := range steps {
			f := 0.05 + 0.9*float64(s)/(steps-1)
			at := Point{a.X + f*(b.X-a.X), a.Y + f*(b.Y-a.Y)}
			if at.X < 0 || at.Y < 0 || at.X >= float64(src.W) || at.Y >= float64(src.H) {
				continue
			}
			// The colours on a line across the side.
			for j := range level {
				d := float64(j-reach-wide) * h
				level[j] = [3]float64{}
				for k := -1; k <= 1; k++ {
					src.sample(Point{at.X + d*out.X + float64(k)*scale*along.X, at.Y + d*out.Y + float64(k)*scale*along.Y}, &level[j])
				}
			}
			// How much they change at every place on that line: what is just
			// at the side of the paper, less what is just past it.
			most, where := 0.0, 0
			for j := range change {
				sum := 0.0
				for k := 1; k <= wide; k++ {
					in, off := &level[j+wide-k], &level[j+wide+k]
					sum += t[0]*(in[0]-off[0]) + t[1]*(in[1]-off[1]) + t[2]*(in[2]-off[2])
				}
				change[j] = sum / (3 * wide)
				if change[j] > most {
					most, where = change[j], j
				}
			}
			if most < minStep {
				continue
			}
			d := float64(where - reach)
			if where > 0 && where < len(change)-1 {
				if bend := change[where-1] - 2*most + change[where+1]; bend < 0 {
					d += 0.5 * (change[where-1] - change[where+1]) / bend
				}
			}
			found = append(found, Point{at.X + d*h*out.X, at.Y + d*h*out.Y})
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
				if math.Abs(dir.cross(p.sub(from))) <= limit*scale {
					keep = append(keep, p)
				}
			}
		}
		straight += float64(len(keep)) / steps / 4
		sides[i] = [2]Point{from, {from.X + dir.X, from.Y + dir.Y}}
	}
	var r Quad
	for i := range r {
		p, ok := meet(sides[(i+3)%4][0], sides[(i+3)%4][1], sides[i][0], sides[i][1])
		mx, my := 0.04*float64(src.W), 0.04*float64(src.H)
		if !ok || p.X < -mx || p.Y < -my || p.X > float64(src.W)+mx || p.Y > float64(src.H)+my {
			return q, 0, false
		}
		r[i] = p
	}
	return r, straight, r.Valid() && r.area() >= minSheet*float64(src.W*src.H)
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
