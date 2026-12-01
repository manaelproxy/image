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
// the same after the test encoder writes it again. It starts from the
// test encoder's headers and from the codestreams of the fixtures, which
// cjxl wrote.
func FuzzParseHeaders(f *testing.F) {
	f.Add([]byte{0xff, 0x0a, 0b0001_0011, 0b0000_0111}, false)
	for _, h := range []*Headers{rich(), xyb(), gray()} {
		f.Add(encodeHeaders(h), false)
		f.Add(encodeHeaders(h), true)
	}
	codestreams, high := fixtureCodestreams(f)
	for i, cs := range codestreams {
		f.Add(cs, high[i])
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

// FuzzParseFrame checks that ParseFrame returns an error rather than
// panicking on the frames that follow valid headers, and that what it
// accepts is consistent: as many sections as the frame has, one after
// another within the codestream, a frame within the level, and a header
// that reads back the same after the test encoder writes it again.
func FuzzParseFrame(f *testing.F) {
	f.Add(append(append([]byte{}, thumbnail...), 0b0000_0001, 5<<2, 0, 1, 2, 3, 4, 5), false)
	for _, s := range sequences(f) {
		f.Add(s.in, false)
		f.Add(s.in, true)
	}
	codestreams, high := fixtureCodestreams(f)
	for i, cs := range codestreams {
		f.Add(cs, high[i])
	}
	f.Fuzz(func(t *testing.T, data []byte, high bool) {
		limits, level := level5, 5
		if high {
			limits, level = level10, 10
		}
		h, err := ParseHeaders(data, level)
		if err != nil {
			return
		}
		offset := h.Len
		for range 16 {
			fr, err := ParseFrame(data, offset, h, level)
			if err != nil {
				if fr != nil {
					t.Fatal("frame returned with an error")
				}
				return
			}
			d := &fr.Dimensions
			w, ht := uint64(d.UpsampledWidth), uint64(d.UpsampledHeight)
			if w == 0 || ht == 0 || w > limits.maxDimension || ht > limits.maxDimension || w*ht > limits.maxPixels {
				t.Fatalf("frame of %d×%d at level %d", w, ht, level)
			}
			if n := tocEntries(d, fr.Header.Passes.NumPasses); uint64(len(fr.Sections)) != n {
				t.Fatalf("%d sections, want %d", len(fr.Sections), n)
			}
			at := fr.Sections[0].Start
			if at <= offset {
				t.Fatalf("sections start at %d, the frame at %d", at, offset)
			}
			for _, s := range fr.Sections {
				if s.Start != at || s.End < s.Start {
					t.Fatalf("section %v after %d", s, at)
				}
				at = s.End
			}
			if fr.End != at || fr.End > len(data) {
				t.Fatalf("End %d after sections ending at %d, of %d bytes", fr.End, at, len(data))
			}

			image := h.Size
			if fr.Preview {
				image = *h.Metadata.Preview
			}
			var w2 bitWriter
			w2.frameHeader(&fr.Header, &h.Metadata, image)
			r := newBitReader(w2.b)
			again := readFrameHeader(r, &h.Metadata, image, fr.Preview)
			if r.err != nil {
				t.Fatalf("written again: %v", r.err)
			}
			if !reflect.DeepEqual(again, fr.Header) {
				t.Fatalf("written again:\n%+v\nwant\n%+v", again, fr.Header)
			}
			if fr.Header.IsLast {
				return
			}
			offset = fr.End
		}
	})
}
