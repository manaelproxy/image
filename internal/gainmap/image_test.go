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

package gainmap

import (
	"errors"
	"image"
	"math"
	"testing"
)

// TestCheckBuffer checks the size check against the limits where an int
// is 32 bits and where it is 64 bits, on every platform.
func TestCheckBuffer(t *testing.T) {
	for _, tc := range []struct {
		w, h, size int
		ok32, ok64 bool
	}{
		{0, 0, sampleSize, true, true},
		{1, 1, sampleSize, true, true},
		// The last square image whose samples a 32-bit int counts, and
		// the first one that it does not.
		{13377, 13377, sampleSize, true, true},
		{13378, 13378, sampleSize, false, true},
		{20000, 20000, sampleSize, false, true},
		{1, math.MaxInt32, 1, true, true},
		{2, 1 << 30, 1, false, true},
		{1 << 30, 1 << 30, sampleSize, false, false},
		{math.MaxInt, math.MaxInt, sampleSize, false, false},
		{-1, 1, sampleSize, false, false},
		{1, -1, sampleSize, false, false},
	} {
		for _, l := range []struct {
			limit uint64
			ok    bool
		}{{math.MaxInt32, tc.ok32}, {math.MaxInt64, tc.ok64}} {
			err := checkBuffer(tc.w, tc.h, tc.size, l.limit)
			var ue UnsupportedError
			switch {
			case l.ok && err != nil:
				t.Errorf("checkBuffer(%d, %d, %d, %d) = %v, want nil", tc.w, tc.h, tc.size, l.limit, err)
			case !l.ok && !errors.As(err, &ue):
				t.Errorf("checkBuffer(%d, %d, %d, %d) = %v, want an UnsupportedError", tc.w, tc.h, tc.size, l.limit, err)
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

// TestHugeImage checks that the functions that allocate an Image or the
// recovery values from the bounds of an image they are given return an
// UnsupportedError, rather than panic, for one too large for an int to
// count its bytes.
func TestHugeImage(t *testing.T) {
	for _, m := range hugeImages() {
		for name, f := range map[string]func() error{
			"FromSRGB": func() error { _, err := FromSRGB(m, BT709); return err },
			"FromPQ":   func() error { _, err := FromPQ(m, BT2100, ReferenceWhite); return err },
			"FromHLG":  func() error { _, err := FromHLG(m, BT2100, ReferenceWhite, 1000); return err },
			"newRecovery": func() error {
				_, err := newRecovery(m)
				return err
			},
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
