package scan

import (
	"encoding/binary"
	"errors"
	"math/bits"
)

var errBMP = errors.New("The scanner sent a picture that cannot be read.")

// DecodeBMP reads the BMP file that a scanner driver makes, and its resolution
// in dots per inch (0 when it does not say). Drivers are sloppy: the size of
// the file is often not in the header, and neither is the height of a page
// that went through the feeder. So only what is needed is looked at, and the
// height follows from the data when there is less of it.
func DecodeBMP(data []byte) (*Bitmap, int, error) {
	le := binary.LittleEndian
	if len(data) < 54 || data[0] != 'B' || data[1] != 'M' {
		return nil, 0, errBMP
	}
	head := int(le.Uint32(data[14:]))
	w, h := int(int32(le.Uint32(data[18:]))), int(int32(le.Uint32(data[22:])))
	depth, compression := int(le.Uint16(data[28:])), le.Uint32(data[30:])
	dpi := int(float64(le.Uint32(data[38:]))*0.0254 + 0.5)
	down := h < 0 // the rows are from the top down
	if down {
		h = -h
	}
	if head < 40 || head > len(data)-14 || w <= 0 || w > 1<<17 || h > 1<<17 || compression != 0 && compression != 3 {
		return nil, 0, errBMP
	}
	colors := 0
	if depth <= 8 {
		if colors = int(le.Uint32(data[46:])); colors == 0 || colors > 256 {
			colors = 1 << depth
		}
	}
	palette := data[14+head:]
	start := int(le.Uint32(data[10:]))
	if least := 14 + head + colors*4; start < least || start > len(data) {
		start = least
	}
	if start > len(data) {
		return nil, 0, errBMP
	}
	stride := (w*depth + 31) / 32 * 4
	pix := data[start:]
	switch depth {
	case 1, 4, 8, 24, 32:
	default:
		return nil, 0, errBMP
	}
	if have := len(pix) / stride; h == 0 || h > have {
		h = have
	}
	if h == 0 || w > maxPixels/h {
		return nil, 0, errBMP
	}

	// The palette, and whether it has only shades of grey.
	var table [256][3]byte
	n := 3
	if depth <= 8 {
		n = 1
		for i := range min(colors, len(palette)/4) {
			c := palette[i*4:]
			table[i] = [3]byte{c[2], c[1], c[0]}
			if c[0] != c[1] || c[1] != c[2] {
				n = 3
			}
		}
	}
	b := NewBitmap(w, h, n)
	for y := range h {
		src := pix[y*stride : (y+1)*stride]
		row := h - 1 - y
		if down {
			row = y
		}
		dst := b.Pix[row*w*n : (row+1)*w*n]
		for x := range w {
			switch depth {
			case 24, 32:
				p := src[x*depth/8:]
				dst[x*3], dst[x*3+1], dst[x*3+2] = p[2], p[1], p[0]
			default:
				i := bits.RotateLeft8(src[x*depth/8], (x%(8/depth)+1)*depth) & uint8(1<<depth-1)
				copy(dst[x*n:x*n+n], table[i][:])
			}
		}
	}
	return b, dpi, nil
}

// DIB makes of a picture what the clipboard of Windows holds as CF_DIB: a
// header and the pixels, three bytes each with blue first, the rows from the
// bottom up and filled to a multiple of four bytes.
func (b *Bitmap) DIB(dpi int) []byte {
	stride := (b.W*3 + 3) &^ 3
	const header = 40
	out := make([]byte, header+stride*b.H)
	le := binary.LittleEndian
	le.PutUint32(out[0:], header)
	le.PutUint32(out[4:], uint32(b.W))
	le.PutUint32(out[8:], uint32(b.H))
	le.PutUint16(out[12:], 1)  // planes
	le.PutUint16(out[14:], 24) // bits per pixel
	le.PutUint32(out[20:], uint32(stride*b.H))
	le.PutUint32(out[24:], perMetre(dpi))
	le.PutUint32(out[28:], perMetre(dpi))
	for y := range b.H {
		src := b.Pix[y*b.W*b.N:]
		dst := out[header+(b.H-1-y)*stride:]
		for x := range b.W {
			p := src[x*b.N:]
			dst[x*3], dst[x*3+1], dst[x*3+2] = p[b.N-1], p[b.N/2], p[0]
		}
	}
	return out
}

// perMetre is a resolution in pixels per metre.
func perMetre(dpi int) uint32 { return uint32(float64(dpi)/0.0254 + 0.5) }
