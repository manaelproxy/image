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

import _ "embed"

// dictionary is the array DICT of the static dictionary, RFC 7932,
// Section 8, the 122,784 bytes given in hexadecimal in Appendix A.
//
//go:embed dictionary.bin
var dictionary string

// ndbits is NDBITS of RFC 7932, Appendix A: for each word length, the
// base-2 logarithm of the number of words of that length, which are 4 to
// 24 bytes long.
var ndbits = [25]uint8{
	0, 0, 0, 0, 10, 10, 11, 11, 10, 10,
	10, 10, 10, 9, 9, 8, 7, 7, 8, 7,
	7, 6, 6, 5, 5,
}

// doffset is DOFFSET of RFC 7932, Section 8: the offset in dictionary of
// the first word of each length, where the words of a length follow
// those of the length before.
var doffset = func() (d [25]int) {
	for l := range len(d) - 1 {
		n := 0
		if l >= 4 {
			n = 1 << ndbits[l]
		}
		d[l+1] = d[l] + l*n
	}
	return d
}()

// The elementary transforms of RFC 7932, Section 8, numbered as Appendix
// B numbers them to compute its check value: Identity, FermentFirst,
// FermentAll, OmitFirst1 to OmitFirst9 and OmitLast1 to OmitLast9.
const (
	identity = iota
	fermentFirst
	fermentAll
	omitFirst1
	omitFirst2
	omitFirst3
	omitFirst4
	omitFirst5
	omitFirst6
	omitFirst7
	omitFirst8
	omitFirst9
	omitLast1
	omitLast2
	omitLast3
	omitLast4
	omitLast5
	omitLast6
	omitLast7
	omitLast8
	omitLast9
)

// transform is a word transformation, RFC 7932, Section 8: prefix, the
// elementary transform of the word, and suffix.
type transform struct {
	prefix     string
	elementary uint8
	suffix     string
}

// transforms are the 121 word transformations of RFC 7932, Appendix B.
var transforms = [121]transform{
	{"", identity, ""},              // 0
	{"", identity, " "},             // 1
	{" ", identity, " "},            // 2
	{"", omitFirst1, ""},            // 3
	{"", fermentFirst, " "},         // 4
	{"", identity, " the "},         // 5
	{" ", identity, ""},             // 6
	{"s ", identity, " "},           // 7
	{"", identity, " of "},          // 8
	{"", fermentFirst, ""},          // 9
	{"", identity, " and "},         // 10
	{"", omitFirst2, ""},            // 11
	{"", omitLast1, ""},             // 12
	{", ", identity, " "},           // 13
	{"", identity, ", "},            // 14
	{" ", fermentFirst, " "},        // 15
	{"", identity, " in "},          // 16
	{"", identity, " to "},          // 17
	{"e ", identity, " "},           // 18
	{"", identity, "\""},            // 19
	{"", identity, "."},             // 20
	{"", identity, "\">"},           // 21
	{"", identity, "\n"},            // 22
	{"", omitLast3, ""},             // 23
	{"", identity, "]"},             // 24
	{"", identity, " for "},         // 25
	{"", omitFirst3, ""},            // 26
	{"", omitLast2, ""},             // 27
	{"", identity, " a "},           // 28
	{"", identity, " that "},        // 29
	{" ", fermentFirst, ""},         // 30
	{"", identity, ". "},            // 31
	{".", identity, ""},             // 32
	{" ", identity, ", "},           // 33
	{"", omitFirst4, ""},            // 34
	{"", identity, " with "},        // 35
	{"", identity, "'"},             // 36
	{"", identity, " from "},        // 37
	{"", identity, " by "},          // 38
	{"", omitFirst5, ""},            // 39
	{"", omitFirst6, ""},            // 40
	{" the ", identity, ""},         // 41
	{"", omitLast4, ""},             // 42
	{"", identity, ". The "},        // 43
	{"", fermentAll, ""},            // 44
	{"", identity, " on "},          // 45
	{"", identity, " as "},          // 46
	{"", identity, " is "},          // 47
	{"", omitLast7, ""},             // 48
	{"", omitLast1, "ing "},         // 49
	{"", identity, "\n\t"},          // 50
	{"", identity, ":"},             // 51
	{" ", identity, ". "},           // 52
	{"", identity, "ed "},           // 53
	{"", omitFirst9, ""},            // 54
	{"", omitFirst7, ""},            // 55
	{"", omitLast6, ""},             // 56
	{"", identity, "("},             // 57
	{"", fermentFirst, ", "},        // 58
	{"", omitLast8, ""},             // 59
	{"", identity, " at "},          // 60
	{"", identity, "ly "},           // 61
	{" the ", identity, " of "},     // 62
	{"", omitLast5, ""},             // 63
	{"", omitLast9, ""},             // 64
	{" ", fermentFirst, ", "},       // 65
	{"", fermentFirst, "\""},        // 66
	{".", identity, "("},            // 67
	{"", fermentAll, " "},           // 68
	{"", fermentFirst, "\">"},       // 69
	{"", identity, "=\""},           // 70
	{" ", identity, "."},            // 71
	{".com/", identity, ""},         // 72
	{" the ", identity, " of the "}, // 73
	{"", fermentFirst, "'"},         // 74
	{"", identity, ". This "},       // 75
	{"", identity, ","},             // 76
	{".", identity, " "},            // 77
	{"", fermentFirst, "("},         // 78
	{"", fermentFirst, "."},         // 79
	{"", identity, " not "},         // 80
	{" ", identity, "=\""},          // 81
	{"", identity, "er "},           // 82
	{" ", fermentAll, " "},          // 83
	{"", identity, "al "},           // 84
	{" ", fermentAll, ""},           // 85
	{"", identity, "='"},            // 86
	{"", fermentAll, "\""},          // 87
	{"", fermentFirst, ". "},        // 88
	{" ", identity, "("},            // 89
	{"", identity, "ful "},          // 90
	{" ", fermentFirst, ". "},       // 91
	{"", identity, "ive "},          // 92
	{"", identity, "less "},         // 93
	{"", fermentAll, "'"},           // 94
	{"", identity, "est "},          // 95
	{" ", fermentFirst, "."},        // 96
	{"", fermentAll, "\">"},         // 97
	{" ", identity, "='"},           // 98
	{"", fermentFirst, ","},         // 99
	{"", identity, "ize "},          // 100
	{"", fermentAll, "."},           // 101
	{"\xc2\xa0", identity, ""},      // 102
	{" ", identity, ","},            // 103
	{"", fermentFirst, "=\""},       // 104
	{"", fermentAll, "=\""},         // 105
	{"", identity, "ous "},          // 106
	{"", fermentAll, ", "},          // 107
	{"", fermentFirst, "='"},        // 108
	{" ", fermentFirst, ","},        // 109
	{" ", fermentAll, "=\""},        // 110
	{" ", fermentAll, ", "},         // 111
	{"", fermentAll, ","},           // 112
	{"", fermentAll, "("},           // 113
	{"", fermentAll, ". "},          // 114
	{" ", fermentAll, "."},          // 115
	{"", fermentAll, "='"},          // 116
	{" ", fermentAll, ". "},         // 117
	{" ", fermentFirst, "=\""},      // 118
	{" ", fermentAll, "='"},         // 119
	{" ", fermentFirst, "='"},       // 120
}

