// Copyright (c) 2026 Yamagishi Kazutoshi <ykzts@desire.sh>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in all
// copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
// SOFTWARE.

package vp8l

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"testing"

	xvp8l "golang.org/x/image/vp8l"
)

// decodeAlpha decodes the output of EncodeAlpha with golang.org/x/image/vp8l
// as golang.org/x/image/webp decodes an 'ALPH' chunk: a VP8L header for the
// implicit dimensions is put in front of the image-stream, and the alpha
// values are read from the green channel, RFC 9649, Section 2.7.1.2.
func decodeAlpha(t *testing.T, stream []byte, width, height int) []uint8 {
	t.Helper()
	w := &bitWriter{}
	w.writeBits(signature, 8)
	w.writeBits(uint32(width-1), 14)
	w.writeBits(uint32(height-1), 14)
	w.writeBits(0, 1) // alpha_is_used
	w.writeBits(0, 3) // version_number
	m, err := xvp8l.Decode(io.MultiReader(bytes.NewReader(w.bytes()), bytes.NewReader(stream)))
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	pix := m.(*image.NRGBA).Pix
	alpha := make([]uint8, len(pix)/4)
	for i := range alpha {
		alpha[i] = pix[4*i+1]
	}
	return alpha
}

func alphaRoundTrip(t *testing.T, alpha []uint8, width, height int) []byte {
	t.Helper()
	stream, err := EncodeAlpha(alpha, width, height)
	if err != nil {
		t.Fatalf("EncodeAlpha: %v", err)
	}
	if got := decodeAlpha(t, stream, width, height); !bytes.Equal(got, alpha) {
		t.Fatal("decoded alpha differs")
	}
	return stream
}

// TestEncodeAlpha round-trips alpha planes with every number of distinct
// values that changes how the color indexing transform bundles pixels,
// and more than a palette holds, at widths that leave bundles partly
// filled.
func TestEncodeAlpha(t *testing.T) {
	for _, n := range []int{1, 2, 3, 4, 5, 16, 17, 256} {
		for _, w := range []int{1, 7, 9, 64} {
			t.Run(fmt.Sprintf("values%d-width%d", n, w), func(t *testing.T) {
				h := 13
				alpha := make([]uint8, w*h)
				for i := range alpha {
					x, y := i%w, i/w
					alpha[i] = uint8((x*7 + y*13 + x*y) % n * 255 / max(n-1, 1))
				}
				alphaRoundTrip(t, alpha, w, h)
			})
		}
	}
	t.Run("ramp", func(t *testing.T) {
		alpha := make([]uint8, 300*20)
		for i := range alpha {
			alpha[i] = uint8(i % 300 * 255 / 299)
		}
		stream := alphaRoundTrip(t, alpha, 300, 20)
		t.Logf("%d bytes for %d values", len(stream), len(alpha))
	})
	t.Run("max-width", func(t *testing.T) {
		alpha := make([]uint8, MaxDimension)
		for i := range alpha {
			alpha[i] = uint8(i >> 6)
		}
		alphaRoundTrip(t, alpha, MaxDimension, 1)
	})
}

func TestEncodeAlphaInvalid(t *testing.T) {
	for _, tc := range []struct {
		n, w, h int
	}{
		{0, 0, 1},
		{0, 1, 0},
		{MaxDimension + 1, MaxDimension + 1, 1},
		{3, 2, 2},
		{5, 2, 2},
	} {
		if _, err := EncodeAlpha(make([]uint8, tc.n), tc.w, tc.h); err == nil {
			t.Errorf("EncodeAlpha of %d values for %dx%d succeeded", tc.n, tc.w, tc.h)
		}
	}
}

func FuzzEncodeAlpha(f *testing.F) {
	f.Add(uint8(3), []byte{0, 0, 0, 255, 255, 255})
	f.Add(uint8(1), []byte{0x80})
	f.Fuzz(func(t *testing.T, width uint8, alpha []byte) {
		w := int(width)%64 + 1
		h := len(alpha) / w
		if h == 0 || h > 64 {
			return
		}
		alphaRoundTrip(t, alpha[:w*h], w, h)
	})
}
