// Command scan4win scans paper with a scanner or a webcam, or takes it out of
// photos, and saves it as a PDF or PNG file.
package main

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/maussoft/scan4win/internal/diag"
	"github.com/maussoft/scan4win/internal/ui"
	"github.com/maussoft/scan4win/internal/update"
	"github.com/rodrigocfd/windigo/co"
	wui "github.com/rodrigocfd/windigo/ui"
	"github.com/rodrigocfd/windigo/win"
)

// version is set at build time by release.sh (-ldflags -X main.version=...).
var version = "dev"

func main() {
	runtime.LockOSThread() // the Win32 GUI is single-threaded
	diag.Start("scan4win", version, update.Verify)

	defer func() {
		if r := recover(); r != nil {
			diag.Crash(r, debug.Stack())
			wui.MsgError(nil, "scan4win", "scan4win crashed", fmt.Sprintf("%v\n\n%s", r, debug.Stack()))
			os.Exit(2)
		}
	}()

	// COM is needed for the file dialogs.
	win.CoInitializeEx(co.COINIT_APARTMENTTHREADED | co.COINIT_DISABLE_OLE1DDE)
	defer win.CoUninitialize()

	diag.Exit(ui.Run(version, parseArgs(os.Args[1:])))
}

// parseArgs reads the command line: pictures to import, and "--demo" for a
// scanner and a webcam that are made up, for screenshots of scan4win itself.
func parseArgs(args []string) (opts ui.Options) {
	for _, arg := range args {
		if strings.EqualFold(arg, "--demo") || strings.EqualFold(arg, "/demo") {
			opts.Demo = true
		} else {
			opts.Files = append(opts.Files, arg)
		}
	}
	return opts
}
