package scan_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/maussoft/scan4win/internal/demo"
	"github.com/maussoft/scan4win/internal/scan"
)

// far is the largest distance between the corners of two sheets.
func far(a, b scan.Quad) float64 {
	d := 0.0
	for i := range a {
		d = max(d, math.Hypot(a[i].X-b[i].X, a[i].Y-b[i].Y))
	}
	return d
}

// camera puts a sheet of w by h in front of a lens, tilted and turned, and
// returns its corners on a photo: the real perspective, to test the guess of
// the size with.
func camera(w, h, pw, ph, tiltX, tiltY, turn, fill float64) scan.Quad {
	f := 0.8 * max(pw, ph)
	var q scan.Quad
	for i, c := range [4][2]float64{{-w / 2, -h / 2}, {w / 2, -h / 2}, {w / 2, h / 2}, {-w / 2, h / 2}} {
		x, y := c[0]*math.Cos(turn)-c[1]*math.Sin(turn), c[0]*math.Sin(turn)+c[1]*math.Cos(turn)
		y, z := y*math.Cos(tiltX), y*math.Sin(tiltX)
		x, z = x*math.Cos(tiltY)+z*math.Sin(tiltY), z*math.Cos(tiltY)-x*math.Sin(tiltY)
		away := f*h/(fill*ph) + z
		q[i] = scan.Point{X: pw/2 + f*x/away, Y: ph/2 + f*y/away}
	}
	return q
}

func TestPaperInPhoto(t *testing.T) {
	for _, c := range []struct {
		name   string
		paper  string
		points float64
		tiltX  float64
		tiltY  float64
		turn   float64
	}{
		{"straight", "a4", 11, 0, 0, 0},
		{"tilted", "a4", 11, 0.45, 0, 0},
		{"both ways", "a4", 10, 0.35, 0.3, 0.1},
		{"turned", "a4", 12, 0.1, -0.1, -0.25},
		{"letter", "letter", 11, 0, 0, 0.05},
		{"letter tilted", "letter", 11, 0.45, 0, 0},
		{"letter both ways", "letter", 12, 0.3, -0.35, 0.1},
		{"legal", "legal", 11, 0.2, 0.1, 0},
		{"a5", "a5", 10, 0.2, 0.1, 0.05},
		{"a5 large", "a5", 11, 0, 0, 0},
		{"a6", "a6", 9.5, 0.1, 0, 0},
		{"a3", "a3", 10, 0.1, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, _ := scan.PaperOf(c.paper)
			const w, h = 3000, 4000
			want := camera(p.W, p.H, w, h, c.tiltX, c.tiltY, c.turn, 0.75)
			photo := demo.Scene(demo.Letter("A letter", p.W, p.H, 300, c.points), w, h, want, 4, 1)
			page := scan.NewPhoto(photo, 150, scan.ModeBW, "")
			if !page.Clean {
				t.Fatal("no paper found")
			}
			if d := far(page.Quad, want); d > 12 {
				t.Errorf("a corner is %.1f pixels off: %v, want %v", d, page.Quad, want)
			}
			if page.Paper != c.paper {
				t.Errorf("the paper is %q (%.2f x %.2f), want %q", page.Paper, page.W, page.H, c.paper)
			}
			b := page.Bits()
			if b.N != 1 || b.W != int(math.Round(p.W*150)) || b.H != int(math.Round(p.H*150)) {
				t.Errorf("the page is %d x %d", b.W, b.H)
			}
			for x := range b.W {
				if b.Pix[x] != 255 || b.Pix[len(b.Pix)-1-x] != 255 {
					t.Fatal("the table shows at the edge")
				}
			}
			// Mostly white, in spite of the light, with some text.
			black := 0
			for _, v := range b.Pix {
				if v == 0 {
					black++
				} else if v != 255 {
					t.Fatalf("a level of %d in black and white", v)
				}
			}
			if part := float64(black) / float64(len(b.Pix)); part < 0.02 || part > 0.25 {
				t.Errorf("%.1f%% is black", part*100)
			}
		})
	}
}

