//go:build windows

package ui

import (
	"errors"
	"unsafe"

	"github.com/rodrigocfd/windigo/win"
)

const (
	cfDIB        = 8
	gmemMoveable = 0x0002
)

// copyDIB puts a picture on the clipboard, as a bitmap that every
// program pastes (CF_DIB).
func copyDIB(owner win.HWND, dib []byte) error {
	mem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(dib)))
	if mem == 0 {
		return errors.New("There is not enough memory.")
	}
	p, _, _ := procGlobalLock.Call(mem)
	if p == 0 {
		procGlobalFree.Call(mem)
		return errors.New("There is not enough memory.")
	}
	copy(unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), len(dib)), dib)
	procGlobalUnlock.Call(mem)

	if ok, _, _ := procOpenClipboard.Call(uintptr(owner)); ok == 0 {
		procGlobalFree.Call(mem)
		return errors.New("The clipboard is in use by another program.")
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	// The clipboard owns the memory from here on, unless it refuses it.
	if h, _, _ := procSetClipboardData.Call(cfDIB, mem); h == 0 {
		procGlobalFree.Call(mem)
		return errors.New("The clipboard did not take the picture.")
	}
	return nil
}
