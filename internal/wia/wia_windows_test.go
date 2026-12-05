package wia

import (
	"context"
	"encoding/binary"
	"syscall"
	"testing"
	"unsafe"

	"github.com/mevdschee/scan4win/internal/com"
	"github.com/mevdschee/scan4win/internal/device"
	"github.com/mevdschee/scan4win/internal/scan"
	"golang.org/x/sys/windows"
)

// The scanner of the test: an IWiaTransfer that sends pages the way the service
// does, through the vtable of the receiver.
type fakeTransfer struct {
	vtbl *[4]uintptr
	run  func(to *com.Object) uintptr
}

var fakeDownload = windows.NewCallback(func(f *fakeTransfer, _ uintptr, to *com.Object) uintptr { return f.run(to) })

func (f *fakeTransfer) object() *com.Object {
	f.vtbl = &[4]uintptr{3: fakeDownload}
	return (*com.Object)(unsafe.Pointer(f))
}

// page is a grey BMP file of one level.
func page(w, h int, level byte) []byte {
	le := binary.LittleEndian
	b := make([]byte, 54+1024, 54+1024+w*h)
	copy(b, "BM")
	le.PutUint32(b[10:], 54+1024)
	le.PutUint32(b[14:], 40)
	le.PutUint32(b[18:], uint32(w))
	le.PutUint32(b[22:], uint32(h))
	le.PutUint16(b[28:], 8)
	for i := range 256 {
		b[54+i*4], b[55+i*4], b[56+i*4] = byte(i), byte(i), byte(i)
	}
	for range w * h {
		b = append(b, level)
	}
	return b
}

// send sends a page as the service does, and returns what stopped it.
func send(to *com.Object, data []byte, tellEnd bool) uint32 {
	var s *com.Object
	if code, _ := to.Result(4, 0, 0, 0, uintptr(unsafe.Pointer(&s))); code != sOK {
		return code
	}
	if len(data) > 0 {
		var n uint32
		s.Call(4, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), uintptr(unsafe.Pointer(&n))) // Write
	}
	s.Release()
	p := transferParams{message: msgStatus, percent: 50}
	if code, _ := to.Result(3, 0, uintptr(unsafe.Pointer(&p))); code != sOK {
		return code
	}
	if tellEnd {
		p = transferParams{message: msgEndOfStream, percent: 100}
		code, _ := to.Result(3, 0, uintptr(unsafe.Pointer(&p)))
		return code
	}
	return sOK
}

func TestReceiver(t *testing.T) {
	defer com.Enter(apartment)()
	for _, tellEnd := range []bool{true, false} {
		var levels []byte
		progress := 0
		r := &receiver{ctx: context.Background(), dpi: 150, on: device.Events{
			Page: func(b *scan.Bitmap, dpi int) {
				if b.W != 40 || b.H != 30 || b.N != 1 || dpi != 150 {
					t.Errorf("a page of %d x %d x %d at %d", b.W, b.H, b.N, dpi)
				}
				levels = append(levels, b.Pix[0])
			},
			Progress: func(p int) { progress += p },
		}}
		f := &fakeTransfer{run: func(to *com.Object) uintptr {
			for _, iid := range []*windows.GUID{iidUnknown, iidCallback} {
				if o, err := to.Query(iid); err != nil || o != to {
					t.Errorf("QueryInterface: %v", err)
				}
			}
			if _, err := to.Query(iidTransfer); err != com.Error(eNoInterface) {
				t.Errorf("QueryInterface of what it is not: %v", err)
			}
			for _, level := range []byte{10, 20, 30} {
				if code := send(to, page(40, 30, level), tellEnd); code != sOK {
					t.Errorf("stopped with %x", code)
				}
			}
			send(to, nil, tellEnd) // the feeder is empty
			return sOK
		}}
		if err := r.download(f.object()); err != nil || r.err != nil {
			t.Fatal(err, r.err)
		}
		if string(levels) != "\x0a\x14\x1e" || r.pages != 3 || progress != 200 {
			t.Errorf("told the end %v: pages %v, progress %d", tellEnd, levels, progress)
		}
	}
}