// Paper does not have to be lighter than what it lies on, or much lighter.
func TestPaperAndTable(t *testing.T) {
	for name, c := range map[string][2][3]uint8{
		"brown envelope on white": {{178, 150, 112}, {240, 240, 238}},
		"white on light grey":     {{250, 250, 250}, {216, 215, 212}},
		"blue on wood":            {{150, 180, 225}, {140, 100, 60}},
	} {
		const w, h = 1600, 1200
		b := scan.NewBitmap(w, h, 3)
		want := scan.Quad{{X: 420, Y: 180}, {X: 1210, Y: 230}, {X: 1160, Y: 1010}, {X: 380, Y: 960}}
		back := want.Unmap()
		for y := range h {
			for x := range w {
				colour := c[1]
				if u, v := back(scan.Point{X: float64(x) + 0.5, Y: float64(y) + 0.5}); u >= 0 && v >= 0 && u <= 1 && v <= 1 {
					colour = c[0]
				}
				copy(b.Pix[(y*w+x)*3:], colour[:])
			}
		}
		q, ok := scan.Detect(b)
		if !ok {
			t.Errorf("%s: no paper found", name)
		} else if d := far(q, want); d > 4 {
			t.Errorf("%s: a corner is %.1f pixels off: %v", name, d, q)
		}
	}
}

func TestNoPaper(t *testing.T) {
	table := demo.Scene(scan.NewBitmap(3, 3, 3), 1600, 1200, scan.Quad{{X: -90, Y: -90}, {X: -50, Y: -90}, {X: -50, Y: -50}, {X: -90, Y: -50}}, 4, 1)
	sheet := demo.Letter("A letter", 210/25.4, 297/25.4, 150, 11)
	for name, b := range map[string]*scan.Bitmap{"table": table, "only the sheet": sheet, "black": scan.NewBitmap(900, 700, 3), "tiny": scan.NewBitmap(9, 9, 1)} {
		if q, ok := scan.Detect(b); ok {
			t.Errorf("%s: found paper at %v", name, q)
		}
	}
	// A file that is all page is a page as it is, with the size it has.
	p := scan.NewPhoto(sheet, 150, scan.ModeColor, "")
	if p.Clean || p.Paper != "a4" || p.Bits().W != sheet.W {
		t.Errorf("clean %v, paper %q, width %d", p.Clean, p.Paper, p.Bits().W)
	}
}

func TestScanIsExact(t *testing.T) {
	sheet := demo.Letter("A letter", 3, 2, 100, 11)
	p := scan.NewScan(sheet, 100, scan.ModeColor)
	if !bytes.Equal(p.Bits().Pix, sheet.Pix) {
		t.Error("a scan is not as it was scanned")
	}
	// Four quarter turns, and one to either side, change nothing.
	if q := p.Turn(true).Turn(true).Turn(true).Turn(true); !bytes.Equal(q.Bits().Pix, sheet.Pix) {
		t.Error("four turns are not none")
	}
	r := p.Turn(true).Bits()
	if r.W != sheet.H || r.H != sheet.W {
		t.Fatalf("turned it is %d x %d", r.W, r.H)
	}
	// What was at the left bottom is at the left top after a turn to the right.
	if !bytes.Equal(r.Pix[:3], sheet.Pix[(sheet.H-1)*sheet.W*3:][:3]) {
		t.Error("turned to the wrong side")
	}
	c := p.Crop(image.Rect(20, 30, 120, 90))
	b := c.Bits()
	if b.W != 100 || b.H != 60 || c.W != 1 {
		t.Fatalf("cropped it is %d x %d, %.2f inch", b.W, b.H, c.W)
	}
	for y := range b.H {
		if !bytes.Equal(b.Pix[y*300:(y+1)*300], sheet.Pix[((y+30)*sheet.W+20)*3:][:300]) {
			t.Fatalf("row %d of the crop is another", y)
		}
	}
	if p.SetDPI(300) != p || p.SetPaper("a4") != p {
		t.Error("a scan got another resolution or size")
	}
	if g := p.SetMode(scan.ModeGray).SetMode(scan.ModeColor).Bits(); !bytes.Equal(g.Pix, sheet.Pix) {
		t.Error("the colours did not come back")
	}
}

