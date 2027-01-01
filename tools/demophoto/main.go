// Command demophoto draws the photo that screenshot.sh shows: a letter on a
// table of wood, taken at an angle, of 12 megapixels as a phone makes them.
//
// Run from the repository root:
//
//	go run ./tools/demophoto photo.jpg
package main

import (
	"image/jpeg"
	"log"
	"os"

	"github.com/maussoft/scan4win/internal/demo"
	"github.com/maussoft/scan4win/internal/scan"
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: demophoto photo.jpg")
	}
	const w, h = 3000, 4000
	paper, _ := scan.PaperOf("a4")
	sheet := demo.Letter("Invitation", paper.W, paper.H, 300, 10)
	// Where the corners of the sheet are on the photo.
	corners := scan.Quad{{X: 384, Y: 368}, {X: 2854, Y: 256}, {X: 2451, Y: 3390}, {X: 694, Y: 3039}}
	// Without noise, which would make the PNG file of the screenshot large.
	photo := demo.Scene(sheet, w, h, corners, 0, 1)
	f, err := os.Create(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	if err := jpeg.Encode(f, photo.RGBA(w, h), &jpeg.Options{Quality: 92}); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}
