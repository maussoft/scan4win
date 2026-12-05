package scan

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"time"
)

// jpegQuality is the quality of the pages in a PDF file that are not black and
// white.
const jpegQuality = 85

// image is a bitmap as the encoders of Go take it.
func (b *Bitmap) image(bw bool) image.Image {
	r := image.Rect(0, 0, b.W, b.H)
	switch {
	case bw:
		img := image.NewPaletted(r, color.Palette{color.Black, color.White})
		for i, v := range b.Pix {
			img.Pix[i] = v >> 7
		}
		return img
	case b.N == 1:
		return &image.Gray{Pix: b.Pix, Stride: b.W, Rect: r}
	}
	return b.RGBA(b.W, b.H)
}

// PNG makes a PNG file of a page: one bit per pixel when it is black and
// white, with its resolution.
func (p *Page) PNG() ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, p.Bits().image(p.Mode == ModeBW)); err != nil {
		return nil, err
	}
	// Go does not write the resolution. It goes in a chunk of its own, behind
	// the first one, which is always of the same length.
	const first = 8 + 4 + 4 + 13 + 4
	chunk := make([]byte, 21)
	binary.BigEndian.PutUint32(chunk, 9)
	copy(chunk[4:], "pHYs")
	binary.BigEndian.PutUint32(chunk[8:], perMetre(p.DPI))
	binary.BigEndian.PutUint32(chunk[12:], perMetre(p.DPI))
	chunk[16] = 1 // per metre
	binary.BigEndian.PutUint32(chunk[17:], crc32.ChecksumIEEE(chunk[4:17]))
	data := buf.Bytes()
	return bytes.Join([][]byte{data[:first], chunk, data[first:]}, nil), nil
}

// PDF makes a PDF file of pages. Every page is one picture that fills it, and
// has the size of the paper. Black and white pages are kept exactly, others
// are JPEG pictures in the file.
func PDF(pages []*Page, now time.Time) ([]byte, error) {
	var out bytes.Buffer
	var offsets []int
	object := func(format string, args ...any) {
		offsets = append(offsets, out.Len())
		fmt.Fprintf(&out, "%d 0 obj\n", len(offsets))
		fmt.Fprintf(&out, format, args...)
		out.WriteString("\nendobj\n")
	}
	// The bytes after the first line tell programs that this is not text.
	out.WriteString("%PDF-1.4\n%\xE2\xE3\xCF\xD3\n")
	object("<< /Type /Catalog /Pages 2 0 R >>")
	// A page is three objects, from number 4 on: the page, what is drawn on
	// it and its picture.
	var kids bytes.Buffer
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", 4+i*3)
	}
	object("<< /Type /Pages /Count %d /Kids [ %s] >>", len(pages), kids.String())
	object("<< /Producer (scan4win) /CreationDate (D:%sZ) >>", now.UTC().Format("20060102150405"))
	for i, p := range pages {
		b := p.Bits()
		w, h := float64(b.W)/float64(p.DPI)*72, float64(b.H)/float64(p.DPI)*72
		draw := fmt.Sprintf("q %.3f 0 0 %.3f 0 0 cm /Im Do Q", w, h)
		n := 4 + i*3
		object("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.3f %.3f] /Contents %d 0 R /Resources << /XObject << /Im %d 0 R >> >> >>",
			w, h, n+1, n+2)
		object("<< /Length %d >>\nstream\n%s\nendstream", len(draw), draw)
		data, filter, err := p.pdfPicture()
		if err != nil {
			return nil, err
		}
		object("<< /Type /XObject /Subtype /Image /Width %d /Height %d %s /Length %d >>\nstream\n%s\nendstream",
			b.W, b.H, filter, len(data), data)
	}
	start := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets)+1)
	for _, at := range offsets {
		fmt.Fprintf(&out, "%010d 00000 n \n", at)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R /Info 3 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets)+1, start)
	return out.Bytes(), nil
}

// pdfPicture packs the picture of a page, and tells how in the words of PDF.
func (p *Page) pdfPicture() ([]byte, string, error) {
	b := p.Bits()
	var buf bytes.Buffer
	if p.Mode == ModeBW {
		z, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
		if err != nil {
			return nil, "", err
		}
		line := make([]byte, (b.W+7)/8)
		for y := range b.H {
			clear(line)
			for x, v := range b.Pix[y*b.W : (y+1)*b.W] {
				line[x/8] |= v >> 7 << (7 - x%8)
			}
			z.Write(line)
		}
		err = z.Close()
		return buf.Bytes(), "/ColorSpace /DeviceGray /BitsPerComponent 1 /Filter /FlateDecode", err
	}
	space := "/DeviceRGB"
	if b.N == 1 {
		space = "/DeviceGray"
	}
	err := jpeg.Encode(&buf, b.image(false), &jpeg.Options{Quality: jpegQuality})
	return buf.Bytes(), "/ColorSpace " + space + " /BitsPerComponent 8 /Filter /DCTDecode", err
}
