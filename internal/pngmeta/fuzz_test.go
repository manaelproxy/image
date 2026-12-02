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
	"errors"
	"image/png"
	"testing"
)

// FuzzParse reads data as the data of an iCCP, an eXIf and an iTXt
// chunk, and checks that each parser returns a FormatError or an
// UnsupportedError for what it rejects, and that what it reads is written
// back by the writing functions and read again unchanged.
func FuzzParse(f *testing.F) {
	f.Add(must(ICCP("ICC profile", []byte("a profile"), png.DefaultCompression)))
	f.Add([]byte("MM\x00*\x00\x00\x00\x08\x00\x00"))
	f.Add(XMP([]byte("<x:xmpmeta/>")))
	f.Add(cat([]byte("XML:com.adobe.xmp\x00\x01\x00en\x00XMP\x00"), deflate([]byte("<x:xmpmeta/>"))))
	f.Add([]byte("Title\x00\x00\x00\x00\x00a title"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if name, profile, err := ParseICCP(data); err != nil {
			checkError(t, "ParseICCP", err)
		} else {
			b, err := ICCP(name, profile, png.BestSpeed)
			if err != nil {
				t.Fatalf("ICCP of what ParseICCP read: %v", err)
			}
			if n, p, err := ParseICCP(b); err != nil || n != name || !bytes.Equal(p, profile) {
				t.Fatalf("ParseICCP of what ICCP wrote returned %q, %q, %v, want %q, %q", n, p, err, name, profile)
			}
		}
		if exif, err := ParseEXIf(data); err != nil {
			checkError(t, "ParseEXIf", err)
		} else if err := Check(nil, exif, nil); err != nil {
			t.Fatalf("Check of what ParseEXIf read: %v", err)
		}
		xmp, ok, err := ParseXMP(data)
		if err != nil {
			checkError(t, "ParseXMP", err)
			return
		}
		if !ok {
			return
		}
		// The text is returned as it is coded, so only text that Check
		// accepts is written again.
		if Check(nil, nil, xmp) != nil {
			return
		}
		if got, ok, err := ParseXMP(XMP(xmp)); err != nil || !ok || !bytes.Equal(got, xmp) {
			t.Fatalf("ParseXMP of what XMP wrote returned %q, %v, %v, want %q", got, ok, err, xmp)
		}
	})
}

// checkError checks that err, which the parser named fn returned, is a
// FormatError or an UnsupportedError.
func checkError(t *testing.T, fn string, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if !errors.As(err, &fe) && !errors.As(err, &ue) {
		t.Fatalf("%s: %v (%T), want a FormatError or an UnsupportedError", fn, err, err)
	}
}
