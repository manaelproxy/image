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

package jxlcontainer

import (
	"io"
	"testing"
)

func TestDetect(t *testing.T) {
	tests := []struct {
		b    []byte
		kind Kind
		err  error
	}{
		{codestream, Naked, nil},
		{head, Boxed, nil},
		{[]byte{0xff}, 0, io.ErrUnexpectedEOF},
		{containerSignature[:11], 0, io.ErrUnexpectedEOF},
		{nil, 0, io.ErrUnexpectedEOF},
		{[]byte{0xff, 0xd8}, 0, FormatError("not a JPEG XL file")},
		{[]byte{0, 0, 0, 0x0c, 'f', 't', 'y', 'p'}, 0, FormatError("not a JPEG XL file")},
	}
	for _, tt := range tests {
		kind, err := Detect(tt.b)
		if kind != tt.kind || err != tt.err {
			t.Errorf("Detect(%x) = %v, %v, want %v, %v", tt.b, kind, err, tt.kind, tt.err)
		}
	}
}