func TestReceiverCancelAndFailure(t *testing.T) {
	defer com.Enter(apartment)()
	ctx, cancel := context.WithCancel(context.Background())
	pages := 0
	r := &receiver{ctx: ctx, dpi: 150, on: device.Events{
		Page:     func(*scan.Bitmap, int) { pages++; cancel() },
		Progress: func(int) {},
	}}
	r.download((&fakeTransfer{run: func(to *com.Object) uintptr {
		send(to, page(4, 4, 1), true)
		if code := send(to, page(4, 4, 2), true); code != sFalse {
			t.Errorf("not stopped after a cancel: %x", code)
		}
		return sFalse
	}}).object())
	if pages != 1 {
		t.Errorf("%d pages", pages)
	}

	r = &receiver{ctx: context.Background(), on: r.on}
	err := r.download((&fakeTransfer{run: func(to *com.Object) uintptr { return 0x80210003 }}).object())
	if explain(err) != device.ErrNoPaper {
		t.Errorf("an empty feeder is %v", err)
	}
	r = &receiver{ctx: context.Background(), on: r.on}
	r.download((&fakeTransfer{run: func(to *com.Object) uintptr { send(to, []byte("not a picture"), true); return sOK }}).object())
	if r.err == nil {
		t.Error("what is not a picture is a page")
	}
}

// fakeProps is an IWiaPropertyStorage of one number.
func TestProperties(t *testing.T) {
	if unsafe.Sizeof(propVariant{}) != 24 || unsafe.Sizeof(propSpec{}) != 16 || unsafe.Sizeof(transferParams{}) != 24 {
		t.Fatal("a structure has another size than in Windows")
	}
	values := []int32{3, 300, 150, 300, 600}
	vtbl := &[18]uintptr{}
	number := int32(0)
	vtbl[propsWrite] = syscall.NewCallback(func(_ uintptr, n uintptr, s *propSpec, v *propVariant, first uintptr) uintptr {
		if n != 1 || s.kind != 1 || s.id != propXRes || v.vt != vtI4 {
			return 0x80070057
		}
		number = int32(v.val)
		return sOK
	})
	vtbl[propsRead] = syscall.NewCallback(func(_ uintptr, n uintptr, s *propSpec, v *propVariant) uintptr {
		if s.id != propXRes {
			return sFalse // it has no such property
		}
		v.vt, v.val = vtI4, uintptr(uint32(number))
		return sOK
	})
	vtbl[propsAttributes] = syscall.NewCallback(func(_ uintptr, n uintptr, s *propSpec, flags *uint32, v *propVariant) uintptr {
		// PropVariantClear frees this: it must come from COM.
		p, _, _ := ole32.NewProc("CoTaskMemAlloc").Call(uintptr(len(values) * 4))
		*flags, v.vt, v.val = attrList|1, vtVector|vtI4, uintptr(len(values))
		*(*uintptr)(unsafe.Pointer(&v.ptr)) = p
		copy(v.ptr[:len(values)], values)
		return sOK
	})
	o := &struct{ vtbl *[18]uintptr }{vtbl}
	p := properties{(*com.Object)(unsafe.Pointer(o))}
	if err := p.set(propXRes, -7); err != nil {
		t.Fatal(err)
	}
	if n, ok := p.number(propXRes); !ok || n != -7 {
		t.Errorf("read %d %v", n, ok)
	}
	if _, ok := p.number(propYRes); ok {
		t.Error("read what is not there")
	}
	if v, isRange := p.allowed(propXRes); isRange || len(v) != 3 || v[0] != 150 || v[2] != 600 {
		t.Errorf("allowed %v %v", v, isRange)
	}
}

func TestNearest(t *testing.T) {
	for _, c := range []struct {
		want    int
		values  []int
		isRange bool
		get     int
	}{
		{150, []int{75, 100, 200, 300}, false, 200},
		{150, []int{75, 150, 300}, false, 150},
		{600, []int{75, 300}, false, 300},
		{150, []int{50, 1200, 1}, true, 150},
		{30, []int{50, 1200, 1}, true, 50},
		{2400, []int{50, 1200, 1}, true, 1200},
	} {
		if got := nearest(c.want, c.values, c.isRange); got != c.get {
			t.Errorf("%d of %v is %d, want %d", c.want, c.values, got, c.get)
		}
	}
}

// TestList asks the real service, which may have no scanners or not be there.
func TestList(t *testing.T) {
	found, err := List()
	t.Log(found, err)
}
