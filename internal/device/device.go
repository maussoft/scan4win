// Package device is what scan4win asks of scanners and webcams. WIA scanners
// are in package wia, webcams in package webcam and made-up ones, for
// screenshots and tests, in package demo.
package device

import (
	"context"
	"errors"

	"github.com/mevdschee/scan4win/internal/scan"
)

// Device is a scanner or a webcam.
type Device struct {
	ID, Name string
	Camera   bool
}

// Where the paper is that a scanner scans.
const (
	SourceGlass  = "glass"
	SourceFeeder = "feeder"
	SourceDuplex = "duplex" // the feeder, both sides
)

// Sources lists them, in the order of the menu.
var Sources = []string{SourceGlass, SourceFeeder, SourceDuplex}

// Settings is how to scan.
type Settings struct {
	Source string
	DPI    int
	Mode   scan.Mode
	W, H   float64 // the size of the paper in inches, 0 for all of the glass
}

// Errors that the user can do something about, or asked for.
var (
	ErrCancelled = errors.New("The scan was cancelled.")
	ErrNoFeeder  = errors.New("This scanner has no document feeder. Choose the glass as source.")
	ErrNoPaper   = errors.New("There is no paper in the document feeder.")
	ErrGone      = errors.New("The device is not there any more. Is it on, and connected?")
)

// Events is what is told while a scan runs. The calls come from the goroutine
// that scans.
type Events struct {
	Page     func(b *scan.Bitmap, dpi int) // a page is done
	Progress func(percent int)             // of the page that is being scanned
}

// System finds and uses the devices of a computer. The calls take long and are
// made from a goroutine.
type System interface {
	List() ([]Device, error)
	Scan(ctx context.Context, id string, s Settings, on Events) error
	// Watch gives the pictures of a webcam until ctx is done. Every picture
	// is a new one, which is for the receiver to keep.
	Watch(ctx context.Context, id string, picture func(*scan.Bitmap)) error
}
