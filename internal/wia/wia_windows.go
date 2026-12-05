// Package wia scans with the scanners that have a driver for Windows Image
// Acquisition, version 2.0, which is in Windows. Windows makes drivers for
// version 1.0 look like it. TWAIN drivers are not used: most of them are 32 bit
// and cannot be loaded by a 64 bit program.
package wia

import (
	"context"
	"errors"
	"math"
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
	clsidDevMgr2     = guid(0xB6C292BC, 0x7C88, 0x41EE, 0x8B, 0x54, 0x8E, 0xC9, 0x26, 0x17, 0xE5, 0x99)
	iidDevMgr2       = guid(0x79C07CF1, 0xCBDD, 0x41EE, 0x8E, 0xC3, 0xF0, 0x00, 0x80, 0xCA, 0xDA, 0x7A)
	iidProperties    = guid(0x98B5E8A0, 0x29CC, 0x491A, 0xAA, 0xC0, 0xE6, 0xDB, 0x4F, 0xDC, 0xCE, 0xB6)
	iidTransfer      = guid(0xC39D6942, 0x2F4E, 0x4D04, 0x92, 0xFE, 0x4E, 0xF4, 0xD3, 0xA1, 0xDE, 0x5A)
	iidCallback      = guid(0x27D4EAAF, 0x28A6, 0x4CA5, 0x9A, 0xAB, 0xE6, 0x78, 0x16, 0x8B, 0x95, 0x27)
	iidUnknown       = guid(0x00000000, 0x0000, 0x0000, 0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46)
	categoryFlatbed  = guid(0xFB607B1F, 0x43F3, 0x488B, 0x85, 0x5B, 0xFB, 0x70, 0x3E, 0xC3, 0x42, 0xA6)
	categoryFeeder   = guid(0xFE131934, 0xF84C, 0x42AD, 0x8D, 0xA4, 0x61, 0x29, 0xCD, 0xDD, 0x72, 0x88)
	formatBMP        = guid(0xB96B3CAB, 0x0728, 0x11D3, 0x9D, 0x7B, 0x00, 0x00, 0xF8, 0x1E, 0xF3, 0x2E)
	clsctxLocal      = uint32(4)
	apartment        = uint32(windows.COINIT_APARTMENTTHREADED)
	ole32            = windows.NewLazySystemDLL("ole32.dll")
	procVariantClear = ole32.NewProc("PropVariantClear")
	procCreateStream = ole32.NewProc("CreateStreamOnHGlobal")
)

// Places in the vtables.
const (
	mgrEnumDeviceInfo = 3
	mgrCreateDevice   = 4
	enumNext          = 3
	propsRead         = 3
	propsWrite        = 4
	propsAttributes   = 15
	itemEnumChildren  = 5
	itemCategory      = 7
	transferDownload  = 3
	streamRead        = 3
	streamSeek        = 5
)

// Properties of devices and of what they scan.
const (
	propID           = 2
	propType         = 5
	propName         = 7
	propHandling     = 3088 // feeder, both sides
	propRegistration = 3078 // where the feeder has the paper
	propPages        = 3096
	propDataType     = 4103
	propDepth        = 4104
	propFormat       = 4106
	propTymed        = 4108
	propXRes         = 6147
	propYRes         = 6148
	propXPos         = 6149
	propYPos         = 6150
	propXExtent      = 6151
	propYExtent      = 6152
	propMaxWidth     = 6165 // thousandths of an inch
	propMaxHeight    = 6166

	typeScanner = 1 // in the high word of propType

	handlingDuplex = 0x004
	handlingFront  = 0x020
	centered       = 1

	dataGray  = 2
	dataColor = 3
	tymedFile = 2
)

// What can go wrong, and Windows has no clear words for.
var reasons = map[com.Error]error{
	0x80210002: errors.New("The paper is jammed in the scanner."),
	0x80210003: device.ErrNoPaper,
	0x80210004: errors.New("The scanner has a problem with the paper."),
	0x80210005: errors.New("The scanner is off, or not connected."),
	0x80210006: errors.New("The scanner is busy. Is another program using it?"),
	0x80210007: errors.New("The scanner is warming up. Try again in a moment."),
	0x80210008: errors.New("The scanner asks for attention. Look at the scanner."),
	0x8021000A: errors.New("The connection with the scanner failed."),
	0x8021000D: errors.New("The scanner is locked. Unlock it, or the program that uses it."),
	0x80210010: errors.New("The cover of the scanner is open."),
	0x80210014: errors.New("The scanner took more than one sheet at once."),
	0x80210015: device.ErrGone,
	0x80040154: errors.New("Windows Image Acquisition is not on this computer."),
	0x80070422: errors.New("The service Windows Image Acquisition (WIA) is turned off."),
}

func explain(err error) error {
	var e com.Error
	if errors.As(err, &e) {
		if r, ok := reasons[e]; ok {
			return r
		}
	}
	return err
}

// propSpec is PROPSPEC, a property by its number.
type propSpec struct {
	kind uint32 // 1: a number
	id   uintptr
}

