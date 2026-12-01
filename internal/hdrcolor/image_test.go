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

package hdrcolor

import (
	"errors"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
)

// TestCheckBuffer checks the size check against the limits where an int
// is 32 bits and where it is 64 bits, on every platform.
func TestCheckBuffer(t *testing.T) {
	for _, tc := range []struct {
		w, h, size int
		ok32, ok64 bool
	}{
		{0, 0, SampleSize, true, true},
		{1, 1, SampleSize, true, true},
		// The last square image whose samples a 32-bit int counts, and
		// the first one that it does not.
		{13377, 13377, SampleSize, true, true},
		{13378, 13378, SampleSize, false, true},
		{20000, 20000, SampleSize, false, true},
		{1, math.MaxInt32, 1, true, true},
		{2, 1 << 30, 1, false, true},
		{1 << 30, 1 << 30, SampleSize, false, false},
		{math.MaxInt, math.MaxInt, SampleSize, false, false},
		{-1, 1, SampleSize, false, false},
		{1, -1, SampleSize, false, false},
	} {
		for _, l := range []struct {
			limit uint64
			ok    bool
		}{{math.MaxInt32, tc.ok32}, {math.MaxInt64, tc.ok64}} {
			err := CheckBuffer(tc.w, tc.h, tc.size, l.limit)
			var ue UnsupportedError
			switch {
			case l.ok && err != nil:
				t.Errorf("CheckBuffer(%d, %d, %d, %d) = %v, want nil", tc.w, tc.h, tc.size, l.limit, err)
			case !l.ok && !errors.As(err, &ue):
				t.Errorf("CheckBuffer(%d, %d, %d, %d) = %v, want an UnsupportedError", tc.w, tc.h, tc.size, l.limit, err)
			}
		}
	}
}

// hugeImages returns images too large for the buffers of 12 bytes per pixel
// that the conversions allocate where an int has the size it has here. An
// image.Rectangle is an image.Image without pixels, so none is allocated.
// The second exists only where an int is 32 bits, where it is a size that
// image/jpeg decodes: 400 MB as a grayscale image.
func hugeImages() []image.Image {
	m := []image.Image{image.Rect(0, 0, 1<<30, 1<<30)}
	if math.MaxInt == math.MaxInt32 {
		m = append(m, image.Rect(0, 0, 20000, 20000))
	}
	return m
}

// TestHugeImage checks that the functions that allocate an Image from the
// bounds of an image they are given return an UnsupportedError, rather
// than panic, for one too large for an int to count its bytes.
func TestHugeImage(t *testing.T) {
	for _, m := range hugeImages() {
		for name, f := range map[string]func() error{
			"FromSRGB": func() error { _, err := FromSRGB(m, BT709); return err },
			"FromPQ":   func() error { _, err := FromPQ(m, BT2100, ReferenceWhite); return err },
			"FromHLG":  func() error { _, err := FromHLG(m, BT2100, ReferenceWhite, 1000); return err },
		} {
			t.Run(name+"/"+m.Bounds().String(), func(t *testing.T) {
				var ue UnsupportedError
				if err := f(); !errors.As(err, &ue) {
					t.Errorf("got %v, want an UnsupportedError", err)
				}
			})
		}
	}
}

// TestNonFinite checks that a NaN or infinite sample is an error for every
// function that reads samples, and that the functions that change samples
// in place leave the image as it was.
func TestNonFinite(t *testing.T) {
	for _, bad := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		m := NewImage(image.Rect(-1, 2, 2, 4), DisplayP3)
		for i := range m.Pix {
			m.Pix[i] = float32(i) / 8
		}
		m.Pix[len(m.Pix)-2] = bad
		orig := slices.Clone(m.Pix)
		check := func(name string, err error) {
			t.Helper()
			if err == nil || !strings.Contains(err.Error(), "(1, 3) is not finite") {
				t.Errorf("%s with %g: %v, want an error at (1, 3)", name, bad, err)
			}
			if !slices.EqualFunc(m.Pix, orig, func(a, b float32) bool { return math.Float32bits(a) == math.Float32bits(b) }) {
				t.Fatalf("%s with %g changed the image", name, bad)
			}
		}
		check("ConvertPrimaries", ConvertPrimaries(m, BT2100))
		check("ConvertPrimaries to its own primaries", ConvertPrimaries(m, DisplayP3))
		check("ToneMap", ToneMap(m, 4))
		_, _, err := m.SRGB()
		check("SRGB", err)
		_, _, err = m.PQ(ReferenceWhite)
		check("PQ", err)
		_, _, err = m.HLG(ReferenceWhite, 1000)
		check("HLG", err)
	}

	// A finite sample that the conversion takes beyond float32 is an
	// error too, and leaves the image as it was.
	m := NewImage(image.Rect(0, 0, 2, 1), BT2100)
	copy(m.Pix, []float32{0.5, 0.5, 0.5, math.MaxFloat32, 0, 0})
	orig := slices.Clone(m.Pix)
	if err := ConvertPrimaries(m, BT709); err == nil || !slices.Equal(m.Pix, orig) || m.Primaries != BT2100 {
		t.Errorf("ConvertPrimaries of the greatest float32 red: %v, image %v", err, m.Pix)
	}
}