func TestDocument(t *testing.T) {
	var d scan.Document
	if d.Current() != nil || d.Delete() || d.Undo() || d.Move(1) {
		t.Fatal("an empty document does something")
	}
	var p [3]*scan.Page
	for i := range p {
		p[i] = scan.NewScan(scan.NewBitmap(10, 10, 1), 100, scan.ModeGray)
		d.Add(p[i])
	}
	if d.Len() != 3 || d.Current() != p[2] {
		t.Fatal("not three pages with the last one shown")
	}
	d.Select(0)
	if d.Move(-1) || !d.Move(1) || d.Pages()[0] != p[1] || d.Current() != p[0] {
		t.Fatal("the first page did not move down")
	}
	if !d.Delete() || d.Len() != 2 || d.Current() != p[2] {
		t.Fatal("the page was not deleted")
	}
	for d.Undo() {
	}
	if d.Len() != 0 {
		t.Fatal("not everything was undone")
	}
	for d.Redo() {
	}
	if d.Len() != 2 || d.Pages()[0] != p[1] || d.Pages()[1] != p[2] {
		t.Fatal("not everything was done again")
	}
}

func TestPNG(t *testing.T) {
	sheet := demo.Letter("A letter", 2, 3, 100, 11)
	for _, mode := range scan.Modes {
		data, err := scan.NewScan(sheet, 100, mode).PNG()
		if err != nil {
			t.Fatal(err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(mode, err)
		}
		if img.Bounds().Dx() != 200 || img.Bounds().Dy() != 300 {
			t.Errorf("%s: %v", mode, img.Bounds())
		}
		if i := bytes.Index(data, []byte("pHYs")); i < 0 || binary.BigEndian.Uint32(data[i+4:]) != 3937 {
			t.Errorf("%s: no resolution", mode)
		}
		if depth := data[24]; mode == scan.ModeBW && depth != 1 {
			t.Errorf("black and white has %d bits", depth)
		}
	}
}

func TestPDF(t *testing.T) {
	sheet := demo.Letter("A letter", 210/25.4, 297/25.4, 150, 11)
	var pages []*scan.Page
	for _, mode := range scan.Modes {
		pages = append(pages, scan.NewScan(sheet, 150, mode))
	}
	data, err := scan.PDF(pages, time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	// The table at the end must tell where the objects are.
	start := bytes.LastIndex(data, []byte("xref\n0 "))
	for i, line := range strings.Split(string(data[start:]), "\n")[3:15] {
		var at int
		for _, c := range line[:10] {
			at = at*10 + int(c-'0')
		}
		if want := []byte(" 0 obj"); !bytes.Contains(data[at:at+10], want) {
			t.Fatalf("object %d is not at %d", i+1, at)
		}
	}
	if _, err := exec.LookPath("pdfimages"); err != nil {
		t.Skip("no pdfimages to read the file with")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "a.pdf")
	os.WriteFile(file, data, 0o600)
	info, err := exec.Command("pdfinfo", file).CombinedOutput()
	if err != nil || !strings.Contains(string(info), "Pages:           3") || !strings.Contains(string(info), "(A4)") {
		t.Fatalf("%v\n%s", err, info)
	}
	if msg, err := exec.Command("pdfimages", "-png", file, filepath.Join(dir, "p")).CombinedOutput(); err != nil || len(msg) > 0 {
		t.Fatalf("%v\n%s", err, msg)
	}
	for i, p := range pages {
		raw, err := os.ReadFile(filepath.Join(dir, "p-00"+string(rune('0'+i))+".png"))
		if err != nil {
			t.Fatal(err)
		}
		got, err := scan.Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		a, b := got.Gray(), p.Bits().Gray()
		if a.W != b.W || a.H != b.H {
			t.Fatalf("page %d is %d x %d", i, a.W, a.H)
		}
		sum := 0
		for k := range a.Pix {
			sum += max(int(a.Pix[k]), int(b.Pix[k])) - min(int(a.Pix[k]), int(b.Pix[k]))
		}
		mean := float64(sum) / float64(len(a.Pix))
		if mean > 3 || p.Mode == scan.ModeBW && sum != 0 {
			t.Errorf("page %d differs by %.2f", i, mean)
		}
	}
}

// bmp makes a BMP file, with the rows from the bottom up.
func bmp(w, h, headerH, depth int, palette []byte, rows []byte) []byte {
	le := binary.LittleEndian
	b := make([]byte, 54)
	copy(b, "BM")
	le.PutUint32(b[10:], uint32(54+len(palette)))
	le.PutUint32(b[14:], 40)
	le.PutUint32(b[18:], uint32(w))
	le.PutUint32(b[22:], uint32(int32(headerH)))
	le.PutUint16(b[26:], 1)
	le.PutUint16(b[28:], uint16(depth))
	le.PutUint32(b[38:], 11811)
	return append(append(b, palette...), rows...)
}

func TestDecodeBMP(t *testing.T) {
	gray := make([]byte, 1024)
	for i := range 256 {
		gray[i*4], gray[i*4+1], gray[i*4+2] = byte(i), byte(i), byte(i)
	}
	color := []byte{3, 2, 1, 6, 5, 4, 0, 0, 9, 8, 7, 12, 11, 10, 0, 0}
	for _, c := range []struct {
		name string
		data []byte
		n    int
		want []byte
	}{
		{"24 bits", bmp(2, 2, 2, 24, nil, color), 3, []byte{7, 8, 9, 10, 11, 12, 1, 2, 3, 4, 5, 6}},
		{"top down", bmp(2, 2, -2, 24, nil, color), 3, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12}},
		{"height unknown", bmp(2, 2, 0, 24, nil, color), 3, []byte{7, 8, 9, 10, 11, 12, 1, 2, 3, 4, 5, 6}},
		{"height too large", bmp(2, 2, 99, 24, nil, color), 3, []byte{7, 8, 9, 10, 11, 12, 1, 2, 3, 4, 5, 6}},
		{"grey", bmp(3, 1, 1, 8, gray, []byte{10, 20, 30, 0}), 1, []byte{10, 20, 30}},
		{"one bit", bmp(10, 1, 1, 1, []byte{0, 0, 0, 0, 255, 255, 255, 0}, []byte{0b10110000, 0b01000000, 0, 0}), 1,
			[]byte{255, 0, 255, 255, 0, 0, 0, 0, 0, 255}},
	} {
		b, dpi, err := scan.DecodeBMP(c.data)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if b.N != c.n || !bytes.Equal(b.Pix, c.want) || dpi != 300 {
			t.Errorf("%s: %d dpi, %+v", c.name, dpi, b)
		}
	}
	good := bmp(2, 2, 2, 24, nil, color)
	for i := range good { // a file that is cut off is an error or less, not a crash
		scan.DecodeBMP(good[:i])
	}
	// What goes to the clipboard is a BMP file without its first header.
	b, _, _ := scan.DecodeBMP(good)
	file := append(append([]byte("BM"), 0, 0, 0, 0, 0, 0, 0, 0, 54, 0, 0, 0), b.DIB(300)...)
	if again, dpi, err := scan.DecodeBMP(file); err != nil || dpi != 300 || !bytes.Equal(again.Pix, b.Pix) {
		t.Errorf("from the clipboard: %v %d %+v", err, dpi, again)
	}
}

// TestUprightPhoto decodes a JPEG file that was taken with the camera on its
// side.
func TestUprightPhoto(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 64, 32))
	for y := range 32 { // white at the left
		for x := range 16 {
			img.Pix[y*64+x] = 255
		}
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, nil)
	exif := []byte("Exif\x00\x00II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	app := append([]byte{0xFF, 0xE1, 0, byte(len(exif) + 2)}, exif...)
	data := append(append([]byte{0xFF, 0xD8}, app...), buf.Bytes()[2:]...)
	b, err := scan.Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	if b.W != 32 || b.H != 64 || b.Pix[0] < 200 || b.Pix[len(b.Pix)-1] > 50 {
		t.Errorf("%d x %d, %d at the top and %d at the bottom", b.W, b.H, b.Pix[0], b.Pix[len(b.Pix)-1])
	}
}

