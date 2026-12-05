// Package com is the small part of COM that the scanners and the webcams need:
// interface pointers with calls by place in the vtable, and BSTR.
package com

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	oleaut32 = windows.NewLazySystemDLL("oleaut32.dll")

	procCoCreateInstance = ole32.NewProc("CoCreateInstance")
	procSysAllocString   = oleaut32.NewProc("SysAllocString")
	procSysFreeString    = oleaut32.NewProc("SysFreeString")
)

// Error is a failed HRESULT.
type Error uint32

func (e Error) Error() string {
	// Windows has a text for most of them.
	return fmt.Sprintf("%v (0x%08X)", syscall.Errno(e), uint32(e))
}

// Check makes an error of what a call returned, nil when it went well.
func Check(r uintptr) error {
	if int32(r) < 0 {
		return Error(uint32(r))
	}
	return nil
}

// Object is a COM object, seen through one of its interfaces. The memory is of
// the object and not of Go.
type Object struct{ vtbl *[64]uintptr }

// Call calls the method in a slot of the vtable. An address in the arguments
// is written as uintptr(unsafe.Pointer(&x)) in the call, which keeps x in its
// place until the call is done.
//
//go:uintptrescapes
func (o *Object) Call(slot int, args ...uintptr) error {
	_, err := o.Result(slot, args...)
	return err
}

// Result is Call for a method that has more than one way to go well.
//
//go:uintptrescapes
func (o *Object) Result(slot int, args ...uintptr) (uint32, error) {
	all := make([]uintptr, 1, 10)
	all[0] = uintptr(unsafe.Pointer(o))
	all = append(all, args...)
	r, _, _ := syscall.SyscallN(o.vtbl[slot], all...)
	return uint32(r), Check(r)
}

// Query asks for another interface of the object.
func (o *Object) Query(iid *windows.GUID) (*Object, error) {
	var out *Object
	err := o.Call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	if err == nil && out == nil {
		err = Error(0x80004002) // E_NOINTERFACE
	}
	return out, err
}

// AddRef adds a reference to the object.
func (o *Object) AddRef() { syscall.SyscallN(o.vtbl[1], uintptr(unsafe.Pointer(o))) }

// Release gives a reference up. It accepts nil.
func (o *Object) Release() {
	if o != nil {
		syscall.SyscallN(o.vtbl[2], uintptr(unsafe.Pointer(o)))
	}
}

// Create makes an object of a class, in this process or in a service.
func Create(clsid, iid *windows.GUID, context uint32) (*Object, error) {
	var out *Object
	r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0, uintptr(context),
		uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
	return out, Check(r)
}

// Enter gives a goroutine a thread of its own, with COM on it, until the
// returned function is called.
func Enter(model uint32) func() {
	runtime.LockOSThread()
	err := windows.CoInitializeEx(0, model)
	return func() {
		// S_FALSE, which is an error here, asks for CoUninitialize too.
		if err == nil || err == syscall.Errno(1) {
			windows.CoUninitialize()
		}
		runtime.UnlockOSThread()
	}
}

// BSTR makes a string of COM, which is freed with FreeBSTR.
func BSTR(s string) uintptr {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return 0
	}
	b, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(p)))
	return b
}

func FreeBSTR(b uintptr) { procSysFreeString.Call(b) }
