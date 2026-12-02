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

package pngmeta

// FormatError reports that the data of a chunk is not valid, or that the
// metadata given to the writing functions cannot be written.
type FormatError string

func (e FormatError) Error() string { return "pngmeta: invalid format: " + string(e) }

// UnsupportedError reports that an item of metadata is larger than
// MaxSize.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "pngmeta: unsupported feature: " + string(e) }

// Chunk types of the metadata chunks, four bytes compared as a binary
// value, Section 5.3.
var (
	TypeICCP = [4]byte{'i', 'C', 'C', 'P'}
	TypeEXIf = [4]byte{'e', 'X', 'I', 'f'}
	TypeITXt = [4]byte{'i', 'T', 'X', 't'}
)

// XMPKeyword is the keyword of the iTXt chunk that holds XMP, Section
// 11.3.3.1, Table 21.
const XMPKeyword = "XML:com.adobe.xmp"

const (
	// MaxSize is the largest ICC profile, Exif or XMP that the package
	// writes or reads, 16 MiB, so that a small chunk cannot decompress to
	// an unbounded profile.
	MaxSize = 1 << 24

	// maxUint31 is the longest chunk data, Section 5.3.
	maxUint31 = 1<<31 - 1

	// maxKeyword is the longest profile name of an iCCP chunk, Section
	// 11.3.2.3, and keyword of an iTXt chunk, Section 11.3.3.1.
	maxKeyword = 79
)

// Exif byte-order marks, the first four bytes of the Exif profile of an
// eXIf chunk, Section 11.3.4.5.2: "II" for little-endian or "MM" for
// big-endian, then the number 42 as a uint16 in that byte order.
var (
	exifLittleEndian = []byte("II*\x00")
	exifBigEndian    = []byte("MM\x00*")
)

// printableLatin1 reports whether c is a character that a PNG keyword or
// profile name may hold, Sections 11.3.2.3 and 11.3.3.1: code points 0x20
// to 0x7E and 0xA1 to 0xFF.
func printableLatin1(c rune) bool {
	return c >= 0x20 && c <= 0x7e || c >= 0xa1 && c <= 0xff
}
