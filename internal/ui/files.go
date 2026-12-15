//go:build windows

package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/maussoft/scan4win/internal/config"
	"github.com/maussoft/scan4win/internal/diag"
	"github.com/maussoft/scan4win/internal/scan"
	"github.com/rodrigocfd/windigo/co"
	"github.com/rodrigocfd/windigo/win"
	"github.com/rodrigocfd/windigo/x/cosh"
	"github.com/rodrigocfd/windigo/x/winsh"
	"golang.org/x/sys/windows"
)

// The kinds of files in the Save dialog, in its order.
var fileTypes = []struct{ format, name, spec string }{
	{config.FormatPDF, "PDF document, all pages (*.pdf)", "*.pdf"},
	{config.FormatPNG, "PNG picture, a file for every page (*.png)", "*.png"},
}

var importTypes = []winsh.COMDLG_FILTERSPEC{
	{Name: "Pictures (*.jpg;*.jpeg;*.png)", Spec: "*.jpg;*.jpeg;*.jfif;*.png"},
	{Name: "All files (*.*)", Spec: "*.*"},
}

// confirmSave asks what to do with a document that is not saved. It returns
// false when the user cancels, or when saving fails.
func (a *App) confirmSave() bool {
	if !a.dirty || a.doc.Len() == 0 {
		return true
	}
	question := "Do you want to save the document?"
	if a.path != "" {
		question = "Do you want to save changes to " + filepath.Base(a.path) + "?"
	}
	const idSave, idDont = 100, 101
	ret, err := win.TaskDialogIndirect(&win.TASKDIALOGCONFIG{
		HwndParent:      a.wnd.Hwnd(),
		Flags:           co.TDF_ALLOW_DIALOG_CANCELLATION | co.TDF_POSITION_RELATIVE_TO_WINDOW,
		WindowTitle:     appName,
		MainInstruction: question,
		Buttons: []win.TASKDIALOG_BUTTON{
			{Id: idSave, Text: "&Save"},
			{Id: idDont, Text: "Do&n't Save"},
			{Id: co.ID_CANCEL, Text: "Cancel"},
		},
		DefaultButtonId: idSave,
	})
	if err != nil { // no task dialogs: the plain question
		ret, _ = a.wnd.Hwnd().MessageBox(question, appName, co.MB_YESNOCANCEL|co.MB_ICONEXCLAMATION)
		switch ret {
		case co.ID_YES:
			ret = idSave
		case co.ID_NO:
			ret = idDont
		}
	}
	switch ret {
	case idSave:
		return a.save(false)
	case idDont:
		return true
	}
	return false
}

// save saves the document in its file, or asks for one.
func (a *App) save(as bool) bool {
	if a.doc.Len() == 0 {
		return false
	}
	path := a.path
	if path == "" || as {
		name, format := path, formatOf(path)
		if path == "" {
			name = filepath.Join(a.cfg.SaveDir, "Scan "+time.Now().Format("2006-01-02"))
			format = a.cfg.Format
		}
		var ok bool
		if path, ok = saveDialog(a.wnd.Hwnd(), name, format); !ok {
			return false
		}
	}
	return a.write(path, path == a.path && a.saved == a.doc.Len())
}

// formatOf returns the format that goes with the name of a file.
func formatOf(path string) string {
	if strings.EqualFold(filepath.Ext(path), ".png") {
		return config.FormatPNG
	}
	return config.FormatPDF
}

// pngNames are the files for the pages: the name that was given, or that name
// with a number when there are more.
func pngNames(path string, pages int) []string {
	if pages == 1 {
		return []string{path}
	}
	ext := filepath.Ext(path)
	digits := max(len(fmt.Sprint(pages)), 2)
	var names []string
	for i := range pages {
		names = append(names, fmt.Sprintf("%s-%0*d%s", strings.TrimSuffix(path, ext), digits, i+1, ext))
	}
	return names
}

// write saves the document. Again tells that it was saved under this name
// before, with as many pages.
func (a *App) write(path string, again bool) bool {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	pages := a.doc.Pages()
	format := formatOf(path)
	names := []string{path}
	if format == config.FormatPNG {
		names = pngNames(path, len(pages))
		// The dialog asked only about the name without a number.
		if len(names) > 1 && !again {
			there := 0
			for _, name := range names {
				if _, err := os.Stat(name); err == nil {
					there++
				}
			}
			if there > 0 {
				ret, _ := a.wnd.Hwnd().MessageBox(fmt.Sprintf("%d of the files %s to %s exist. Do you want to replace them?",
					there, filepath.Base(names[0]), filepath.Base(names[len(names)-1])), appName, co.MB_YESNO|co.MB_ICONEXCLAMATION)
				if ret != co.ID_YES {
					return false
				}
			}
		}
	}
	logged := diag.File("save", path)
	restore := waitCursor()
	var err error
	if format == config.FormatPNG {
		for i, p := range pages {
			var data []byte
			if data, err = p.PNG(); err == nil {
				err = writeFile(names[i], data)
			}
			if err != nil {
				break
			}
		}
	} else {
		var data []byte
		if data, err = scan.PDF(pages, time.Now()); err == nil {
			err = writeFile(path, data)
		}
	}
	restore()
	logged(err)
	if err != nil {
		a.warn("Cannot save "+path+".", err)
		return false
	}
	// The webcam can have added a page while a question was asked.
	a.path, a.saved, a.dirty = path, len(pages), !slices.Equal(pages, a.doc.Pages())
	a.cfg.SaveDir, a.cfg.Format = filepath.Dir(path), format
	a.keepSettings()
	a.update()
	return true
}

