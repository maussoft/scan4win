// Command testset measures the search for the paper on photos of which it is
// known where the paper is. The photos are not in this repository. They are
// in the folder testset, which git leaves alone: a list is testset/name.tsv,
// and its pictures are in testset/name/.
//
//	go run ./tools/testset                  measure all pictures
//	go run ./tools/testset -only own        those of one list
//	go run ./tools/testset -show out/       and draw what was found
//	go run ./tools/testset -only own -guess >>testset/own.tsv
//	                                        list the pictures that were added
//	go run ./tools/testset -fetch           get the pictures that a list names
//
// A line of a list has the file, a kind, and the corners of the paper in
// pixels: top left, top right, bottom right and bottom left, x and y of each,
// with tabs between them. A line without corners is a picture without paper.
// After the corners can come where the picture is fetched from.
//
// Every picture gets a number from 0 to 1: how much of what was found and of
// where the paper is, is in both (the Jaccard index, as SmartDoc counts it).
// When nothing is found the picture is kept whole, and that is compared. A
// picture without paper gets 1 when nothing is found in it, and 0 otherwise.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/maussoft/scan4win/internal/scan"
)

// picture is a line of a list: a file and the corners of the paper on it.
type picture struct {
	list, file, kind string
	quad             scan.Quad
	none             bool   // there is no paper to find
	from             string // where the picture can be fetched

	found bool
	got   scan.Quad
	score float64
	took  time.Duration
}

func main() {
	dir := flag.String("dir", "testset", "where the pictures are")
	only := flag.String("only", "", "the list to measure, as smartdoc or web")
	kind := flag.String("kind", "", "the kind of picture to measure")
	show := flag.String("show", "", "a folder to draw the pictures in with what was found")
	below := flag.Float64("below", 0.9, "draw the pictures with a score below this")
	list := flag.Bool("list", false, "print a line for every picture")
	guess := flag.Bool("guess", false, "print lines for the pictures that are not in the list, with the corners that are found")
	get := flag.Bool("fetch", false, "get the pictures of the lists that are not there yet")
	flag.Parse()
	if *get || *guess {
		err := error(nil)
		if *guess {
			err = guessNew(*dir, *only)
		} else {
			err = fetch(*dir, *only)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	var all []*picture
	for _, name := range lists(*dir, *only) {
		p, err := read(*dir, name, false)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			continue
		}
		for _, one := range p {
			if *kind == "" || strings.HasPrefix(one.kind, *kind) {
				all = append(all, one)
			}
		}
	}
	if len(all) == 0 {
		fmt.Fprintln(os.Stderr, "no pictures: put a list and its pictures in "+*dir)
		os.Exit(1)
	}

	var wg sync.WaitGroup
	next := make(chan *picture)
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for p := range next {
				if err := measure(*dir, p, *show, *below); err != nil {
					fmt.Fprintln(os.Stderr, p.file+":", err)
				}
			}
		})
	}
	for _, p := range all {
		next <- p
	}
	close(next)
	wg.Wait()

	if *list {
		for _, p := range all {
			fmt.Printf("%.3f\t%v\t%s\t%s\n", p.score, p.found, p.kind, p.file)
		}
	}
	groups := map[string][]*picture{}
	var names []string
	for _, p := range all {
		for _, g := range []string{p.list, p.list + " " + p.kind} {
			if groups[g] == nil {
				names = append(names, g)
			}
			groups[g] = append(groups[g], p)
		}
	}
	sort.Strings(names)
	fmt.Printf("%-28s %5s %6s %6s %6s %6s %6s %5s\n", "", "n", "mean", "found", ">=.90", ">=.95", "worst", "ms")
	for _, g := range names {
		report(g, groups[g])
	}
}

// lists gives the names of the lists: every file that ends in .tsv, or only
// the one that is asked for.
func lists(dir, only string) []string {
	if only != "" {
		return []string{only}
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.tsv"))
	var names []string
	for _, f := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".tsv"))
	}
	return names
}

// guessNew prints a line for every picture in the folder of a list that is
// not in the list, with the corners that are found: to check by eye, and to
// set right by hand where they are wrong.
func guessNew(dir, name string) error {
	if name == "" {
		return fmt.Errorf("-guess needs the list, as -only own")
	}
	known := map[string]bool{}
	if all, err := read(dir, name, true); err == nil {
		for _, p := range all {
			known[p.file] = true
		}
	}
	return filepath.WalkDir(filepath.Join(dir, name), func(file string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, file)
		switch strings.ToLower(filepath.Ext(file)) {
		case ".jpg", ".jpeg", ".png":
		default:
			return nil
		}
		if known[rel] {
			return nil
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		b, err := scan.Decode(data)
		if err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		in, _ := filepath.Rel(filepath.Join(dir, name), file)
		fmt.Printf("%s\tpaper", filepath.ToSlash(in))
		if q, found := scan.Detect(b); found {
			for _, c := range q {
				fmt.Printf("\t%.1f\t%.1f", c.X, c.Y)
			}
		}
		fmt.Println()
		return nil
	})
}

