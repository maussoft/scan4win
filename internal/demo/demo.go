// Package demo has a scanner and a webcam that do not exist. They are there
// for screenshots of scan4win and to try it where there are no real ones, as
// under Wine, and their pictures are what the tests look for paper in.
package demo

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/mevdschee/scan4win/internal/device"
	"github.com/mevdschee/scan4win/internal/scan"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// face loads a font of Go in a size in pixels.
func face(ttf []byte, px float64) font.Face {
	f, err := opentype.Parse(ttf)
	if err != nil {
		panic(err)
	}
	fc, err := opentype.NewFace(f, &opentype.FaceOptions{Size: px, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	return fc
}

const words = "The meeting began at nine and everyone was there on time. First the plans for the new " +
	"library were shown, with a reading room on the side of the garden and a small stage. The costs " +
	"are within the budget of last year. Work can begin in spring when the old shed is gone. Members " +
	"asked for more bicycle stands and for benches near the entrance, and both were added. "

// Letter draws a sheet with text on it: of a size in inches, with letters of a
// size in points.
func Letter(title string, w, h float64, dpi int, points float64) *scan.Bitmap {
	pw, ph := int(math.Round(w*float64(dpi))), int(math.Round(h*float64(dpi)))
	img := image.NewRGBA(image.Rect(0, 0, pw, ph))
	draw.Draw(img, img.Rect, image.White, image.Point{}, draw.Src)
	px := points / 72 * float64(dpi)
	margin := int(float64(pw) * 0.11)
	text := func(fc font.Face, s string, x, y int, c color.Color) int {
		d := font.Drawer{Dst: img, Src: image.NewUniform(c), Face: fc, Dot: fixed.P(x, y)}
		d.DrawString(s)
		return d.Dot.X.Round()
	}
	bar := image.Rect(margin, margin*2/3, pw-margin, margin*2/3+int(px*0.5))
	draw.Draw(img, bar, image.NewUniform(color.RGBA{0x0B, 0x4F, 0x9E, 0xFF}), image.Point{}, draw.Src)
	y := bar.Max.Y + int(px*3)
	text(face(gobold.TTF, px*1.8), title, margin, y, color.RGBA{0x0B, 0x4F, 0x9E, 0xFF})
	y += int(px * 2.4)
	body := face(goregular.TTF, px)
	space := font.MeasureString(body, " ").Round()
	x, start, n := margin, 0, 0
	for i := 0; y < ph-margin; i++ {
		if i == len(words) {
			i = 0
			start = 0
		}
		if words[i] != ' ' {
			continue
		}
		word := words[start:i]
		start = i + 1
		if x+font.MeasureString(body, word).Round() > pw-margin {
			x, y, n = margin, y+int(px*1.45), n+1
			if n%8 == 7 {
				y += int(px * 1.1)
			}
			if y >= ph-margin {
				break
			}
		}
		x = text(body, word, x, y, color.Gray{0x20}) + space
	}
	return scan.FromImage(img)
}

// Scene makes a photo of a sheet that lies on a table, of w by h pixels. The
// light comes from one side and there is noise in it, as much as a level.
func Scene(sheet *scan.Bitmap, w, h int, q scan.Quad, noise float64, seed uint64) *scan.Bitmap {
	// Read a smaller sheet when it is far away: four places are read for a
	// pixel of the photo, and together they must see all of it.
	wide := int(math.Hypot(q[1].X-q[0].X, q[1].Y-q[0].Y)) + 1
	high := int(math.Hypot(q[3].X-q[0].X, q[3].Y-q[0].Y)) + 1
	if 2*wide < sheet.W {
		sheet = scan.FromImage(sheet.RGBA(2*wide, 2*high))
	}
	out := scan.NewBitmap(w, h, 3)
	back := q.Unmap()
	var wg sync.WaitGroup
	const parts = 8
	for part := range parts {
		wg.Go(func() {
			r := rand.New(rand.NewPCG(seed, uint64(part)))
			for y := part * h / parts; y < (part+1)*h/parts; y++ {
				for x := range w {
					// The table, with the grain of wood.
					fx, fy := float64(x)/float64(w), float64(y)/float64(h)
					grain := 10 * math.Sin(fy*90+6*math.Sin(fx*5)+2*math.Sin(fx*23))
					c := [3]float64{122 + grain, 84 + grain, 54 + grain*0.7}
					// Four places in every pixel, for smooth edges.
					var paper [3]float64
					on := 0.0
					for i := range 4 {
						u, v := back(scan.Point{X: float64(x) + 0.25 + 0.5*float64(i%2), Y: float64(y) + 0.25 + 0.5*float64(i/2)})
						if u < 0 || v < 0 || u >= 1 || v >= 1 {
							continue
						}
						on += 0.25
						sx, sy := u*float64(sheet.W)-0.5, v*float64(sheet.H)-0.5
						x0, y0 := max(int(sx), 0), max(int(sy), 0)
						x1, y1 := min(x0+1, sheet.W-1), min(y0+1, sheet.H-1)
						ax, ay := max(sx-float64(x0), 0), max(sy-float64(y0), 0)
						for k := range paper {
							at := func(x, y int) float64 { return float64(sheet.Pix[(y*sheet.W+x)*sheet.N+k*(sheet.N/3)]) }
							paper[k] += 0.25 * ((at(x0, y0)*(1-ax)+at(x1, y0)*ax)*(1-ay) + (at(x0, y1)*(1-ax)+at(x1, y1)*ax)*ay)
						}
					}
					light := 0.92 - 0.28*fx - 0.12*fy
					tint := [3]float64{1, 0.97, 0.90}
					for k := range c {
						v := (c[k]*(1-on) + paper[k]*on) * light * tint[k]
						if noise > 0 {
							v += r.NormFloat64() * noise
						}
						out.Pix[(y*w+x)*3+k] = uint8(min(max(v+0.5, 0), 255))
					}
				}
			}
		})
	}
	wg.Wait()
	return out
}

// System is a computer with a scanner and a webcam.
type System struct{}

func (System) List() ([]device.Device, error) {
	return []device.Device{
		{ID: "demo-scanner", Name: "Example Scanner 2000"},
		{ID: "demo-webcam", Name: "Example Webcam", Camera: true},
	}, nil
}

func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

func (System) Scan(ctx context.Context, id string, s device.Settings, on device.Events) error {
	if id != "demo-scanner" {
		return device.ErrGone
	}
	w, h := s.W, s.H
	if w == 0 || h == 0 {
		w, h = 8.5, 11.7
	}
	titles := []string{"Minutes of the meeting"}
	if s.Source != device.SourceGlass {
		titles = []string{"Minutes of the meeting", "Plans for the library", "Costs and planning"}
	}
	for _, title := range titles {
		for percent := 0; percent < 100; percent += 10 {
			on.Progress(percent)
			if !wait(ctx, 60*time.Millisecond) {
				return device.ErrCancelled
			}
		}
		b := Letter(title, w, h, s.DPI, 11)
		if s.Mode != scan.ModeColor {
			b = b.Gray()
		}
		on.Page(b, s.DPI)
	}
	return nil
}

// Watch shows a sheet that is put down, lies still with the small movements
// of a hand that holds the webcam, and is replaced by another.
func (System) Watch(ctx context.Context, id string, picture func(*scan.Bitmap)) error {
	if id != "demo-webcam" {
		return device.ErrGone
	}
	const w, h = 1280, 720
	start := time.Now()
	var sheet *scan.Bitmap
	number := -1
	for seed := uint64(1); ; seed++ {
		if !wait(ctx, 50*time.Millisecond) {
			return nil
		}
		t := time.Since(start).Seconds()
		if n := int(t / 9); n != number {
			number = n
			sheet = Letter(fmt.Sprintf("Page %d of the report", n+1), 210/25.4, 297/25.4, 150, 11)
		}
		t = math.Mod(t, 9)
		away := 0.0 // how far the sheet is from its place
		if t < 1.2 {
			away = 1.2 - t
		} else if t > 8 {
			away = t - 8
		}
		dx, dy := away*900+1.2*math.Sin(t*5), 1.1*math.Cos(t*3.7)
		q := scan.Quad{{X: 452, Y: 46}, {X: 846, Y: 58}, {X: 886, Y: 672}, {X: 396, Y: 654}}
		for i := range q {
			q[i].X += dx
			q[i].Y += dy
		}
		picture(Scene(sheet, w, h, q, 3, seed))
	}
}
