// Package webcam gives the pictures of a webcam, through Media Foundation,
// which is in Windows.
package webcam

import (
	"context"
	"errors"
	"sort"
	"unsafe"

	"github.com/mevdschee/scan4win/internal/com"
	"github.com/mevdschee/scan4win/internal/device"
	"github.com/mevdschee/scan4win/internal/scan"
	"golang.org/x/sys/windows"
)

func guid(d1 uint32, d2, d3 uint16, d4 ...byte) *windows.GUID {
	return &windows.GUID{Data1: d1, Data2: d2, Data3: d3, Data4: [8]byte(d4)}
}

var (
	mf          = windows.NewLazySystemDLL("mf.dll")
	mfplat      = windows.NewLazySystemDLL("mfplat.dll")
	mfreadwrite = windows.NewLazySystemDLL("mfreadwrite.dll")
	ole32       = windows.NewLazySystemDLL("ole32.dll")

	procEnumDeviceSources = mf.NewProc("MFEnumDeviceSources")
	procStartup           = mfplat.NewProc("MFStartup")
	procShutdown          = mfplat.NewProc("MFShutdown")
	procCreateAttributes  = mfplat.NewProc("MFCreateAttributes")
	procCreateMediaType   = mfplat.NewProc("MFCreateMediaType")
	procCreateReader      = mfreadwrite.NewProc("MFCreateSourceReaderFromMediaSource")
	procTaskMemFree       = ole32.NewProc("CoTaskMemFree")

	iidMediaSource = guid(0x279A808D, 0xAEC7, 0x40C8, 0x9C, 0x6B, 0xA6, 0xB4, 0x92, 0xC7, 0x8A, 0x66)
	iid2DBuffer    = guid(0x7DC9D5F9, 0x9ED9, 0x44EC, 0x9B, 0xBF, 0x06, 0x00, 0xBB, 0x58, 0x9F, 0xBB)

	attrSourceType      = guid(0xC60AC5FE, 0x252A, 0x478F, 0xA0, 0xEF, 0xBC, 0x8F, 0xA5, 0xF7, 0xCA, 0xD3)
	sourceVideo         = guid(0x8AC3587A, 0x4AE7, 0x42D8, 0x99, 0xE0, 0x0A, 0x60, 0x13, 0xEE, 0xF9, 0x0F)
	attrName            = guid(0x60D0E559, 0x52F8, 0x4FA2, 0xBB, 0xCE, 0xAC, 0xDB, 0x34, 0xA8, 0xEC, 0x01)
	attrLink            = guid(0x58F0AAD8, 0x22BF, 0x4F8A, 0xBB, 0x3D, 0xD2, 0xC4, 0x97, 0x8C, 0x6E, 0x2F)
	attrVideoProcessing = guid(0xFB394F3D, 0xCCF1, 0x42EE, 0xBB, 0xB3, 0xF9, 0xB8, 0x45, 0xD5, 0x68, 0x1D)

	typeMajor     = guid(0x48EBA18E, 0xF8C9, 0x4687, 0xBF, 0x11, 0x0A, 0x74, 0xC9, 0xF9, 0x6A, 0x8F)
	typeSub       = guid(0xF7E34C9A, 0x42E8, 0x4714, 0xB7, 0x4B, 0xCB, 0x29, 0xD7, 0x2C, 0x35, 0xE5)
	typeFrameSize = guid(0x1652C33D, 0xD6B2, 0x4012, 0xB8, 0x34, 0x72, 0x03, 0x08, 0x49, 0xA3, 0x7D)
	typeFrameRate = guid(0xC459A2E8, 0x3D2C, 0x4E44, 0xB1, 0x32, 0xFE, 0xE5, 0x15, 0x6C, 0x7B, 0xB0)
	typeStride    = guid(0x644B4E48, 0x1E02, 0x4516, 0xB0, 0xEB, 0xC0, 0x1C, 0xA9, 0xD4, 0x9A, 0xC6)

	mediaVideo  = guid(0x73646976, 0x0000, 0x0010, 0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71)
	formatRGB32 = guid(0x00000016, 0x0000, 0x0010, 0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71)
)

