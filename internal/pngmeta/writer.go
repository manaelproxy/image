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

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"image/png"
	"unicode/utf8"
)

// Check checks an ICC profile, Exif and XMP that are to be written,
// before anything is: an empty item is not written, and is valid. Exif
// that does not start with a byte-order mark, "II*\x00" or "MM\x00*", and
// XMP that is not UTF-8 or holds a null byte, which the text of an iTXt
// chunk cannot, Section 11.3.3.4, return a FormatError; an item of more
// than MaxSize bytes returns an UnsupportedError.
func Check(iccProfile, exif, xmp []byte) error {
	for _, item := range []struct {
		name string
		data []byte
	}{{"ICC profile", iccProfile}, {"Exif", exif}, {"XMP", xmp}} {
		if len(item.data) > MaxSize {
			return UnsupportedError(fmt.Sprintf("%s of %d bytes, more than %d", item.name, len(item.data), MaxSize))
		}
	}
	// Section 11.3.4.5: the eXIf chunk holds the Exif profile without
	// the identifier code of JPEG's APP1 segment, so it starts with the
	// TIFF byte-order mark that Section 11.3.4.5.2 has a decoder check.
	// A caller that passes JPEG's form instead gets an error rather than
	// a datastream that decoders reject.
	if len(exif) != 0 && !hasByteOrderMark(exif) {
		return FormatError("Exif does not start with a byte-order mark, II*\\x00 or MM\\x00*")
	}
	if !utf8.Valid(xmp) {
		return FormatError("XMP is not valid UTF-8")
	}
	if bytes.IndexByte(xmp, 0) >= 0 {
		return FormatError("XMP holds a null byte")
	}
	return nil
}

// hasByteOrderMark reports whether exif starts with a byte-order mark.
func hasByteOrderMark(exif []byte) bool {
	return bytes.HasPrefix(exif, exifLittleEndian) || bytes.HasPrefix(exif, exifBigEndian)
}

// ProfileName returns the profile name s of an iCCP chunk, whose Latin-1
// characters a Go string holds, in the bytes of the chunk, or a
// FormatError for a name that Section 11.3.2.3 does not allow: one that
// is not 1 to 79 printable Latin-1 characters, code points U+0020 to
// U+007E and U+00A1 to U+00FF, or has leading, trailing or consecutive
// spaces.
func ProfileName(s string) ([]byte, error) {
	if !utf8.ValidString(s) {
		return nil, FormatError(fmt.Sprintf("iCCP profile name %q is not valid UTF-8", s))
	}
	b := make([]byte, 0, len(s))
	for _, r := range s {
		if !printableLatin1(r) {
			return nil, FormatError(fmt.Sprintf("iCCP profile name %q has the character %U, outside printable Latin-1", s, r))
		}
		b = append(b, byte(r))
	}
	if len(b) == 0 || len(b) > maxKeyword {
		return nil, FormatError(fmt.Sprintf("iCCP profile name %q of %d characters, not 1 to %d", s, len(b), maxKeyword))
	}
	if b[0] == ' ' || b[len(b)-1] == ' ' || bytes.Contains(b, []byte("  ")) {
		return nil, FormatError(fmt.Sprintf("iCCP profile name %q has leading, trailing or consecutive spaces", s))
	}
	return b, nil
}

// ICCP returns the data of the iCCP chunk of the profile name and the
// ICC profile, Section 11.3.2.3: the name, as ProfileName checks it, a
// null separator, the compression method 0 and the profile compressed
// into a zlib datastream, Section 10.3, at the zlib level that
// png.Encoder uses for level. It returns a FormatError for a chunk longer
// than 2^31-1 bytes, Section 5.3. It does not check the profile.
func ICCP(name string, profile []byte, level png.CompressionLevel) ([]byte, error) {
	b, err := ProfileName(name)
	if err != nil {
		return nil, err
	}
	buf := bytes.NewBuffer(append(b, 0, 0))
	zw, err := zlib.NewWriterLevel(buf, zlibLevel(level))
	if err != nil {
		return nil, err
	}
	// Writing to a bytes.Buffer does not fail.
	if _, err := zw.Write(profile); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > maxUint31 {
		return nil, FormatError(fmt.Sprintf("iCCP chunk of %d bytes, more than 2^31-1", buf.Len()))
	}
	return buf.Bytes(), nil
}

// zlibLevel returns the zlib compression level for the png compression
// level l, as png.Encoder chooses it for the image data.
func zlibLevel(l png.CompressionLevel) int {
	switch l {
	case png.NoCompression:
		return zlib.NoCompression
	case png.BestSpeed:
		return zlib.BestSpeed
	case png.BestCompression:
		return zlib.BestCompression
	}
	return zlib.DefaultCompression
}

// XMP returns the data of the iTXt chunk of the XMP packet xmp, as
// Section 11.3.3.1, Table 21, recommends it: the keyword XMPKeyword, the
// compression flag 0 for uncompressed text, the compression method 0,
// which Section 11.3.3.4 has an encoder set for uncompressed text, an
// empty language tag and translated keyword, and the packet as the text.
// The packet is the one that Check accepts, which the text can hold.
func XMP(xmp []byte) []byte {
	b := make([]byte, 0, len(XMPKeyword)+5+len(xmp))
	// Keyword, null separator, compression flag, compression method,
	// language tag and its null separator, translated keyword and its
	// null separator.
	b = append(b, XMPKeyword...)
	b = append(b, 0, 0, 0, 0, 0)
	return append(b, xmp...)
}
