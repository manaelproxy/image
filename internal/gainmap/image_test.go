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

// hugeImages returns images too large for the recovery values of 4 bytes
// per sample that Apply allocates where an int has the size it has here.
// An image.Rectangle is an image.Image without pixels, so none is
// allocated. The second exists only where an int is 32 bits, where it is a
// size that image/jpeg decodes: 1.2 GB as a colour image.
func hugeImages() []image.Image {
	m := []image.Image{image.Rect(0, 0, 1<<30, 1<<30)}
	if math.MaxInt == math.MaxInt32 {
		m = append(m, image.Rect(0, 0, 20000, 20000))
	}
	return m
}

// TestHugeImage checks that newRecovery returns an UnsupportedError of
// this package, rather than panic or return the error of hdrcolor, for a
// gain map too large for an int to count the bytes of its recovery
// values, and that Generate does the same for its accumulators.
func TestHugeImage(t *testing.T) {
	for _, m := range hugeImages() {
		t.Run(m.Bounds().String(), func(t *testing.T) {
			var ue UnsupportedError
			if _, err := newRecovery(m); !errors.As(err, &ue) {
				t.Errorf("newRecovery: got %v, want an UnsupportedError", err)
			}
		})
	}
	if err := checkBuffer(-1, 1, 1, math.MaxInt64); !errors.As(err, new(UnsupportedError)) {
		t.Errorf("checkBuffer(-1, 1, 1) = %v, want an UnsupportedError", err)
	}
	if err := checkBuffer(1, 1, 1, math.MaxInt64); err != nil {
		t.Errorf("checkBuffer(1, 1, 1) = %v, want nil", err)
	}
}