// Places in the vtables.
const (
	attrGetUint32 = 7
	attrGetUint64 = 8
	attrGetString = 13 // GetAllocatedString
	attrSetUint32 = 21
	attrSetGUID   = 24

	activateObject = 33
	sourceShutdown = 12

	readerSelect      = 4
	readerNativeType  = 5
	readerCurrentType = 6
	readerSetType     = 7
	readerRead        = 9

	sampleBuffer     = 40 // GetBufferByIndex
	sampleContiguous = 41 // ConvertToContiguousBuffer
	bufferLock       = 3
	bufferUnlock     = 4

	firstVideo = 0xFFFFFFFC
	allStreams = 0xFFFFFFFE

	flagError       = 0x1
	flagEndOfStream = 0x2
	flagTypeChanged = 0x20

	mfVersion = 0x00020070
)

// start starts Media Foundation on a thread of its own. It is not there on the
// N editions of Windows without the Media Feature Pack.
func start() (stop func(), err error) {
	for _, p := range []*windows.LazyProc{procEnumDeviceSources, procStartup, procCreateReader} {
		if p.Find() != nil {
			return nil, errors.New("This Windows has no Media Foundation, which webcams need. Install the Media Feature Pack.")
		}
	}
	leave := com.Enter(windows.COINIT_MULTITHREADED)
	r, _, _ := procStartup.Call(mfVersion, 1) // MFSTARTUP_LITE
	if err := com.Check(r); err != nil {
		leave()
		return nil, err
	}
	return func() {
		procShutdown.Call()
		leave()
	}, nil
}

func text(o *com.Object, key *windows.GUID) string {
	var p *uint16
	var n uint32
	if o.Call(attrGetString, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&n))) != nil || p == nil {
		return ""
	}
	defer procTaskMemFree.Call(uintptr(unsafe.Pointer(p)))
	return windows.UTF16PtrToString(p)
}

// pair reads an attribute of two numbers in one: a size, or a rate.
func pair(o *com.Object, key *windows.GUID) (int, int) {
	var v uint64
	if o.Call(attrGetUint64, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&v))) != nil {
		return 0, 0
	}
	return int(v >> 32), int(uint32(v))
}

// each calls f for every webcam, until it returns false.
func each(f func(activate *com.Object) bool) error {
	var attrs *com.Object
	r, _, _ := procCreateAttributes.Call(uintptr(unsafe.Pointer(&attrs)), 1)
	if err := com.Check(r); err != nil {
		return err
	}
	defer attrs.Release()
	if err := attrs.Call(attrSetGUID, uintptr(unsafe.Pointer(attrSourceType)), uintptr(unsafe.Pointer(sourceVideo))); err != nil {
		return err
	}
	var list *[1 << 16]*com.Object
	var n uint32
	r, _, _ = procEnumDeviceSources.Call(uintptr(unsafe.Pointer(attrs)), uintptr(unsafe.Pointer(&list)), uintptr(unsafe.Pointer(&n)))
	if err := com.Check(r); err != nil {
		return err
	}
	if list == nil {
		return nil
	}
	defer procTaskMemFree.Call(uintptr(unsafe.Pointer(list)))
	more := true
	for _, a := range list[:min(int(n), len(list))] {
		if more {
			more = f(a)
		}
		a.Release()
	}
	return nil
}

// List lists the webcams.
func List() ([]device.Device, error) {
	stop, err := start()
	if err != nil {
		return nil, err
	}
	defer stop()
	var found []device.Device
	err = each(func(a *com.Object) bool {
		d := device.Device{ID: text(a, attrLink), Name: text(a, attrName), Camera: true}
		if d.Name == "" {
			d.Name = "Webcam"
		}
		if d.ID != "" {
			found = append(found, d)
		}
		return true
	})
	return found, err
}