// dictionaryWord appends to dst the word of the static dictionary that a
// copy of length bytes at wordID past the largest distance allowed refers
// to, RFC 7932, Section 8: the word of that length at index wordID modulo
// the number of words of that length, transformed by the transform that
// the rest of wordID gives. It returns false when the copy length is not 4
// to 24, or the transform not one of the 121.
func dictionaryWord(dst []byte, length, wordID int) ([]byte, bool) {
	if length < 4 || length > 24 {
		return dst, false
	}
	n := ndbits[length]
	id := wordID >> n
	if id >= len(transforms) {
		return dst, false
	}
	index := wordID & (1<<n - 1)
	off := doffset[length] + index*length
	word := dictionary[off : off+length]
	t := &transforms[id]
	dst = append(dst, t.prefix...)
	start := len(dst)
	switch e := t.elementary; {
	case e >= omitLast1:
		dst = append(dst, word[:max(len(word)-int(e-omitLast1+1), 0)]...)
	case e >= omitFirst1:
		dst = append(dst, word[min(int(e-omitFirst1+1), len(word)):]...)
	default:
		dst = append(dst, word...)
		w := dst[start:]
		switch e {
		case fermentFirst:
			if len(w) > 0 {
				ferment(w, 0)
			}
		case fermentAll:
			for i := 0; i < len(w); {
				i += ferment(w, i)
			}
		}
	}
	return append(dst, t.suffix...), true
}

// ferment changes the case of the character of word at pos, as the
// function Ferment of RFC 7932, Section 8, does, and returns the number
// of bytes it takes in UTF-8: 1 for a byte below 192, whose ASCII
// lowercase letters become uppercase, 2 for a byte below 224, which
// flips bit 5 of the next byte, and 3 otherwise, which flips bits 0 and 2
// of the byte after the next.
func ferment(word []byte, pos int) int {
	switch c := word[pos]; {
	case c < 192:
		if c >= 'a' && c <= 'z' {
			word[pos] ^= 32
		}
		return 1
	case c < 224:
		if pos+1 < len(word) {
			word[pos+1] ^= 32
		}
		return 2
	}
	if pos+2 < len(word) {
		word[pos+2] ^= 5
	}
	return 3
}