// read reads a list: a file, a kind, and the eight numbers of four corners,
// with tabs between them. A line without corners is a picture without paper.
// What comes after the corners tells where the picture is from. The pictures
// that are not there are left out, unless all are asked for.
func read(dir, name string, all bool) ([]*picture, error) {
	f, err := os.Open(filepath.Join(dir, name+".tsv"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []*picture
	s := bufio.NewScanner(f)
	for s.Scan() {
		field := strings.Split(s.Text(), "\t")
		if strings.HasPrefix(field[0], "#") || len(field) < 2 {
			continue
		}
		p := &picture{list: name, file: filepath.Join(name, filepath.FromSlash(field[0])), kind: field[1]}
		if len(field) > 10 {
			p.from = field[10]
		}
		if len(field) < 10 || field[2] == "" {
			p.none = true
		} else {
			for i := range 4 {
				x, err1 := strconv.ParseFloat(field[2+2*i], 64)
				y, err2 := strconv.ParseFloat(field[3+2*i], 64)
				if err1 != nil || err2 != nil {
					return nil, fmt.Errorf("%s: %s: a corner is not a number", name, field[0])
				}
				p.quad[i] = scan.Point{X: x, Y: y}
			}
		}
		if _, err := os.Stat(filepath.Join(dir, p.file)); err != nil && !all {
			continue // not fetched
		}
		out = append(out, p)
	}
	return out, s.Err()
}

func measure(dir string, p *picture, show string, below float64) error {
	data, err := os.ReadFile(filepath.Join(dir, p.file))
	if err != nil {
		return err
	}
	b, err := scan.Decode(data)
	if err != nil {
		return err
	}
	start := time.Now()
	p.got, p.found = scan.Detect(b)
	p.took = time.Since(start)
	switch {
	case p.none:
		if !p.found {
			p.score = 1
		}
	case p.found:
		p.score = overlap(p.quad, p.got)
	default:
		// Without paper the picture is kept whole, which is right for a
		// picture that is all paper.
		w, h := float64(b.W), float64(b.H)
		p.score = overlap(p.quad, scan.Quad{{X: 0, Y: 0}, {X: w, Y: 0}, {X: w, Y: h}, {X: 0, Y: h}})
	}
	if show == "" || p.score >= below {
		return nil
	}
	name := fmt.Sprintf("%03.0f-%s.jpg", p.score*100, strings.NewReplacer("/", "_", "\\", "_", ".jpeg", "", ".jpg", "", ".png", "").Replace(p.file))
	return draw(filepath.Join(show, name), b, p)
}

// overlap is how much of two sheets is in both, as seen on the sheet itself
// and not on the photo: a corner that is far away counts as much as one that
// is near.
func overlap(want, got scan.Quad) float64 {
	back := want.Unmap()
	sheet := []scan.Point{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}}
	found := make([]scan.Point, 4)
	for i, c := range got {
		u, v := back(c)
		if math.IsNaN(u) || math.IsNaN(v) || math.Abs(u) > 50 || math.Abs(v) > 50 {
			// Past where the sheet ends for the lens: count on the photo.
			sheet, found = want[:], got[:]
			break
		}
		found[i] = scan.Point{X: u, Y: v}
	}
	if area(found) < 0 {
		found[1], found[3] = found[3], found[1]
	}
	if area(sheet) < 0 {
		sheet = []scan.Point{sheet[0], sheet[3], sheet[2], sheet[1]}
	}
	both := area(clip(found, sheet))
	return both / (area(found) + area(sheet) - both)
}

func area(p []scan.Point) float64 {
	sum := 0.0
	for i := range p {
		q := p[(i+1)%len(p)]
		sum += p[i].X*q.Y - p[i].Y*q.X
	}
	return sum / 2
}

// clip is the part of a shape that is inside another, which has no dents.
func clip(shape, by []scan.Point) []scan.Point {
	for i := range by {
		a, b := by[i], by[(i+1)%len(by)]
		side := func(p scan.Point) float64 { return (b.X-a.X)*(p.Y-a.Y) - (b.Y-a.Y)*(p.X-a.X) }
		var out []scan.Point
		for j := range shape {
			p, q := shape[j], shape[(j+1)%len(shape)]
			sp, sq := side(p), side(q)
			if sp >= 0 {
				out = append(out, p)
			}
			if sp >= 0 != (sq >= 0) {
				t := sp / (sp - sq)
				out = append(out, scan.Point{X: p.X + t*(q.X-p.X), Y: p.Y + t*(q.Y-p.Y)})
			}
		}
		shape = out
	}
	return shape
}

func report(name string, all []*picture) {
	var sum, worst float64 = 0, 1
	var found, good, best int
	var took time.Duration
	for _, p := range all {
		sum += p.score
		worst = min(worst, p.score)
		took += p.took
		if p.found {
			found++
		}
		if p.score >= 0.9 {
			good++
		}
		if p.score >= 0.95 {
			best++
		}
	}
	n := float64(len(all))
	fmt.Printf("%-28s %5d %6.4f %5.1f%% %5.1f%% %5.1f%% %6.3f %5.0f\n", name, len(all), sum/n,
		100*float64(found)/n, 100*float64(good)/n, 100*float64(best)/n, worst, float64(took.Milliseconds())/n)
}

// draw saves a small copy of a picture with where the paper is in green and
// what was found in red.
func draw(file string, b *scan.Bitmap, p *picture) error {
	s := 1200 / float64(max(b.W, b.H))
	img := b.RGBA(int(float64(b.W)*s), int(float64(b.H)*s))
	line := func(q scan.Quad, c color.RGBA) {
		for i := range q {
			a, b := q[i], q[(i+1)%4]
			n := int(math.Hypot(b.X-a.X, b.Y-a.Y)*s) + 1
			for k := range n + 1 {
				t := float64(k) / float64(n)
				x, y := int((a.X+t*(b.X-a.X))*s), int((a.Y+t*(b.Y-a.Y))*s)
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						if image.Pt(x+dx, y+dy).In(img.Rect) {
							img.SetRGBA(x+dx, y+dy, c)
						}
					}
				}
			}
		}
	}
	if !p.none {
		line(p.quad, color.RGBA{0, 220, 0, 255})
	}
	if p.found {
		line(p.got, color.RGBA{255, 0, 0, 255})
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	f, err := os.Create(file)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 80}); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
