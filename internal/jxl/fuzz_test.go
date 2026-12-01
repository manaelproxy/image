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

package jxl

import (
	"reflect"
	"testing"
)

// FuzzParseHeaders checks that ParseHeaders returns an error rather than
// panicking, and that what it accepts is within the level and reads back
// the same after the test encoder writes it again.
func FuzzParseHeaders(f *testing.F) {
	f.Add([]byte{0xff, 0x0a, 0b0001_0011, 0b0000_0111}, false)
	for _, h := range []*Headers{rich(), xyb(), gray()} {
		f.Add(encodeHeaders(h), false)
		f.Add(encodeHeaders(h), true)
	}
	f.Fuzz(func(t *testing.T, data []byte, high bool) {
		limits, level := level5, 5
		if high {
			limits, level = level10, 10
		}
		h, err := ParseHeaders(data, level)
		if err != nil {
			if h != nil {
				t.Fatal("headers returned with an error")
			}
			return
		}
		if h.Len < 3 || h.Len > len(data) {
			t.Fatalf("Len %d of %d bytes", h.Len, len(data))
		}
		w, ht := uint64(h.Size.Width), uint64(h.Size.Height)
		if w == 0 || ht == 0 || w > limits.maxDimension || ht > limits.maxDimension || w*ht > limits.maxPixels {
			t.Fatalf("size %v outside level %d", h.Size, level)
		}
		if uint32(len(h.Metadata.ExtraChannels)) > limits.maxExtraChannel {
			t.Fatalf("%d extra channels at level %d", len(h.Metadata.ExtraChannels), level)
		}
		again, err := ParseHeaders(encodeHeaders(h), level)
		if err != nil {
			t.Fatalf("written again: %v", err)
		}
		again.Len = h.Len
		if !reflect.DeepEqual(again, h) {
			t.Fatalf("written again:\n%+v\nwant\n%+v", again, h)
		}
	})
}
