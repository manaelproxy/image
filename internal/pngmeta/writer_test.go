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
	"image/png"
	"io"
	"testing"
)

// TestCheck checks the forms and bounds that Check accepts.
func TestCheck(t *testing.T) {
	big := make([]byte, MaxSize+1)
	exif := func(n int) []byte { return append([]byte("II*\x00"), make([]byte, n-4)...) }
	tests := []struct {
		name           string
		icc, exif, xmp []byte
		want           error
	}{
		{"none", nil, nil, nil, nil},
		{"empty", []byte{}, []byte{}, []byte{}, nil},
		{"little-endian Exif", nil, []byte("II*\x00\x08\x00\x00\x00"), nil, nil},
		{"big-endian Exif", nil, []byte("MM\x00*\x00\x00\x00\x08"), nil, nil},
		{"Exif of only a byte-order mark", nil, []byte("MM\x00*"), nil, nil},
		{"XMP outside ASCII", nil, nil, []byte("<x>éあ</x>"), nil},
		{"16 MiB", make([]byte, MaxSize), exif(MaxSize), bytes.Repeat([]byte{'x'}, MaxSize), nil},
		{"Exif of JPEG's APP1 segment", nil, []byte("Exif\x00\x00II*\x00"), nil, FormatError("")},
		{"Exif with the wrong number", nil, []byte("II\x00*"), nil, FormatError("")},
		{"Exif with mixed byte orders", nil, []byte("IM*\x00"), nil, FormatError("")},
		{"short Exif", nil, []byte("II*"), nil, FormatError("")},
		{"XMP not UTF-8", nil, nil, []byte("a\xc3"), FormatError("")},
		{"XMP with a null byte", nil, nil, []byte("a\x00b"), FormatError("")},
		{"ICC profile beyond 16 MiB", big, nil, nil, UnsupportedError("")},
		{"Exif beyond 16 MiB", nil, exif(MaxSize + 1), nil, UnsupportedError("")},
		{"XMP beyond 16 MiB", nil, nil, bytes.Repeat([]byte{'x'}, MaxSize+1), UnsupportedError("")},
		{"invalid Exif beyond 16 MiB", nil, big, nil, UnsupportedError("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Check(tt.icc, tt.exif, tt.xmp)
			if !sameErrorType(err, tt.want) {
				t.Errorf("Check: %v (%T), want %T", err, err, tt.want)
			}
		})
	}
}

// TestProfileName checks the profile names that ProfileName accepts, and
// their bytes.
func TestProfileName(t *testing.T) {
	long := string(bytes.Repeat([]byte{'a'}, 79))
	for _, tt := range []struct {
		name string
		want []byte
	}{
		{"ICC profile", []byte("ICC profile")},
		{"a", []byte("a")},
		{long, []byte(long)},
		{"¡ÿ ~", []byte("\xa1\xff ~")},
	} {
		if got, err := ProfileName(tt.name); err != nil || !bytes.Equal(got, tt.want) {
			t.Errorf("ProfileName(%q) = %q, %v, want %q", tt.name, got, err, tt.want)
		}
	}
	for _, name := range []string{"", long + "a", " a", "a ", "a  b", "a\nb", "a b", "aĀ", "aあ", "\xff"} {
		if _, err := ProfileName(name); !sameErrorType(err, FormatError("")) {
			t.Errorf("ProfileName(%q): %v, want a FormatError", name, err)
		}
	}
}

// TestICCP checks that ICCP writes the profile name, the compression
// method 0 and the profile compressed with zlib, at the level given, and
// that ParseICCP reads it back.
func TestICCP(t *testing.T) {
	profile := bytes.Repeat([]byte("an ICC profile "), 200)
	sizes := map[png.CompressionLevel]int{}
	for _, l := range []png.CompressionLevel{png.DefaultCompression, png.NoCompression, png.BestSpeed, png.BestCompression} {
		data, err := ICCP("ICC profile", profile, l)
		if err != nil {
			t.Fatalf("ICCP at level %d: %v", l, err)
		}
		head := []byte("ICC profile\x00\x00")
		if !bytes.HasPrefix(data, head) {
			t.Fatalf("iCCP chunk at level %d starts %q, want %q", l, data[:len(head)], head)
		}
		zr, err := zlib.NewReader(bytes.NewReader(data[len(head):]))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := io.ReadAll(zr); err != nil || !bytes.Equal(got, profile) {
			t.Fatalf("zlib read the profile %q, %v at level %d", got, err, l)
		}
		name, got, err := ParseICCP(data)
		if err != nil || name != "ICC profile" || !bytes.Equal(got, profile) {
			t.Fatalf("ParseICCP returned %q, %d bytes, %v at level %d", name, len(got), err, l)
		}
		sizes[l] = len(data)
	}
	if sizes[png.NoCompression] <= len(profile) || sizes[png.BestCompression] >= sizes[png.NoCompression]/10 {
		t.Errorf("iCCP chunk sizes by compression level %v for a profile of %d bytes", sizes, len(profile))
	}
	name, got, err := ParseICCP(must(ICCP("é x", []byte{1}, png.DefaultCompression)))
	if err != nil || name != "é x" || !bytes.Equal(got, []byte{1}) {
		t.Errorf("ParseICCP of a Latin-1 profile name returned %q, %q, %v", name, got, err)
	}
	if _, err := ICCP("a  b", profile, png.DefaultCompression); !sameErrorType(err, FormatError("")) {
		t.Errorf("ICCP of an invalid profile name: %v, want a FormatError", err)
	}
}

// TestXMP checks the iTXt chunk that XMP writes, which Section 11.3.3.1,
// Table 21, recommends, and that ParseXMP reads it back.
func TestXMP(t *testing.T) {
	for _, xmp := range [][]byte{nil, []byte("<x:xmpmeta xmlns:x=\"adobe:ns:meta/\">é</x:xmpmeta>")} {
		data := XMP(xmp)
		want := append([]byte("XML:com.adobe.xmp\x00\x00\x00\x00\x00"), xmp...)
		if !bytes.Equal(data, want) {
			t.Errorf("XMP(%q) = %q, want %q", xmp, data, want)
		}
		got, ok, err := ParseXMP(data)
		if err != nil || !ok || !bytes.Equal(got, xmp) {
			t.Errorf("ParseXMP(%q) = %q, %v, %v", data, got, ok, err)
		}
	}
}
