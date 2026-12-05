package scan

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
)

// Orientation reads the EXIF orientation of a JPEG file: a number from 1 to
// 8 that tells how the camera was held, where 1 is upright. It is 1 as well
// when the file does not say, or is not a JPEG. See Bitmap.orient.
func Orientation(r io.Reader) int {
	br := bufio.NewReader(r)
	var soi [2]byte
	if _, err := io.ReadFull(br, soi[:]); err != nil || soi != [2]byte{0xFF, 0xD8} {
		return 1
	}
	// The segments before the picture itself: a marker (FF and a byte), a
	// length that counts itself, and the data. EXIF is in an APP1 segment.
	for {
		marker, err := br.ReadByte()
		if err != nil || marker != 0xFF {
			return 1
		}
		for marker == 0xFF { // fill bytes
			if marker, err = br.ReadByte(); err != nil {
				return 1
			}
		}
		var length [2]byte
		if _, err := io.ReadFull(br, length[:]); err != nil {
			return 1
		}
		size := int(binary.BigEndian.Uint16(length[:])) - 2
		if marker == 0xDA || marker == 0xD9 || size < 0 { // the picture starts, or ends
			return 1
		}
		if marker != 0xE1 {
			if _, err := br.Discard(size); err != nil {
				return 1
			}
			continue
		}
		data := make([]byte, size)
		if _, err := io.ReadFull(br, data); err != nil {
			return 1
		}
		if tiff, ok := bytes.CutPrefix(data, []byte("Exif\x00\x00")); ok {
			return tiffOrientation(tiff)
		}
	}
}

// tiffOrientation finds the orientation in EXIF data, which has the layout
// of a TIFF file: a byte order, the offset of a list of entries of 12 bytes,
// and in each entry a tag, a type, a count and a value.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	list := int64(order.Uint32(t[4:]))
	if list+2 > int64(len(t)) {
		return 1
	}
	count := int64(order.Uint16(t[list:]))
	for i := range count {
		e := list + 2 + 12*i
		if e+12 > int64(len(t)) {
			break
		}
		if order.Uint16(t[e:]) != 0x0112 {
			continue
		}
		value := int(order.Uint16(t[e+8:]))
		if order.Uint16(t[e+2:]) == 4 { // a long where a short is usual
			value = int(order.Uint32(t[e+8:]))
		}
		if value >= 1 && value <= 8 {
			return value
		}
		break
	}
	return 1
}
