package scan

import "math"

// Point is a place on a picture, in pixels. The middle of the first pixel is
// at 0.5, 0.5.
type Point struct{ X, Y float64 }

func (p Point) sub(q Point) Point     { return Point{p.X - q.X, p.Y - q.Y} }
func (p Point) dist(q Point) float64  { return math.Hypot(p.X-q.X, p.Y-q.Y) }
func (p Point) cross(q Point) float64 { return p.X*q.Y - p.Y*q.X }

// Quad is a sheet of paper on a picture: its top left, top right, bottom right
// and bottom left corner.
type Quad [4]Point

// whole is all of a picture.
func whole(b *Bitmap) Quad {
	w, h := float64(b.W), float64(b.H)
	return Quad{{0, 0}, {w, 0}, {w, h}, {0, h}}
}

func (q Quad) area() float64 {
	var sum float64
	for i := range q {
		sum += q[i].cross(q[(i+1)%4])
	}
	return sum / 2
}

// Valid tells whether the corners make a sheet: no side crosses another and
// there is no dent in it.
func (q Quad) Valid() bool {
	for i := range q {
		a, b := q[(i+1)%4].sub(q[i]), q[(i+2)%4].sub(q[(i+1)%4])
		la, lb := math.Hypot(a.X, a.Y), math.Hypot(b.X, b.Y)
		if la < 8 || lb < 8 || a.cross(b) < 0.2*la*lb {
			return false
		}
	}
	return true
}

// homography maps places on a sheet, from 0 to 1 along its sides, to places on
// a picture. A flat thing looks like this through a lens, whatever the angle.
type homography [8]float64

func (q Quad) homography() homography {
	d1, d2 := q[1].sub(q[2]), q[3].sub(q[2])
	s := Point{q[0].X - q[1].X + q[2].X - q[3].X, q[0].Y - q[1].Y + q[2].Y - q[3].Y}
	den := d1.cross(d2)
	if den == 0 {
		den = 1e-9
	}
	g, h := s.cross(d2)/den, d1.cross(s)/den
	return homography{
		q[1].X - q[0].X + g*q[1].X, q[3].X - q[0].X + h*q[3].X, q[0].X,
		q[1].Y - q[0].Y + g*q[1].Y, q[3].Y - q[0].Y + h*q[3].Y, q[0].Y,
		g, h,
	}
}

func (m *homography) at(u, v float64) Point {
	w := m[6]*u + m[7]*v + 1
	return Point{(m[0]*u + m[1]*v + m[2]) / w, (m[3]*u + m[4]*v + m[5]) / w}
}

// aspect is how much wider than high the sheet really is, of which the corners
// are on a picture of w by h. The far side of a sheet looks shorter, and a
// sheet that is seen at an angle looks less high. How a lens does that gives
// the real shape back: "Whiteboard scanning and image enhancement", Zhang and
// He, 2006.
func (q Quad) aspect(w, h int) float64 {
	type vec [3]float64
	cross := func(a, b vec) vec {
		return vec{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
	}
	dot := func(a, b vec) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
	m := func(p Point) vec { return vec{p.X - float64(w)/2, p.Y - float64(h)/2, 1} }
	m1, m2, m3, m4 := m(q[0]), m(q[1]), m(q[3]), m(q[2])
	k2 := dot(cross(m1, m4), m3) / dot(cross(m2, m4), m3)
	k3 := dot(cross(m1, m4), m2) / dot(cross(m3, m4), m2)
	var n2, n3 vec
	for i := range 3 {
		n2[i], n3[i] = k2*m2[i]-m1[i], k3*m3[i]-m1[i]
	}
	// The focal length of the lens follows from the corners too, but only
	// when the sheet is at an angle in both directions. Otherwise that of a
	// usual phone or webcam is near enough.
	long := float64(max(w, h))
	f2 := -(n2[0]*n3[0] + n2[1]*n3[1]) / (n2[2] * n3[2])
	if math.Abs(n2[2]) < 0.04 || math.Abs(n3[2]) < 0.04 || !(f2 > 0.5*0.5*long*long && f2 < 2*2*long*long) {
		f2 = 0.8 * 0.8 * long * long
	}
	r := math.Sqrt(((n2[0]*n2[0]+n2[1]*n2[1])/f2 + n2[2]*n2[2]) / ((n3[0]*n3[0]+n3[1]*n3[1])/f2 + n3[2]*n3[2]))
	if math.IsNaN(r) || r < 0.05 || r > 20 {
		return (q[0].dist(q[1]) + q[3].dist(q[2])) / (q[0].dist(q[3]) + q[1].dist(q[2]))
	}
	return r
}

// Map is the place on the picture of a place on the sheet, from 0 to 1 along
// its sides.
func (q Quad) Map() func(u, v float64) Point {
	m := q.homography()
	return m.at
}

// Unmap is the other way around: the place on the sheet of a place on the
// picture.
func (q Quad) Unmap() func(p Point) (u, v float64) {
	m := q.homography()
	a, b, c, d, e, f, g, h := m[0], m[1], m[2], m[3], m[4], m[5], m[6], m[7]
	return func(p Point) (float64, float64) {
		w := (d*h-e*g)*p.X + (b*g-a*h)*p.Y + a*e - b*d
		return ((e-f*h)*p.X + (c*h-b)*p.Y + b*f - c*e) / w, ((f*g-d)*p.X + (a-c*g)*p.Y + c*d - a*f) / w
	}
}
