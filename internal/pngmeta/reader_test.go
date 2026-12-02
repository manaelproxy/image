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
	"testing"
)

// TestParseICCPErrors checks the iCCP chunks that ParseICCP rejects.
func TestParseICCPErrors(t *testing.T) {
	profile := deflate([]byte("profile"))
	long := bytes.Repeat([]byte{'a'}, 80)
	tests := []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, FormatError("")},
		{"name not terminated", []byte("ICC profile"), FormatError("")},
		{"name of 80 bytes", cat(long, []byte{0, 0}, profile), FormatError("")},
		{"empty name", cat([]byte{0, 0}, profile), FormatError("")},
		{"leading space", cat([]byte(" a\x00\x00"), profile), FormatError("")},
		{"trailing space", cat([]byte("a \x00\x00"), profile), FormatError("")},
		{"consecutive spaces", cat([]byte("a  b\x00\x00"), profile), FormatError("")},
		{"control character", cat([]byte("a\nb\x00\x00"), profile), FormatError("")},
		{"no-break space", cat([]byte("a\xa0b\x00\x00"), profile), FormatError("")},
		{"no compression method", []byte("a\x00"), FormatError("")},
		{"compression method 1", cat([]byte("a\x00\x01"), profile), FormatError("")},
		{"no zlib datastream", []byte("a\x00\x00"), FormatError("")},
		{"truncated zlib datastream", cat([]byte("a\x00\x00"), profile[:len(profile)-1]), FormatError("")},
		{"wrong checksum", cat([]byte("a\x00\x00"), profile[:len(profile)-1], []byte{profile[len(profile)-1] ^ 1}), FormatError("")},
		{"data after the zlib datastream", cat([]byte("a\x00\x00"), profile, []byte{0}), FormatError("")},
		{"empty profile", cat([]byte("a\x00\x00"), deflate(nil)), FormatError("")},
		{"profile beyond 16 MiB", cat([]byte("a\x00\x00"), deflate(make([]byte, MaxSize+1))), UnsupportedError("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := ParseICCP(tt.data)
			if !sameErrorType(err, tt.want) {
				t.Errorf("ParseICCP: %v (%T), want %T", err, err, tt.want)
			}
		})
	}
	name, got, err := ParseICCP(cat(long[:79], []byte{0, 0}, deflate(make([]byte, MaxSize))))
	if err != nil || name != string(long[:79]) || len(got) != MaxSize {
		t.Errorf("ParseICCP of a name of 79 bytes and a profile of 16 MiB returned %q, %d bytes, %v", name, len(got), err)
	}
}

// TestParseEXIf checks the eXIf chunks that ParseEXIf accepts and
// rejects.
func TestParseEXIf(t *testing.T) {
	for _, data := range [][]byte{[]byte("II*\x00"), []byte("MM\x00*\x00\x00\x00\x08"), append([]byte("II*\x00"), make([]byte, MaxSize-4)...)} {
		if got, err := ParseEXIf(data); err != nil || !bytes.Equal(got, data) {
			t.Errorf("ParseEXIf of %d bytes: %d bytes, %v", len(data), len(got), err)
		}
	}
	for _, tt := range []struct {
		data []byte
		want error
	}{
		{nil, FormatError("")},
		{[]byte("II*"), FormatError("")},
		{[]byte("Exif\x00\x00II*\x00"), FormatError("")},
		{[]byte("MM*\x00"), FormatError("")},
		{append([]byte("II*\x00"), make([]byte, MaxSize-3)...), UnsupportedError("")},
	} {
		if _, err := ParseEXIf(tt.data); !sameErrorType(err, tt.want) {
			t.Errorf("ParseEXIf of %d bytes starting %q: %v, want %T", len(tt.data), tt.data[:min(len(tt.data), 8)], err, tt.want)
		}
	}
}

