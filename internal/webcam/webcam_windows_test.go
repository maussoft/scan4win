package webcam

import "testing"

// TestList asks Windows, which may have no webcams. It does not turn one on.
func TestList(t *testing.T) {
	found, err := List()
	t.Log(found, err)
}

func TestCopy(t *testing.T) {
	// Two rows of two pixels, with room behind them.
	data := []byte{1, 2, 3, 0, 4, 5, 6, 0, 99, 99, 99, 99, 7, 8, 9, 0, 10, 11, 12, 0, 99, 99, 99, 99}
	f := format{w: 2, h: 2}
	if b := f.copy(&data[0], 12); string(b.Pix) != "\x03\x02\x01\x06\x05\x04\x09\x08\x07\x0c\x0b\x0a" {
		t.Errorf("from the top down: %v", b.Pix)
	}
	if b := f.copy(&data[12], -12); string(b.Pix) != "\x09\x08\x07\x0c\x0b\x0a\x03\x02\x01\x06\x05\x04" {
		t.Errorf("from the bottom up: %v", b.Pix)
	}
}
