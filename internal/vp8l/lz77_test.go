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

package vp8l

import (
	"fmt"
	"slices"
	"testing"
)

// prefixDecode is the decoding pseudocode of RFC 9649, Section 3.6.2.2.
func prefixDecode(code, extra uint32) uint32 {
	if code < 4 {
		return code + 1
	}
	extraBits := (code - 2) >> 1
	offset := (2 + (code & 1)) << extraBits
	return offset + extra + 1
}

func TestPrefixEncode(t *testing.T) {
	for v := uint32(1); v <= 1<<20; v++ {
		code, n, extra := prefixEncode(v)
		if code >= numDistanceCodes {
			t.Fatalf("prefixEncode(%d): code %d is out of range", v, code)
		}
		if want := (code - 2) >> 1; code >= 4 && n != want || code < 4 && n != 0 {
			t.Fatalf("prefixEncode(%d) = %d with %d extra bits", v, code, n)
		}
		if extra >= 1<<n {
			t.Fatalf("prefixEncode(%d): extra %d does not fit %d bits", v, extra, n)
		}
		if got := prefixDecode(code, extra); got != v {
			t.Fatalf("prefixEncode(%d) = (%d, %d), which decodes to %d", v, code, extra, got)
		}
	}
	// Table 4: the longest copy needs only the first 24 codes.
	if code, _, _ := prefixEncode(maxCopyLength); code != numLengthCodes-1 {
		t.Errorf("prefixEncode(%d) = %d, want %d", maxCopyLength, code, numLengthCodes-1)
	}
}

// decodeDistance is the distance mapping of RFC 9649, Section 3.6.2.2.1.
func decodeDistance(code uint32, width int) int {
	if code > numNeighbourCodes {
		return int(code) - numNeighbourCodes
	}
	o := neighbourOffsets[code-1]
	return max(int(o[0])+int(o[1])*width, 1)
}

func TestDistanceCode(t *testing.T) {
	for _, width := range []int{1, 2, 3, 7, 8, 9, 15, 16, 17, 100, 16384} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			for dist := 1; dist <= 10*width+20; dist++ {
				code := distanceCode(dist, width)
				if got := decodeDistance(code, width); got != dist {
					t.Fatalf("distanceCode(%d) = %d, which decodes to %d", dist, code, got)
				}
				// Every neighbourhood code that reaches dist must not be
				// smaller than the one chosen.
				for c := uint32(1); c < code && c <= numNeighbourCodes; c++ {
					o := neighbourOffsets[c-1]
					if int(o[0])+int(o[1])*width == dist {
						t.Fatalf("distanceCode(%d) = %d, but code %d also reaches it", dist, code, c)
					}
				}
			}
			if got := decodeDistance(distanceCode(maxDistance, width), width); got != maxDistance {
				t.Errorf("maxDistance decodes to %d", got)
			}
		})
	}
}

// TestBackwardReferences checks that the tokens reproduce the image.
func TestBackwardReferences(t *testing.T) {
	const width = 37
	argb := make([]uint32, width*50)
	r := uint32(1)
	for i := range argb {
		switch {
		case i%200 < 50:
			r = r*1664525 + 1013904223
			argb[i] = r >> 30
		case i%200 < 120:
			argb[i] = argb[i-width]
		default:
			argb[i] = 0xff00ff00
		}
	}
	tokens := backwardReferences(argb, width)
	var got []uint32
	copies := 0
	for _, tk := range tokens {
		switch tk.kind {
		case tokenLiteral:
			got = append(got, tk.value)
		case tokenCopy:
			copies++
			if tk.length < minCopyLength || tk.length > maxCopyLength {
				t.Fatalf("copy length %d", tk.length)
			}
			dist := decodeDistance(tk.value, width)
			for range tk.length {
				got = append(got, got[len(got)-dist])
			}
		default:
			t.Fatalf("token kind %d", tk.kind)
		}
	}
	if !slices.Equal(got, argb) {
		t.Fatal("tokens do not reproduce the image")
	}
	if copies == 0 {
		t.Error("no backward references found")
	}
}