// TestParseXMP checks the iTXt chunks that ParseXMP reads, those of other
// keywords that it skips, and those that it rejects.
func TestParseXMP(t *testing.T) {
	xmp := []byte("<x:xmpmeta/>")
	key := []byte("XML:com.adobe.xmp\x00")
	for _, tt := range []struct {
		name string
		data []byte
		want []byte
	}{
		{"uncompressed", cat(key, []byte{0, 0, 0, 0}, xmp), xmp},
		{"uncompressed with any compression method", cat(key, []byte{0, 9, 0, 0}, xmp), xmp},
		{"language tag and translated keyword", cat(key, []byte{0, 0}, []byte("en\x00XMP\x00"), xmp), xmp},
		{"compressed", cat(key, []byte{1, 0, 0, 0}, deflate(xmp)), xmp},
		{"empty", cat(key, []byte{0, 0, 0, 0}), []byte{}},
		{"16 MiB", cat(key, []byte{0, 0, 0, 0}, make([]byte, MaxSize)), make([]byte, MaxSize)},
		{"16 MiB compressed", cat(key, []byte{1, 0, 0, 0}, deflate(make([]byte, MaxSize))), make([]byte, MaxSize)},
	} {
		got, ok, err := ParseXMP(tt.data)
		if err != nil || !ok || !bytes.Equal(got, tt.want) {
			t.Errorf("%s: ParseXMP returned %d bytes, %v, %v", tt.name, len(got), ok, err)
		}
	}
	for _, data := range [][]byte{
		[]byte("Title\x00\x00\x00\x00\x00a title"),
		[]byte("XML:com.adobe.xmp2\x00\x00\x00\x00\x00"),
		[]byte("xml:com.adobe.xmp\x00\x00\x00\x00\x00"),
		[]byte("Comment\x00\x07"),
	} {
		if got, ok, err := ParseXMP(data); err != nil || ok || got != nil {
			t.Errorf("ParseXMP(%q) = %q, %v, %v, want a chunk of another keyword", data, got, ok, err)
		}
	}
	long := bytes.Repeat([]byte{'a'}, 80)
	for _, tt := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, FormatError("")},
		{"keyword not terminated", []byte("XML:com.adobe.xmp"), FormatError("")},
		{"keyword of 80 bytes", cat(long, []byte{0, 0, 0, 0, 0}), FormatError("")},
		{"empty keyword", []byte("\x00\x00\x00\x00\x00"), FormatError("")},
		{"keyword with a leading space", []byte(" XMP\x00\x00\x00\x00\x00"), FormatError("")},
		{"keyword with a control character", []byte("X\tP\x00\x00\x00\x00\x00"), FormatError("")},
		{"no compression flag", key, FormatError("")},
		{"no compression method", cat(key, []byte{0}), FormatError("")},
		{"compression flag 2", cat(key, []byte{2, 0, 0, 0}, xmp), FormatError("")},
		{"compression method 1", cat(key, []byte{1, 1, 0, 0}, deflate(xmp)), FormatError("")},
		{"language tag not terminated", cat(key, []byte{0, 0}, []byte("en")), FormatError("")},
		{"translated keyword not terminated", cat(key, []byte{0, 0, 0}, []byte("XMP")), FormatError("")},
		{"compressed text not zlib", cat(key, []byte{1, 0, 0, 0}, xmp), FormatError("")},
		{"compressed text with data after it", cat(key, []byte{1, 0, 0, 0}, deflate(xmp), []byte{0}), FormatError("")},
		{"text beyond 16 MiB", cat(key, []byte{0, 0, 0, 0}, make([]byte, MaxSize+1)), UnsupportedError("")},
		{"compressed text beyond 16 MiB", cat(key, []byte{1, 0, 0, 0}, deflate(make([]byte, MaxSize+1))), UnsupportedError("")},
	} {
		if _, _, err := ParseXMP(tt.data); !sameErrorType(err, tt.want) {
			t.Errorf("%s: ParseXMP: %v (%T), want %T", tt.name, err, err, tt.want)
		}
	}
}
