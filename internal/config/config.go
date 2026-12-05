// Package config keeps the settings of scan4win in
// %APPDATA%\scan4win\settings.json.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"

	"github.com/mevdschee/scan4win/internal/device"
	"github.com/mevdschee/scan4win/internal/scan"
)

// Resolutions lists the dots per inch, in the order of the menu.
var Resolutions = []int{100, 150, 200, 300, 600}

// Formats of a file that is saved.
const (
	FormatPDF = "pdf"
	FormatPNG = "png"
)

// Settings is everything that is remembered between runs.
type Settings struct {
	Device string    `json:"device"` // the id of the scanner or webcam
	Source string    `json:"source"` // of a scanner: the glass or the feeder
	DPI    int       `json:"dpi"`
	Mode   scan.Mode `json:"mode"`
	Paper  string    `json:"paper"` // the id of a size, "" to guess it
	Auto   bool      `json:"auto"`  // a webcam takes pictures by itself

	SaveDir   string `json:"saveDir"`   // the folder of the last file that was saved
	ImportDir string `json:"importDir"` // and of the last one that was imported
	Format    string `json:"format"`    // the format of the last file

	// Where the window was, when W is not 0.
	X         int  `json:"x"`
	Y         int  `json:"y"`
	W         int  `json:"w"`
	H         int  `json:"h"`
	Maximized bool `json:"maximized"`
}

// Default returns the settings of a first run.
func Default() *Settings {
	return &Settings{Source: device.SourceGlass, DPI: 150, Mode: scan.ModeColor, Auto: true, Format: FormatPDF}
}

// Dir returns the folder of the settings file.
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "scan4win"), nil
}

// Load reads the settings; without a readable file it returns the defaults.
func Load(dir string) *Settings {
	s := Default()
	data, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		return s
	}
	if json.Unmarshal(data, s) != nil {
		return Default()
	}
	s.Check()
	return s
}

// Check replaces values that make no sense by the defaults.
func (s *Settings) Check() {
	d := Default()
	if !slices.Contains(device.Sources, s.Source) {
		s.Source = d.Source
	}
	if !slices.Contains(Resolutions, s.DPI) {
		s.DPI = d.DPI
	}
	if !slices.Contains(scan.Modes, s.Mode) {
		s.Mode = d.Mode
	}
	if _, ok := scan.PaperOf(s.Paper); !ok {
		s.Paper = d.Paper
	}
	if s.Format != FormatPDF && s.Format != FormatPNG {
		s.Format = d.Format
	}
	if s.W < 0 || s.H <= 0 {
		s.W, s.H = 0, 0
	}
}

// Save writes the settings.
func (s *Settings) Save(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(dir, "settings.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(dir, "settings.json"))
}
