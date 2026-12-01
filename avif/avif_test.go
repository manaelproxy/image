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

package avif

import (
	"errors"
	"testing"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// TestConvertError checks that the internal packages' errors are
// returned as the package's own types, and other errors as they are.
func TestConvertError(t *testing.T) {
	other := errors.New("other")
	for _, tc := range []struct{ in, want error }{
		{av1.FormatError("a"), FormatError("a")},
		{heif.FormatError("b"), FormatError("b")},
		{av1.UnsupportedError("c"), UnsupportedError("c")},
		{heif.UnsupportedError("d"), UnsupportedError("d")},
		{ycbcr.UnsupportedError("e"), UnsupportedError("e")},
		{other, other},
		{nil, nil},
	} {
		if got := convertError(tc.in); got != tc.want {
			t.Errorf("convertError(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
