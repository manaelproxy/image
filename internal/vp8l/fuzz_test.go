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
	"errors"
	"image"
	"io"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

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

// fuzzMaxPixels bounds the images that the fuzz targets decode, so that a
// header declaring a huge image does not slow the search down.
const fuzzMaxPixels = 1 << 20

func FuzzDecode(f *testing.F) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 64*64 {
			continue
		}
		data, err := Encode(c.Image)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	for _, m := range []image.Image{pattern(9, 5, 3, true), pattern(17, 6, 300, true), pattern(40, 2, 1, false)} {
		data, err := Encode(m)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add(predictorStream([]uint32{1, 2, 3, 4, 5, 6}, 3, 2, 2, []int{11}))
	f.Add(metaStream(10, 7, 2, []int{0, 2, 3, 2, 0, 1}, map[int]uint32{0: 1, 1: 2, 2: 3, 3: 4}, -1))
	f.Add(tokenStream(7, 5, 3, flatGroup(3), []token{{kind: tokenLiteral, value: 9}, {kind: tokenCacheIndex, value: 2}, {kind: tokenCopy, length: 30, value: 1}}))
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg, err := DecodeConfig(data)
		if err != nil {
			if _, err2 := Decode(data); err2 == nil {
				t.Fatalf("Decode succeeded where DecodeConfig failed: %v", err)
			}
			return
		}
		if cfg.Width*cfg.Height > fuzzMaxPixels {
			return
		}
		m, err := Decode(data)
		if err != nil {
			var fe FormatError
			var ue UnsupportedError
			if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) && !errors.As(err, &ue) {
				t.Fatalf("Decode: undocumented error %v", err)
			}
			return
		}
		if b := m.Bounds(); b.Dx() != cfg.Width || b.Dy() != cfg.Height || len(m.Pix) != 4*cfg.Width*cfg.Height {
			t.Fatalf("Decode returned %v with %d bytes, DecodeConfig %dx%d", b, len(m.Pix), cfg.Width, cfg.Height)
		}
	})
}

func FuzzDecodeAlpha(f *testing.F) {
	for _, n := range []int{1, 3, 17, 256} {
		alpha := make([]uint8, 11*7)
		for i := range alpha {
			alpha[i] = uint8(i * 37 % n)
		}
		stream, err := EncodeAlpha(alpha, 11, 7)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(uint16(11), uint16(7), stream)
	}
	f.Fuzz(func(t *testing.T, width, height uint16, data []byte) {
		w, h := int(width%MaxDimension)+1, int(height%MaxDimension)+1
		if w*h > fuzzMaxPixels {
			return
		}
		alpha, err := DecodeAlpha(data, w, h)
		if err == nil && len(alpha) != w*h {
			t.Fatalf("DecodeAlpha returned %d values for %dx%d", len(alpha), w, h)
		}
	})
}

func FuzzEncode(f *testing.F) {
	f.Add(uint8(3), []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	f.Add(uint8(1), []byte{0, 0, 0, 0})
	f.Add(uint8(16), bytes.Repeat([]byte{0xff, 0, 0x80, 0x7f}, 64))
	f.Fuzz(func(t *testing.T, width uint8, pix []byte) {
		w := int(width)%64 + 1
		h := len(pix) / 4 / w
		if h == 0 || h > 64 {
			return
		}
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		copy(m.Pix, pix)
		roundTrip(t, m)
	})
}
