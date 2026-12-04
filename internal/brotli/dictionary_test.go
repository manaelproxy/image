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

package brotli

import (
	"hash/crc32"
	"testing"
)

// TestDictionary checks the static dictionary against the length and
// CRC-32 check value of RFC 7932, Appendix A, and DICTSIZE of Section 8
// against that length.
func TestDictionary(t *testing.T) {
	if len(dictionary) != 122784 {
		t.Errorf("dictionary of %d bytes, want 122784", len(dictionary))
	}
	if got := crc32.ChecksumIEEE([]byte(dictionary)); got != 0x5136cb04 {
		t.Errorf("dictionary CRC-32 %#08x, want 0x5136cb04", got)
	}
	if size := doffset[24] + 24<<ndbits[24]; size != len(dictionary) {
		t.Errorf("DICTSIZE %d, want %d", size, len(dictionary))
	}
}

// TestTransforms checks the word transformations against the length and
// CRC-32 check value of the bytes that RFC 7932, Appendix B, makes of
// them: for each, its prefix and a zero byte, the number of its
// elementary transform, and its suffix and a zero byte.
func TestTransforms(t *testing.T) {
	var b []byte
	for _, tr := range transforms {
		b = append(b, tr.prefix...)
		b = append(b, 0, tr.elementary)
		b = append(b, tr.suffix...)
		b = append(b, 0)
	}
	if len(b) != 648 {
		t.Errorf("transforms serialised in %d bytes, want 648", len(b))
	}
	if got := crc32.ChecksumIEEE(b); got != 0x3d965f81 {
		t.Errorf("transforms CRC-32 %#08x, want 0x3d965f81", got)
	}
}

func TestDictionaryWord(t *testing.T) {
	// The first words of length 4 are "time", "down", "life", and of
	// length 5 at index 0 "these"; doffset[5] = 4 × 1024.
	for _, c := range []struct {
		length, wordID int
		want           string
	}{
		{4, 0, "time"},
		{4, 1, "down"},
		{4, 1<<10 + 0, "time "},    // transform 1, suffix " "
		{4, 9<<10 + 2, "Life"},     // transform 9, FermentFirst
		{4, 44<<10 + 1, "DOWN"},    // transform 44, FermentAll
		{4, 3<<10 + 0, "ime"},      // transform 3, OmitFirst1
		{4, 49<<10 + 0, "timing "}, // transform 49, OmitLast1 and "ing "
		{4, 54<<10 + 0, ""},        // transform 54, OmitFirst9 of 4 bytes
		{4, 64<<10 + 0, ""},        // transform 64, OmitLast9
		{4, 73<<10 + 1, " the down of the "},
		{4, 102<<10 + 0, " time"}, // transform 102, prefix "\xc2\xa0"
		{24, 31<<5 + 31, dictionary[len(dictionary)-24:] + ". "},
	} {
		got, ok := dictionaryWord(nil, c.length, c.wordID)
		if !ok || string(got) != c.want {
			t.Errorf("length %d, word %d: %q, %v; want %q", c.length, c.wordID, got, ok, c.want)
		}
	}
	for _, c := range []struct{ length, wordID int }{
		{3, 0}, {25, 0}, {4, 121 << 10}, {24, 121 << 5}, {4, 1 << 30},
	} {
		if _, ok := dictionaryWord(nil, c.length, c.wordID); ok {
			t.Errorf("length %d, word %d accepted", c.length, c.wordID)
		}
	}
}

// TestFerment follows the function Ferment of RFC 7932, Section 8, on
// one- to three-byte UTF-8 sequences and on sequences cut short.
func TestFerment(t *testing.T) {
	for _, c := range []struct {
		in, want string
		all      bool
	}{
		{"abc", "Abc", false},
		{"abc", "ABC", true},
		{"1a", "1A", true},
		{"éa", "Éa", false}, // 0xc3 0xa9 → 0xc3 0x89
		{"éa", "ÉA", true},
		{"\xe3\x81\x82x", "\xe3\x81\x87X", true}, // 0x82 ^ 5 = 0x87
		{"\xc3", "\xc3", true},
		{"\xe3\x81", "\xe3\x81", true},
	} {
		w := []byte(c.in)
		if c.all {
			for i := 0; i < len(w); {
				i += ferment(w, i)
			}
		} else {
			ferment(w, 0)
		}
		if string(w) != c.want {
			t.Errorf("ferment %q (all %v) = %q, want %q", c.in, c.all, w, c.want)
		}
	}
}