// propVariant is PROPVARIANT.
type propVariant struct {
	vt         uint16
	r1, r2, r3 uint16
	val        uintptr // or the number of elements of a vector
	ptr        *[1 << 20]int32
}

const (
	vtI4     = 3
	vtBSTR   = 8
	vtUI4    = 19
	vtCLSID  = 72
	vtVector = 0x1000

	attrRange = 0x10
	attrList  = 0x20
)

func (v *propVariant) clear() { procVariantClear.Call(uintptr(unsafe.Pointer(v))) }

// properties are those of a device or of an item of it.
type properties struct{ *com.Object }

func (p properties) number(id uintptr) (int, bool) {
	spec, v := propSpec{1, id}, propVariant{}
	code, err := p.Result(propsRead, 1, uintptr(unsafe.Pointer(&spec)), uintptr(unsafe.Pointer(&v)))
	defer v.clear()
	if err != nil || code != 0 || v.vt != vtI4 && v.vt != vtUI4 {
		return 0, false
	}
	return int(int32(uint32(v.val))), true
}

func (p properties) text(id uintptr) string {
	spec, v := propSpec{1, id}, propVariant{}
	code, err := p.Result(propsRead, 1, uintptr(unsafe.Pointer(&spec)), uintptr(unsafe.Pointer(&v)))
	defer v.clear()
	if err != nil || code != 0 || v.vt != vtBSTR || v.val == 0 {
		return ""
	}
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.val)))
}

func (p properties) set(id uintptr, value int) error {
	spec, v := propSpec{1, id}, propVariant{vt: vtI4, val: uintptr(uint32(int32(value)))}
	return p.Call(propsWrite, 1, uintptr(unsafe.Pointer(&spec)), uintptr(unsafe.Pointer(&v)), 2)
}

func (p properties) setGUID(id uintptr, g *windows.GUID) error {
	spec, v := propSpec{1, id}, propVariant{vt: vtCLSID}
	*(**windows.GUID)(unsafe.Pointer(&v.val)) = g
	return p.Call(propsWrite, 1, uintptr(unsafe.Pointer(&spec)), uintptr(unsafe.Pointer(&v)), 2)
}

// allowed lists what a property can be: the values, or a range of the least and
// the most with the step between them.
func (p properties) allowed(id uintptr) (values []int, isRange bool) {
	spec, v, flags := propSpec{1, id}, propVariant{}, uint32(0)
	code, err := p.Result(propsAttributes, 1, uintptr(unsafe.Pointer(&spec)), uintptr(unsafe.Pointer(&flags)), uintptr(unsafe.Pointer(&v)))
	defer v.clear()
	n := int(uint32(v.val))
	if err != nil || code != 0 || v.vt != vtVector|vtI4 && v.vt != vtVector|vtUI4 || v.ptr == nil || n > len(v.ptr) {
		return nil, false
	}
	all := v.ptr[:n]
	switch {
	case flags&attrRange != 0 && n >= 4: // least, usual, most, step
		return []int{int(all[0]), int(all[2]), int(all[3])}, true
	case flags&attrList != 0 && n > 2: // how many, usual, and the values
		for _, v := range all[2:] {
			values = append(values, int(v))
		}
	}
	return values, false
}

// nearest is the value that is allowed and nearest to one that is wanted. Of a
// list it is the next higher one, because it is easy to have too little.
func nearest(want int, values []int, isRange bool) int {
	if isRange {
		least, most, step := values[0], values[1], max(values[2], 1)
		return min(max(least+(want-least+step/2)/step*step, least), most)
	}
	best, highest := 0, 0
	for _, v := range values {
		highest = max(highest, v)
		if v >= want && (best == 0 || v < best) {
			best = v
		}
	}
	if best == 0 {
		best = highest
	}
	if best == 0 {
		return want
	}
	return best
}

// List lists the scanners.
func List() ([]device.Device, error) {
	defer com.Enter(apartment)()
	mgr, err := com.Create(clsidDevMgr2, iidDevMgr2, clsctxLocal)
	if err != nil {
		return nil, explain(err)
	}
	defer mgr.Release()
	var enum *com.Object
	if err := mgr.Call(mgrEnumDeviceInfo, 0x10, uintptr(unsafe.Pointer(&enum))); err != nil { // WIA_DEVINFO_ENUM_LOCAL
		if explain(err) == device.ErrGone {
			return nil, nil // there are none
		}
		return nil, explain(err)
	}
	defer enum.Release()
	var found []device.Device
	for {
		info := next(enum)
		if info == nil {
			return found, nil
		}
		p := properties{info}
		if t, _ := p.number(propType); t>>16 == typeScanner {
			if d := (device.Device{ID: p.text(propID), Name: p.text(propName)}); d.ID != "" {
				found = append(found, d)
			}
		}
		info.Release()
	}
}

// next takes the next object of a list, nil at the end of it.
func next(enum *com.Object) *com.Object {
	var o *com.Object
	var n uint32
	if code, err := enum.Result(enumNext, 1, uintptr(unsafe.Pointer(&o)), uintptr(unsafe.Pointer(&n))); err != nil || code != 0 || n == 0 {
		return nil
	}
	return o
}

