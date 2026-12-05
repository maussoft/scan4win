package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mevdschee/scan4win/internal/device"
	"github.com/mevdschee/scan4win/internal/scan"
)

func TestSaveAndLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "sub")
	if got := Load(dir); *got != *Default() || got.DPI != 150 {
		t.Fatalf("without a file: %+v", got)
	}
	s := &Settings{Device: "x", Source: device.SourceDuplex, DPI: 300, Mode: scan.ModeBW, Paper: "letter",
		SaveDir: `C:\a`, ImportDir: `C:\b`, Format: FormatPNG, X: -20, Y: 5, W: 800, H: 600, Maximized: true}
	if err := s.Save(dir); err != nil {
		t.Fatal(err)
	}
	if got := Load(dir); *got != *s {
		t.Fatalf("got %+v, want %+v", got, s)
	}
	for _, broken := range []string{"{broken", `{"source":"moon","dpi":7,"mode":"loud","paper":"b52","format":"gif","w":-3}`} {
		os.WriteFile(filepath.Join(dir, "settings.json"), []byte(broken), 0o600)
		if got := Load(dir); *got != *Default() {
			t.Fatalf("with %s: %+v", broken, got)
		}
	}
}