// Watch gives the pictures of a webcam until ctx is done.
func Watch(ctx context.Context, id string, picture func(*scan.Bitmap)) error {
	stop, err := start()
	if err != nil {
		return err
	}
	defer stop()
	var source *com.Object
	failed := device.ErrGone
	if err := each(func(a *com.Object) bool {
		if text(a, attrLink) != id {
			return true
		}
		failed = a.Call(activateObject, uintptr(unsafe.Pointer(iidMediaSource)), uintptr(unsafe.Pointer(&source)))
		return false
	}); err != nil {
		return err
	}
	if failed != nil {
		return explain(failed)
	}
	defer source.Release()
	defer source.Call(sourceShutdown) // this turns the light of the webcam off

	var attrs, reader *com.Object
	r, _, _ := procCreateAttributes.Call(uintptr(unsafe.Pointer(&attrs)), 1)
	if err := com.Check(r); err != nil {
		return err
	}
	defer attrs.Release()
	// Windows makes RGB of whatever the webcam sends.
	attrs.Call(attrSetUint32, uintptr(unsafe.Pointer(attrVideoProcessing)), 1)
	r, _, _ = procCreateReader.Call(uintptr(unsafe.Pointer(source)), uintptr(unsafe.Pointer(attrs)), uintptr(unsafe.Pointer(&reader)))
	if err := com.Check(r); err != nil {
		return explain(err)
	}
	defer reader.Release()
	reader.Call(readerSelect, allStreams, 0)
	reader.Call(readerSelect, firstVideo, 1)
	f, err := choose(reader)
	if err != nil {
		return explain(err)
	}
	for ctx.Err() == nil {
		var index, flags uint32
		var at int64
		var sample *com.Object
		err := reader.Call(readerRead, firstVideo, 0, uintptr(unsafe.Pointer(&index)),
			uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&at)), uintptr(unsafe.Pointer(&sample)))
		if err != nil {
			return explain(err)
		}
		if flags&(flagError|flagEndOfStream) != 0 {
			sample.Release()
			return device.ErrGone
		}
		if flags&flagTypeChanged != 0 {
			if f, err = current(reader); err != nil {
				sample.Release()
				return err
			}
		}
		if sample == nil {
			continue // the webcam is starting
		}
		b, err := f.bitmap(sample)
		sample.Release()
		if err != nil {
			return err
		}
		picture(b)
	}
	return nil
}

func explain(err error) error {
	switch err {
	case com.Error(0x80070005): // E_ACCESSDENIED
		return errors.New("Windows does not let programs use the webcam. Turn it on in Settings, Privacy, Camera, for desktop apps.")
	case com.Error(0xC00D3704), com.Error(0xC00D3EA3), com.Error(0x80070020): // in use
		return errors.New("The webcam is in use by another program.")
	case com.Error(0xC00D3EA2), com.Error(0x80070002), com.Error(0x8007001F): // removed
		return device.ErrGone
	}
	return err
}

// choose sets the webcam to its largest pictures, for the most detail on the
// paper. How many there are in a second matters little, as long as it is not
// very few.
func choose(reader *com.Object) (format, error) {
	type native struct {
		o          *com.Object
		area, rate int
	}
	var all []native
	defer func() {
		for _, n := range all {
			n.o.Release()
		}
	}()
	for i := uintptr(0); i < 1000; i++ {
		var o *com.Object
		if reader.Call(readerNativeType, firstVideo, i, uintptr(unsafe.Pointer(&o))) != nil || o == nil {
			break
		}
		w, h := pair(o, typeFrameSize)
		num, den := pair(o, typeFrameRate)
		n := native{o, w * h, num / max(den, 1)}
		if n.rate > 0 && n.rate < 5 {
			n.area /= 16
		}
		all = append(all, n)
	}
	sort.SliceStable(all, func(i, j int) bool {
		return all[i].area > all[j].area || all[i].area == all[j].area && all[i].rate > all[j].rate
	})
	err := errors.New("The webcam has no pictures that Windows can show.")
	for _, n := range all {
		if n.area > 4096*2304 {
			continue
		}
		if e := reader.Call(readerSetType, firstVideo, 0, uintptr(unsafe.Pointer(n.o))); e != nil {
			err = e
			continue
		}
		// Not every kind can be made into RGB: then the next one is tried.
		var rgb *com.Object
		r, _, _ := procCreateMediaType.Call(uintptr(unsafe.Pointer(&rgb)))
		if e := com.Check(r); e != nil {
			return format{}, e
		}
		rgb.Call(attrSetGUID, uintptr(unsafe.Pointer(typeMajor)), uintptr(unsafe.Pointer(mediaVideo)))
		rgb.Call(attrSetGUID, uintptr(unsafe.Pointer(typeSub)), uintptr(unsafe.Pointer(formatRGB32)))
		e := reader.Call(readerSetType, firstVideo, 0, uintptr(unsafe.Pointer(rgb)))
		rgb.Release()
		if e == nil {
			return current(reader)
		}
		err = e
	}
	return format{}, err
}