// writeFile writes a file. The data goes to a temporary file next to it first,
// which then replaces it. So a file that exists is not lost when writing fails.
func writeFile(path string, data []byte) error {
	tmp := path + ".scan4win.tmp"
	err := os.WriteFile(tmp, data, 0o644)
	if err == nil {
		err = replaceFile(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

// reason tells why something failed, without the name of the file.
func reason(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}
	return err.Error()
}

// replaceFile moves tmp over path.
func replaceFile(tmp, path string) error {
	t, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(t, p, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return &os.PathError{Op: "write", Path: path, Err: err}
	}
	return nil
}

// startIn opens a dialog in a folder.
func startIn(rel *win.OleReleaser, dlg *winsh.IFileDialog, dir string) {
	if dir == "" || dir == "." {
		return
	}
	var folder *winsh.IShellItem
	if winsh.SHCreateItemFromParsingName(rel, dir, &folder) == nil {
		dlg.SetFolder(folder)
	}
}

// saveDialog asks for a file, with the name and the folder of current and the
// kind of file of a format.
func saveDialog(owner win.HWND, current, format string) (string, bool) {
	rel := win.NewOleReleaser()
	defer rel.Release()
	var dlg *winsh.IFileSaveDialog
	if err := win.CoCreateInstance(rel, &cosh.CLSID_FileSaveDialog, nil, co.CLSCTX_INPROC_SERVER, &dlg); err != nil {
		return "", false
	}
	opts, _ := dlg.GetOptions()
	dlg.SetOptions(opts | cosh.FOS_FORCEFILESYSTEM | cosh.FOS_OVERWRITEPROMPT)
	var specs []winsh.COMDLG_FILTERSPEC
	index := 1
	for i, t := range fileTypes {
		specs = append(specs, winsh.COMDLG_FILTERSPEC{Name: t.name, Spec: t.spec})
		if t.format == format {
			index = i + 1
		}
	}
	dlg.SetFileTypes(specs)
	dlg.SetFileTypeIndex(index)
	// The dialog adds the ending of the kind of file that is chosen.
	dlg.SetDefaultExtension(fileTypes[index-1].format)
	name := filepath.Base(current)
	if ext := filepath.Ext(name); strings.EqualFold(ext, ".pdf") || strings.EqualFold(ext, ".png") {
		name = strings.TrimSuffix(name, ext)
	}
	dlg.SetFileName(name)
	startIn(rel, &dlg.IFileDialog, filepath.Dir(current))
	if ok, _ := dlg.Show(owner); !ok {
		return "", false
	}
	item, err := dlg.GetResult(rel)
	if err != nil {
		return "", false
	}
	path, err := item.GetDisplayName(cosh.SIGDN_FILESYSPATH)
	return path, err == nil && path != ""
}

// importDialog asks for pictures and adds them.
func (a *App) importDialog() {
	a.importFiles(openDialog(a.wnd.Hwnd(), a.cfg.ImportDir))
}

func openDialog(owner win.HWND, dir string) []string {
	rel := win.NewOleReleaser()
	defer rel.Release()
	var dlg *winsh.IFileOpenDialog
	if err := win.CoCreateInstance(rel, &cosh.CLSID_FileOpenDialog, nil, co.CLSCTX_INPROC_SERVER, &dlg); err != nil {
		return nil
	}
	opts, _ := dlg.GetOptions()
	dlg.SetOptions(opts | cosh.FOS_FORCEFILESYSTEM | cosh.FOS_FILEMUSTEXIST | cosh.FOS_ALLOWMULTISELECT)
	dlg.SetFileTypes(importTypes)
	startIn(rel, &dlg.IFileDialog, dir)
	if ok, _ := dlg.Show(owner); !ok {
		return nil
	}
	items, err := dlg.GetResults(rel)
	if err != nil {
		return nil
	}
	paths, err := items.EnumDisplayNames(cosh.SIGDN_FILESYSPATH)
	if err != nil {
		return nil
	}
	return paths
}
