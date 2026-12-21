package qr

import (
	"strings"
	"testing"
)

// The codes were checked by decoding them with macOS's QR reader; these
// tests guard the parts that are easy to break without noticing.

func TestVersionChoice(t *testing.T) {
	for _, tc := range []struct {
		n    int
		size int
	}{{1, 21}, {14, 21}, {15, 25}, {26, 25}, {27, 29}, {62, 33}, {84, 37}, {106, 41}} {
		c, err := Encode(strings.Repeat("a", tc.n))
		if err != nil {
			t.Fatalf("%d bytes: %v", tc.n, err)
		}
		if c.Size != tc.size || len(c.Modules) != tc.size {
			t.Errorf("%d bytes: size %d, want %d", tc.n, c.Size, tc.size)
		}
	}
	if _, err := Encode(strings.Repeat("a", 107)); err != ErrTooLong {
		t.Errorf("107 bytes: got %v, want ErrTooLong", err)
	}
}

func TestFinderPatterns(t *testing.T) {
	c, _ := Encode("http://192.168.1.23:54321/#k=0123456789abcdef0123456789abcdef")
	n := c.Size
	for _, corner := range [][2]int{{0, 0}, {n - 7, 0}, {0, n - 7}} {
		for dy := 0; dy < 7; dy++ {
			for dx := 0; dx < 7; dx++ {
				d := dx
				for _, v := range []int{dy, 6 - dx, 6 - dy} {
					if v < d {
						d = v
					}
				}
				want := d != 1 // dark ring, light ring, dark centre
				if c.Modules[corner[1]+dy][corner[0]+dx] != want {
					t.Fatalf("finder at %v wrong at %d,%d", corner, dx, dy)
				}
			}
		}
	}
	if !c.Modules[n-8][8] {
		t.Error("dark module missing")
	}
}

// Reed–Solomon check against the worked example in the standard (1-M,
// "01234567" in numeric mode).
func TestReedSolomon(t *testing.T) {
	data := []byte{0x10, 0x20, 0x0C, 0x56, 0x61, 0x80, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11}
	want := []byte{0xA5, 0x24, 0xD4, 0xC1, 0xED, 0x36, 0xC7, 0x87, 0x2C, 0x55}
	got := rsRemainder(data, rsDivisor(10))
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got % X, want % X", got, want)
		}
	}
}