// TestWatcher holds a sheet in front of a webcam.
func TestWatcher(t *testing.T) {
	const w, h = 1280, 720
	a4, _ := scan.PaperOf("a4")
	sheet := demo.Letter("A letter", a4.W, a4.H, 200, 11)
	place := func(dx, dy float64) scan.Quad {
		q := scan.Quad{{X: 452, Y: 46}, {X: 846, Y: 58}, {X: 886, Y: 672}, {X: 396, Y: 654}}
		for i := range q {
			q[i].X, q[i].Y = q[i].X+dx, q[i].Y+dy
		}
		return q
	}
	watch := scan.Watcher{Auto: true}
	now := time.Unix(1000, 0)
	var seed uint64
	// look shows a number of pictures and returns what was taken.
	look := func(n int, at func(i int) scan.Quad) (taken []scan.Sight) {
		for i := range n {
			seed++
			now = now.Add(66 * time.Millisecond)
			if s := watch.Look(demo.Scene(sheet, w, h, at(i), 6, seed), now); s.Picture != nil {
				taken = append(taken, s)
			}
		}
		return taken
	}
	if got := look(12, func(i int) scan.Quad { return place(float64(i*25)-300, 0) }); len(got) != 0 {
		t.Fatal("a picture of paper that moves")
	}
	// A hand that is as still as a hand is.
	shake := func(i int) scan.Quad { return place(1.3*math.Sin(float64(i)*0.9), 1.1*math.Cos(float64(i)*0.7)) }
	got := look(60, shake)
	if len(got) != 1 {
		t.Fatalf("%d pictures of one sheet", len(got))
	}
	if more := look(10, func(int) scan.Quad { return place(5000, 0) }); len(more) != 0 {
		t.Fatal("a picture without paper")
	}
	if more := look(45, shake); len(more) != 1 {
		t.Fatalf("%d pictures of the next sheet", len(more))
	}

	merged, quad, found := got[0].Picture()
	if !found || merged.W != 2*w {
		t.Fatalf("found %v, %d wide", found, merged.W)
	}
	// The sheet as it is, next to one picture of the webcam and the merged
	// one: the merged one must be much nearer to it.
	wrong := func(p *scan.Page) float64 {
		b, want := p.Bits().Gray(), sheet.RGBA(p.Bits().W, p.Bits().H)
		// A sheet that is found a pixel further is as good: the least of some
		// places, in the middle of the page.
		best := math.Inf(1)
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				sum, n := 0.0, 0
				for y := b.H / 3; y < b.H/2; y++ {
					for x := b.W / 3; x < b.W/2; x++ {
						d := float64(b.Pix[(y+dy)*b.W+x+dx]) - float64(want.Pix[(y*b.W+x)*4])
						sum, n = sum+d*d, n+1
					}
				}
				best = min(best, math.Sqrt(sum/float64(n)))
			}
		}
		return best
	}
	single := demo.Scene(sheet, w, h, place(0, 0), 6, 99)
	one := wrong(scan.NewPicture(single, place(0, 0), true, 150, scan.ModeGray, "a4"))
	many := wrong(scan.NewPicture(merged, quad, true, 150, scan.ModeGray, "a4"))
	t.Logf("off by %.1f in one picture, by %.1f in the merged one", one, many)
	if many > 0.92*one { // what a webcam cannot see at all counts for most of it
		t.Errorf("merged it is off by %.1f, one picture by %.1f", many, one)
	}
	if dir := os.Getenv("SCAN4WIN_OUT"); dir != "" {
		for name, p := range map[string]*scan.Page{
			"one":    scan.NewPicture(single, place(0, 0), true, 150, scan.ModeGray, "a4"),
			"merged": scan.NewPicture(merged, quad, true, 150, scan.ModeGray, "a4"),
			"bw":     scan.NewPicture(merged, quad, true, 150, scan.ModeBW, ""),
		} {
			data, _ := p.PNG()
			os.WriteFile(filepath.Join(dir, name+".png"), data, 0o600)
		}
	}
}

// TestForce takes a picture without paper in it.
func TestForce(t *testing.T) {
	var watch scan.Watcher
	b := scan.NewBitmap(320, 240, 3)
	now := time.Unix(1000, 0)
	look := func() (n int) {
		for range 40 {
			now = now.Add(66 * time.Millisecond)
			if s := watch.Look(b, now); s.Picture != nil {
				n++
				if pic, _, found := s.Picture(); found || pic.W != 320 {
					t.Errorf("found %v, %d wide", found, pic.W)
				}
			}
		}
		return n
	}
	if look() != 0 {
		t.Error("a picture that was not asked for")
	}
	watch.Force(now)
	if n := look(); n != 1 {
		t.Errorf("%d pictures", n)
	}
}

func BenchmarkDetect(b *testing.B) {
	photo := demo.Scene(demo.Letter("A letter", 8.27, 11.69, 150, 11), 1920, 1080, scan.Quad{{X: 652, Y: 46}, {X: 1246, Y: 58}, {X: 1286, Y: 972}, {X: 596, Y: 954}}, 4, 1)
	for b.Loop() {
		scan.Detect(photo)
	}
}
