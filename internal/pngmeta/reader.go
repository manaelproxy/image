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
	"io"
	"unicode/utf8"
)

// ParseICCP returns the profile name and the ICC profile of the data of
// an iCCP chunk, Section 11.3.2.3: a profile name of 1 to 79 bytes, a
// null separator, the compression method 0 and a zlib datastream, Section
// 10.3, that decompresses to the profile, which is not empty and ends the
// chunk. The name is returned as a Go string of its Latin-1 characters.
func ParseICCP(data []byte) (name string, profile []byte, err error) {
	sep := bytes.IndexByte(data[:min(len(data), maxKeyword+1)], 0)
	if sep < 0 {
		return "", nil, FormatError("iCCP profile name is not terminated within 79 bytes")
	}
	if name, err = profileName(data[:sep]); err != nil {
		return "", nil, err
	}
	rest := data[sep+1:]
	if len(rest) == 0 {
		return "", nil, FormatError("iCCP chunk without a compression method")
	}
	if rest[0] != 0 {
		return "", nil, FormatError(fmt.Sprintf("iCCP compression method %d", rest[0]))
	}
	if profile, err = inflate("iCCP", "profile", rest[1:]); err != nil {
		return "", nil, err
	}
	if len(profile) == 0 {
		return "", nil, FormatError("iCCP chunk with an empty profile")
	}
	return name, profile, nil
}

// profileName returns the profile name of an iCCP chunk, Section
// 11.3.2.3, as a Go string: 1 to 79 printable Latin-1 characters, without
// leading, trailing or consecutive spaces.
func profileName(b []byte) (string, error) {
	if len(b) == 0 {
		return "", FormatError("empty iCCP profile name")
	}
	if b[0] == ' ' || b[len(b)-1] == ' ' || bytes.Contains(b, []byte("  ")) {
		return "", FormatError(fmt.Sprintf("iCCP profile name %q has leading, trailing or consecutive spaces", b))
	}
	r := make([]byte, 0, 2*len(b))
	for _, c := range b {
		if !printableLatin1(rune(c)) {
			return "", FormatError(fmt.Sprintf("iCCP profile name %q has a byte 0x%02x", b, c))
		}
		r = utf8.AppendRune(r, rune(c))
	}
	return string(r), nil
}

// ParseEXIf returns the Exif profile of the data of an eXIf chunk,
// Section 11.3.4.5, which is the data itself. It returns a FormatError
// for data that does not start with a byte-order mark, "II*\x00" or
// "MM\x00*", which Section 11.3.4.5.2 has a decoder check, and an
// UnsupportedError for more than MaxSize bytes.
func ParseEXIf(data []byte) ([]byte, error) {
	if len(data) > MaxSize {
		return nil, UnsupportedError(fmt.Sprintf("Exif of %d bytes, more than %d", len(data), MaxSize))
	}
	if !hasByteOrderMark(data) {
		return nil, FormatError("eXIf chunk does not start with a byte-order mark, II*\\x00 or MM\\x00*")
	}
	return data, nil
}

// ParseXMP returns the text of the data of an iTXt chunk, Section
// 11.3.3.4, and true when its keyword is XMPKeyword, and false for any
// other keyword, whose chunk is not read further. The chunk is a keyword
// of 1 to 79 bytes, as Section 11.3.3.1 allows it, a null separator, the
// compression flag, 0 or 1, the compression method, a language tag and a
// translated keyword, each ended by a null separator, and the text, which
// for the compression flag 1 is a zlib datastream of compression method
// 0 that ends the chunk. The text is returned as it is coded, without a
// check that it is UTF-8; it is an UnsupportedError for it to be more
// than MaxSize bytes, decompressed.
func ParseXMP(data []byte) ([]byte, bool, error) {
	sep := bytes.IndexByte(data[:min(len(data), maxKeyword+1)], 0)
	if sep < 0 {
		return nil, false, FormatError("iTXt keyword is not terminated within 79 bytes")
	}
	if err := checkKeyword(data[:sep]); err != nil {
		return nil, false, err
	}
	if string(data[:sep]) != XMPKeyword {
		return nil, false, nil
	}
	rest := data[sep+1:]
	if len(rest) < 2 {
		return nil, false, FormatError("iTXt chunk without a compression flag and method")
	}
	flag, method := rest[0], rest[1]
	if flag > 1 {
		return nil, false, FormatError(fmt.Sprintf("iTXt compression flag %d", flag))
	}
	// Section 11.3.3.4: a decoder ignores the compression method of
	// uncompressed text.
	if flag == 1 && method != 0 {
		return nil, false, FormatError(fmt.Sprintf("iTXt compression method %d", method))
	}
	rest = rest[2:]
	// The language tag and the translated keyword.
	for _, field := range [...]string{"language tag", "translated keyword"} {
		i := bytes.IndexByte(rest, 0)
		if i < 0 {
			return nil, false, FormatError("iTXt " + field + " is not terminated")
		}
		rest = rest[i+1:]
	}
	if flag == 0 {
		if len(rest) > MaxSize {
			return nil, false, UnsupportedError(fmt.Sprintf("XMP of %d bytes, more than %d", len(rest), MaxSize))
		}
		return rest, true, nil
	}
	text, err := inflate("iTXt", "text", rest)
	if err != nil {
		return nil, false, err
	}
	return text, true, nil
}

// checkKeyword checks a keyword of an iTXt chunk, Section 11.3.3.1: 1 to
// 79 printable Latin-1 characters, without leading, trailing or
// consecutive spaces. Its length is checked by the caller.
func checkKeyword(b []byte) error {
	if len(b) == 0 {
		return FormatError("empty iTXt keyword")
	}
	if b[0] == ' ' || b[len(b)-1] == ' ' || bytes.Contains(b, []byte("  ")) {
		return FormatError(fmt.Sprintf("iTXt keyword %q has leading, trailing or consecutive spaces", b))
	}
	for _, c := range b {
		if !printableLatin1(rune(c)) {
			return FormatError(fmt.Sprintf("iTXt keyword %q has a byte 0x%02x", b, c))
		}
	}
	return nil
}

// inflate returns the decompressed data of the zlib datastream b, Section
// 10.3, that ends a chunk of type t and holds its field what, or an
// UnsupportedError for more than MaxSize bytes, which it decompresses no
// further than one byte past.
func inflate(t, what string, b []byte) ([]byte, error) {
	br := bytes.NewReader(b)
	zr, err := zlib.NewReader(br)
	if err != nil {
		return nil, FormatError(fmt.Sprintf("%s %s: %v", t, what, eof(err)))
	}
	out, err := io.ReadAll(io.LimitReader(zr, MaxSize+1))
	if err != nil {
		return nil, FormatError(fmt.Sprintf("%s %s: %v", t, what, eof(err)))
	}
	if len(out) > MaxSize {
		return nil, UnsupportedError(fmt.Sprintf("%s %s of more than %d bytes", t, what, MaxSize))
	}
	// The zlib datastream ends with its checksum, which zlib.Reader
	// checks when it reaches it; the chunk ends there too.
	if err := zr.Close(); err != nil {
		return nil, FormatError(fmt.Sprintf("%s %s: %v", t, what, err))
	}
	if br.Len() != 0 {
		return nil, FormatError(fmt.Sprintf("%s chunk has data after its zlib datastream", t))
	}
	return out, nil
}

// eof turns io.EOF, which zlib.Reader returns for a datastream that ends
// before its header, into io.ErrUnexpectedEOF.
func eof(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
