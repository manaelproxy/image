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

package ultrahdr

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// TestGainMapSpanIntLimits checks where gainMapSpan locates the gain map
// image in a file of the largest size that an int of 32 bits holds, with
// offsets and lengths whose sums, in an int of 32 bits, would wrap around
// to within the file. The sizes fit in an int of 32 bits, so the 386 job
// in CI checks them where they are at its limit.
func TestGainMapSpanIntLimits(t *testing.T) {
	const n = math.MaxInt32
	const primarySize = 1<<30 + 100
	var fe FormatError

	// The primary image's XMP packet with the GainMap item's length, which
	// may not fit in an int of 32 bits, and the Primary item's padding.
	padded := func(padding, length int64) string {
		x := strings.Replace(imagetest.PrimaryXMP(0), `Item:Length="0"`, fmt.Sprintf(`Item:Length="%d"`, length), 1)
		return strings.Replace(x, `Item:Mime="image/jpeg"/>`, fmt.Sprintf(`Item:Mime="image/jpeg" Item:Padding="%d"/>`, padding), 1)
	}
	for _, tc := range []struct {
		xmp  string
		want span // the zero span for a FormatError
	}{
		{padded(0, n-primarySize), span{primarySize, n - primarySize}},
		{padded(100, n-primarySize-100), span{primarySize + 100, n - primarySize - 100}},
		{padded(0, n-primarySize+1), span{}},
		{padded(n, 1), span{}},
		// Lengths that wrap around in 32 bits, and the largest and one
		// more than the largest that gainMapSpan reads.
		{padded(0, 1<<32+1), span{}},
		{padded(1<<32-primarySize, 1), span{}},
		{padded(0, 1<<40), span{}},
		{padded(1<<40, 1), span{}},
		{padded(0, 1<<40+1), span{}},
	} {
		p, err := parseXMP([]byte(tc.xmp))
		if err != nil {
			t.Fatal(err)
		}
		s, found, err := p.gainMapSpan(primarySize, n)
		if tc.want == (span{}) {
			if !errors.As(err, &fe) {
				t.Errorf("gainMapSpan = %v, %t, %v, want a FormatError for\n%s", s, found, err, tc.xmp)
			}
		} else if err != nil || !found || s != tc.want {
			t.Errorf("gainMapSpan = %v, %t, %v, want %v for\n%s", s, found, err, tc.want, tc.xmp)
		}
	}
}
