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
	"math/bits"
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

// checkCode checks that lengths describe a complete prefix code no longer
// than maxLength, or a single symbol of length 1, over the symbols with a
// nonzero count, RFC 9649, Section 3.7.2.1.
func checkCode(t *testing.T, counts []uint32, lengths []uint8, maxLength int) {
	t.Helper()
	used := 0
	var kraft uint64 // In units of 2^-maxLength.
	for s, l := range lengths {
		if (counts[s] != 0) != (l != 0) {
			t.Fatalf("symbol %d: count %d, length %d", s, counts[s], l)
		}
		if int(l) > maxLength {
			t.Fatalf("symbol %d: length %d exceeds %d", s, l, maxLength)
		}
		if l != 0 {
			used++
			kraft += 1 << (maxLength - int(l))
		}
	}
	switch {
	case used == 1:
		for s, l := range lengths {
			if l != 0 && l != 1 {
				t.Fatalf("single symbol %d has length %d", s, l)
			}
		}
	case used > 1 && kraft != 1<<maxLength:
		t.Fatalf("code is not complete: Kraft sum %d/%d", kraft, uint64(1)<<maxLength)
	}
}

func TestHuffmanLengths(t *testing.T) {
	fib := make([]uint32, 40) // Fibonacci counts give the deepest trees.
	fib[0], fib[1] = 1, 1
	for i := 2; i < len(fib); i++ {
		fib[i] = fib[i-1] + fib[i-2]
	}
	r := uint32(7)
	random := make([]uint32, 2328)
	for i := range random {
		r = r*1664525 + 1013904223
		if r>>28 != 0 {
			random[i] = r >> (r >> 27)
		}
	}
	for name, counts := range map[string][]uint32{
		"empty":     make([]uint32, 256),
		"single":    {0, 0, 5, 0},
		"single-1":  {0, 1},
		"two":       {3, 0, 1},
		"equal":     {1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1},
		"fibonacci": fib,
		"random":    random,
		"skewed":    append(make([]uint32, 2000), append([]uint32{1 << 31}, fib[:30]...)...),
	} {
		for _, maxLength := range []int{maxCodeLengthCodeLength, maxCodeLength} {
			if len(counts) > 1<<maxLength {
				continue
			}
			t.Run(fmt.Sprintf("%s-%d", name, maxLength), func(t *testing.T) {
				checkCode(t, counts, huffmanLengths(counts, maxLength), maxLength)
			})
		}
	}
}

func TestCanonicalCodes(t *testing.T) {
	// The example of RFC 1951, Section 3.2.2: lengths (3, 3, 3, 3, 3, 2,
	// 4, 4) give the codes 010, 011, 100, 101, 110, 00, 1110, 1111.
	lengths := []uint8{3, 3, 3, 3, 3, 2, 4, 4}
	want := []uint16{0b010, 0b011, 0b100, 0b101, 0b110, 0b00, 0b1110, 0b1111}
	for s, c := range canonicalCodes(lengths) {
		if got := bits.Reverse16(c) >> (16 - lengths[s]); got != want[s] {
			t.Errorf("symbol %d: code %0*b, want %0*b", s, lengths[s], got, lengths[s], want[s])
		}
	}
}

// expandTokens decodes code-length symbols as RFC 9649, Section
// 3.7.2.1.2 does.
func expandTokens(tokens []codeLengthToken) []uint8 {
	var lengths []uint8
	prev := uint8(8)
	for _, tk := range tokens {
		switch tk.symbol {
		case repeatPrevious:
			for range 3 + int(tk.extra) {
				lengths = append(lengths, prev)
			}
		case repeatZero:
			lengths = append(lengths, make([]uint8, 3+int(tk.extra))...)
		case repeatZeroLong:
			lengths = append(lengths, make([]uint8, 11+int(tk.extra))...)
		default:
			lengths = append(lengths, tk.symbol)
			if tk.symbol != 0 {
				prev = tk.symbol
			}
		}
	}
	return lengths
}

func TestCodeLengthTokens(t *testing.T) {
	for name, lengths := range map[string][]uint8{
		"eights":      {8, 8, 8, 8, 8, 8, 8, 8, 8},
		"zeros":       make([]uint8, 300),
		"zero-runs":   {0, 0, 0, 5, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 5, 5, 5, 5, 0, 0, 5, 1, 1},
		"after-zeros": {3, 3, 0, 0, 0, 0, 3, 3, 3, 3, 3, 3, 3, 3},
		"mixed":       {1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 15, 15, 15, 15, 15, 15, 15},
	} {
		t.Run(name, func(t *testing.T) {
			tokens := codeLengthTokens(lengths)
			for _, tk := range tokens {
				if tk.symbol >= numCodeLengthCodes {
					t.Fatalf("symbol %d", tk.symbol)
				}
			}
			got := expandTokens(tokens)
			if !slices.Equal(got, lengths) {
				t.Fatalf("tokens %v expand to\n%v, want\n%v", tokens, got, lengths)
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

// TestCacheHistograms checks the histograms derived for each color cache
// size against those of the tokens with the cache applied.
func TestCacheHistograms(t *testing.T) {
	const width = 29
	argb := make([]uint32, width*31)
	r := uint32(3)
	for i := range argb {
		r = r*1664525 + 1013904223
		if r>>29 == 0 && i >= width {
			argb[i] = argb[i-width]
		} else {
			argb[i] = 0xff000000 | r>>27*0x010203
		}
	}
	tokens := backwardReferences(argb, width)
	base := histograms(tokens, 0)
	for cacheBits := 1; cacheBits <= maxCacheBits; cacheBits++ {
		got := cacheHistograms(base, tokens, argb, cacheBits)
		applied := slices.Clone(tokens)
		hits := 0
		walkColorCache(applied, argb, cacheBits, func(i int, k uint32) {
			applied[i] = token{kind: tokenCacheIndex, value: k}
			hits++
		})
		if hits == 0 {
			t.Fatalf("cache bits %d: no hits", cacheBits)
		}
		want := histograms(applied, cacheBits)
		for k := range want {
			if !slices.Equal(got[k], want[k]) {
				t.Errorf("cache bits %d, code %d: histograms differ", cacheBits, k)
			}
		}
	}
}