// Scan scans what is on the glass or in the feeder.
func Scan(ctx context.Context, id string, s device.Settings, on device.Events) error {
	defer com.Enter(apartment)()
	err := scanPages(ctx, id, s, on)
	if ctx.Err() != nil {
		return device.ErrCancelled
	}
	return explain(err)
}

func scanPages(ctx context.Context, id string, s device.Settings, on device.Events) error {
	mgr, err := com.Create(clsidDevMgr2, iidDevMgr2, clsctxLocal)
	if err != nil {
		return err
	}
	defer mgr.Release()
	name := com.BSTR(id)
	defer com.FreeBSTR(name)
	var root *com.Object
	if err := mgr.Call(mgrCreateDevice, 0, name, uintptr(unsafe.Pointer(&root))); err != nil {
		return err
	}
	defer root.Release()
	glass, feeder, err := items(root)
	if err != nil {
		return err
	}
	defer glass.Release()
	defer feeder.Release()
	item, feeds := glass, false
	if s.Source != device.SourceGlass || glass == nil { // some have only a feeder
		item, feeds = feeder, true
	}
	if item == nil {
		if glass != nil {
			return device.ErrNoFeeder
		}
		return errors.New("This scanner has nothing to scan with.")
	}
	props, err := item.Query(iidProperties)
	if err != nil {
		return err
	}
	defer props.Release()
	dpi, err := prepare(properties{props}, s, feeds)
	if err != nil {
		return err
	}
	transfer, err := item.Query(iidTransfer)
	if err != nil {
		return err
	}
	defer transfer.Release()
	r := &receiver{ctx: ctx, on: on, dpi: dpi}
	err = r.download(transfer)
	switch {
	case ctx.Err() != nil:
		return device.ErrCancelled
	case r.err != nil:
		return r.err
	case r.pages > 0 && explain(err) == device.ErrNoPaper:
		return nil // the feeder is empty: that was the last page
	case err != nil:
		return err
	case r.pages == 0:
		return errors.New("The scanner sent no picture.")
	}
	return nil
}

// items finds the glass and the feeder of a scanner, nil for what it lacks.
func items(root *com.Object) (glass, feeder *com.Object, err error) {
	var enum *com.Object
	if err := root.Call(itemEnumChildren, 0, uintptr(unsafe.Pointer(&enum))); err != nil {
		return nil, nil, err
	}
	defer enum.Release()
	for {
		item := next(enum)
		if item == nil {
			return glass, feeder, nil
		}
		var category windows.GUID
		item.Call(itemCategory, uintptr(unsafe.Pointer(&category)))
		switch {
		case category == *categoryFlatbed && glass == nil:
			glass = item
		case category == *categoryFeeder && feeder == nil:
			feeder = item
		default:
			item.Release()
		}
	}
}

// prepare tells the scanner what to do, and returns the resolution that it
// scans at. Drivers differ in what they let be set: only what a scan cannot do
// without is an error.
func prepare(p properties, s device.Settings, feeds bool) (int, error) {
	if err := p.setGUID(propFormat, formatBMP); err != nil {
		return 0, err
	}
	p.set(propTymed, tymedFile)
	if feeds {
		if s.Source == device.SourceDuplex {
			if err := p.set(propHandling, handlingDuplex); err != nil {
				return 0, errors.New("This scanner does not scan both sides.")
			}
		} else {
			p.set(propHandling, handlingFront)
		}
		p.set(propPages, 0) // all of them
	}
	// Black and white is made of grey here: that is better than most scanners
	// do it, and the page can be made grey again.
	data, depth := dataColor, 24
	if s.Mode != scan.ModeColor {
		data, depth = dataGray, 8
	}
	if p.set(propDataType, data) == nil {
		p.set(propDepth, depth)
	}

	// The resolution, or the nearest that the scanner has.
	if values, isRange := p.allowed(propXRes); len(values) > 0 {
		s.DPI = nearest(s.DPI, values, isRange)
	}
	errX := p.set(propXRes, s.DPI)
	p.set(propYRes, s.DPI)
	dpi, ok := p.number(propXRes)
	if !ok || dpi <= 0 {
		if errX != nil {
			return 0, errX
		}
		dpi = s.DPI
	}

	// The part that is scanned: the size of the paper, as far as it fits.
	maxW, okW := p.number(propMaxWidth)
	maxH, okH := p.number(propMaxHeight)
	if !okW || !okH || maxW <= 0 || maxH <= 0 {
		return dpi, nil // all that the scanner takes
	}
	w, h := float64(maxW)/1000, float64(maxH)/1000
	x := 0.0
	if s.W > 0 && s.H > 0 {
		if s.W < w {
			if where, _ := p.number(propRegistration); feeds && where == centered {
				x = (w - s.W) / 2
			}
			w = s.W
		}
		h = min(h, s.H)
	}
	px := func(inch float64) int { return int(math.Floor(inch*float64(dpi) + 0.01)) }
	p.set(propXPos, 0) // a place and a size must fit together at every moment
	p.set(propYPos, 0)
	p.set(propXExtent, px(w))
	p.set(propYExtent, px(h))
	p.set(propXPos, px(x))
	return dpi, nil
}
