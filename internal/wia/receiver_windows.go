package wia

import (
	"context"
	"sync"
	"unsafe"

	"github.com/mevdschee/scan4win/internal/com"
	"github.com/mevdschee/scan4win/internal/device"
	"github.com/mevdschee/scan4win/internal/scan"
	"golang.org/x/sys/windows"
)

// receiver gets the pages of a scan. It is a COM object, an
// IWiaTransferCallback, that is written in Go: the service asks it for a stream
// for every page, writes a BMP file in that and tells how far it is.
type receiver struct {
	vtbl *[5]uintptr // must be the first: it is what COM sees

	ctx   context.Context
	on    device.Events
	dpi   int
	open  *com.Object // the stream of the page that is being scanned
	pages int
	err   error
}

// transferParams is WiaTransferParams.
type transferParams struct {
	message, percent int32
	bytes            uint64
	status           int32
}

const (
	msgStatus      = 1
	msgEndOfStream = 2

	sOK          = 0
	sFalse       = 1 // stop
	eNoInterface = 0x80004002
	eOutOfMemory = 0x8007000E
	ePointer     = 0x80004003
)

// receivers keeps those that COM knows of, so that they stay in memory.
var receivers sync.Map

// The vtable is made once: Windows keeps the functions for ever.
var receiverVtbl = sync.OnceValue(func() *[5]uintptr {
	return &[5]uintptr{
		windows.NewCallback(func(r *receiver, iid *windows.GUID, out **receiver) uintptr {
			if out == nil {
				return ePointer
			}
			if iid == nil || *iid != *iidUnknown && *iid != *iidCallback {
				*out = nil
				return eNoInterface
			}
			*out = r
			return sOK
		}),
		// It lives as long as the scan does, however often it is counted.
		windows.NewCallback(func(*receiver) uintptr { return 2 }),
		windows.NewCallback(func(*receiver) uintptr { return 1 }),
		windows.NewCallback(func(r *receiver, _ uintptr, p *transferParams) uintptr { return r.told(p) }),
		windows.NewCallback(func(r *receiver, _, _, _ uintptr, out **com.Object) uintptr { return r.stream(out) }),
	}
})

// download runs the scan.
func (r *receiver) download(transfer *com.Object) error {
	r.vtbl = receiverVtbl()
	receivers.Store(r, true)
	defer receivers.Delete(r)
	err := transfer.Call(transferDownload, 0, uintptr(unsafe.Pointer(r)))
	// Not all drivers tell that a page is done. One that failed is not.
	if err == nil && r.ctx.Err() == nil {
		r.finish()
	}
	r.open.Release()
	r.open = nil
	return err
}

// told is TransferCallback.
func (r *receiver) told(p *transferParams) uintptr {
	if r.ctx.Err() != nil || r.err != nil {
		return sFalse
	}
	if p != nil {
		switch p.message {
		case msgStatus:
			r.on.Progress(int(min(max(p.percent, 0), 100)))
		case msgEndOfStream:
			r.finish()
		}
	}
	return sOK
}

// stream is GetNextStream: the scanner begins with a page.
func (r *receiver) stream(out **com.Object) uintptr {
	if out == nil {
		return ePointer
	}
	*out = nil
	if r.ctx.Err() != nil || r.err != nil {
		return sFalse
	}
	r.finish()
	var s *com.Object
	procCreateStream.Call(0, 1, uintptr(unsafe.Pointer(&s))) // the memory goes with the stream
	if s == nil {
		return eOutOfMemory
	}
	s.AddRef() // one for here and one for the service
	r.open, *out = s, s
	return sOK
}

// finish takes the page out of its stream.
func (r *receiver) finish() {
	if r.open == nil {
		return
	}
	s := r.open
	r.open = nil
	data, err := readAll(s)
	s.Release()
	if err != nil {
		r.err = err
		return
	}
	if len(data) == 0 {
		return // asked for, but the feeder was empty
	}
	b, dpi, err := scan.DecodeBMP(data)
	if err != nil {
		r.err = err
		return
	}
	// What was asked for is more to be trusted than what is in the file,
	// where many drivers have nothing or 96.
	if r.dpi > 0 {
		dpi = r.dpi
	}
	r.pages++
	r.on.Page(b, dpi)
}

// readAll reads a stream from the start.
func readAll(s *com.Object) ([]byte, error) {
	var size uint64
	if err := s.Call(streamSeek, 0, 2, uintptr(unsafe.Pointer(&size))); err != nil { // STREAM_SEEK_END
		return nil, err
	}
	if err := s.Call(streamSeek, 0, 0, 0); err != nil {
		return nil, err
	}
	data := make([]byte, size)
	for at := 0; at < len(data); {
		var n uint32
		part := min(len(data)-at, 1<<26)
		if err := s.Call(streamRead, uintptr(unsafe.Pointer(&data[at])), uintptr(part), uintptr(unsafe.Pointer(&n))); err != nil {
			return nil, err
		}
		if n == 0 {
			return data[:at], nil
		}
		at += int(n)
	}
	return data, nil
}
