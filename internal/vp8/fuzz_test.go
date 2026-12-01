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

package vp8

import (
	"errors"
	"image"
	"io"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// fuzzMaxPixels bounds the frames FuzzDecode decodes, so that it spends
// its time on the bitstream rather than on allocating large frames.
const fuzzMaxPixels = 1 << 20

func FuzzDecode(f *testing.F) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() > 64*64 {
			continue
		}
		frame, err := Encode(c.Image, 60)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(frame)
	}
	for seed := range uint64(6) {
		f.Add(writeTestFrame(randomFrame(&testRNG{s: seed + 300}, 33, 20)))
	}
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
			if err != io.ErrUnexpectedEOF && !errors.As(err, &fe) {
				t.Fatalf("Decode: undocumented error %v", err)
			}
			return
		}
		if m.Bounds() != image.Rect(0, 0, cfg.Width, cfg.Height) {
			t.Fatalf("Decode returned %v, DecodeConfig %dx%d", m.Bounds(), cfg.Width, cfg.Height)
		}
	})
}

// FuzzReconstruction checks the property of TestReconstruction on images
// of arbitrary size and content.
func FuzzReconstruction(f *testing.F) {
	f.Add(uint8(1), uint8(1), uint8(0), uint64(1))
	f.Add(uint8(33), uint8(17), uint8(64), uint64(2))
	f.Add(uint8(48), uint8(48), uint8(127), uint64(3))
	f.Fuzz(func(t *testing.T, w, h, q uint8, seed uint64) {
		if w == 0 || h == 0 {
			return
		}
		m := image.NewNRGBA(image.Rect(0, 0, int(w), int(h)))
		for i := range m.Pix {
			// A xorshift generator, with runs of equal values so that
			// some blocks quantize to zero.
			seed ^= seed << 13
			seed ^= seed >> 7
			seed ^= seed << 17
			if seed%4 != 0 && i >= 4 {
				m.Pix[i] = m.Pix[i-4]
			} else {
				m.Pix[i] = uint8(seed >> 32)
			}
		}
		frame, e := encodeWith(t, m, params{qIndex: int(q) % 128})
		if err := imagetest.CompareYCbCr(decode(t, frame), e.reconstruction()); err != nil {
			t.Error(err)
		}
	})
}
