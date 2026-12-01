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
	"bytes"
	"io"
	"testing"
)

// TestScanJPEGLongestSegment checks that scanJPEG reads a segment of the
// largest length that its 16-bit field holds, ITU-T T.81, B.1.1.4, and
// returns io.ErrUnexpectedEOF for one cut short by a byte.
func TestScanJPEGLongestSegment(t *testing.T) {
	base := testBase(t, 16, 8)
	payload := append([]byte(xmpNamespace), bytes.Repeat([]byte{' '}, maxSegment-len(xmpNamespace))...)
	b := append(appendSegment(bytes.Clone(base[:2]), markerAPP1, "", payload), base[2:]...)
	img, err := scanJPEG(b)
	if err != nil || img.size != len(b) || len(img.xmp) != maxSegment-len(xmpNamespace) {
		t.Fatalf("scanJPEG: %v", err)
	}
	if _, err := scanJPEG(b[:2+2+0xffff-1]); err != io.ErrUnexpectedEOF {
		t.Errorf("scanJPEG of a segment cut short: %v, want io.ErrUnexpectedEOF", err)
	}
}