// format is how the pixels of a picture are in memory.
type format struct{ w, h, stride int }

// current asks the reader what it gives now.
func current(reader *com.Object) (format, error) {
	var o *com.Object
	if err := reader.Call(readerCurrentType, firstVideo, uintptr(unsafe.Pointer(&o))); err != nil {
		return format{}, err
	}
	defer o.Release()
	var f format
	f.w, f.h = pair(o, typeFrameSize)
	var stride uint32
	if o.Call(attrGetUint32, uintptr(unsafe.Pointer(typeStride)), uintptr(unsafe.Pointer(&stride))) == nil {
		f.stride = int(int32(stride))
	} else {
		f.stride = -f.w * 4 // RGB in Windows is from the bottom up, if nothing else is told
	}
	if f.w <= 0 || f.h <= 0 || f.w > 1<<14 || f.h > 1<<14 || max(f.stride, -f.stride) < f.w*4 {
		return f, errors.New("The webcam sends pictures of a strange size.")
	}
	return f, nil
}

// bitmap copies the picture out of a sample.
func (f format) bitmap(sample *com.Object) (*scan.Bitmap, error) {
	// Some buffers know themselves where the top row is.
	var first *com.Object
	if sample.Call(sampleBuffer, 0, uintptr(unsafe.Pointer(&first))) == nil {
		defer first.Release()
		if flat, err := first.Query(iid2DBuffer); err == nil {
			defer flat.Release()
			var top *byte
			var pitch int32
			if flat.Call(bufferLock, uintptr(unsafe.Pointer(&top)), uintptr(unsafe.Pointer(&pitch))) == nil {
				defer flat.Call(bufferUnlock)
				if top != nil && int(max(pitch, -pitch)) >= f.w*4 {
					return f.copy(top, int(pitch)), nil
				}
			}
		}
	}
	var buffer *com.Object
	if err := sample.Call(sampleContiguous, uintptr(unsafe.Pointer(&buffer))); err != nil {
		return nil, err
	}
	defer buffer.Release()
	var data *byte
	var most, n uint32
	if err := buffer.Call(bufferLock, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&most)), uintptr(unsafe.Pointer(&n))); err != nil {
		return nil, err
	}
	defer buffer.Call(bufferUnlock)
	row := max(f.stride, -f.stride)
	if data == nil || int(n) < row*(f.h-1)+f.w*4 {
		return nil, errors.New("The webcam sent half a picture.")
	}
	if f.stride < 0 {
		data = (*byte)(unsafe.Add(unsafe.Pointer(data), row*(f.h-1)))
	}
	return f.copy(data, f.stride), nil
}

// copy copies rows of blue, green, red and an unused byte, from the top one on.
func (f format) copy(top *byte, stride int) *scan.Bitmap {
	b := scan.NewBitmap(f.w, f.h, 3)
	for y := range f.h {
		src := unsafe.Slice((*byte)(unsafe.Add(unsafe.Pointer(top), y*stride)), f.w*4)
		dst := b.Pix[y*f.w*3 : (y+1)*f.w*3]
		for i, j := 0, 0; i < len(src); i, j = i+4, j+3 {
			dst[j], dst[j+1], dst[j+2] = src[i+2], src[i+1], src[i]
		}
	}
	return b
}
