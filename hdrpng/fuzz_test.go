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

package hdrpng

import (
	"bytes"
	"errors"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"manael.org/x/image/internal/apngtest"
)

// fuzzMaxPixels bounds the images that checkDecode decodes, by the size
// that png.DecodeConfig reads from their IHDR chunk, so that a few bytes
// declaring a large image do not stall the fuzzer or make it run out of
// memory.
const fuzzMaxPixels = 1 << 16

// FuzzDecode checks that Decode and DecodeConfig return a documented
// error for arbitrary bytes, or what they document: the pixels that
// png.Decode returns, the configuration that png.DecodeConfig returns, the
// same colour chunks from both, and a colour space that Linear converts
// or rejects with an error.
func FuzzDecode(f *testing.F) {
	for _, c := range apngtest.FormatCases() {
		b, _ := testFile(c.Format, c.TRNS, pqChunk, mdcvChunk, clliChunk)
		f.Add(b)
	}
	b, _ := testFile(rgb16, false, hlgChunk, mdcvChunk, clliChunk, iccpChunk("a b", testICC), srgbChunk, gamaChunk, chrmChunk)
	f.Add(b)
	b, _ = testFile(apngtest.Format{ColorType: 3, Depth: 4}, true, srgbChunk, gamaChunk)
	f.Add(b)
	files, _ := filepath.Glob(filepath.Join("testdata", "*.png"))
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(checkDecode)
}

// checkError fails unless err is one that Decode documents.
func checkError(t *testing.T, what string, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if !errors.As(err, &fe) && !errors.As(err, &ue) && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("%s: undocumented error %v (%T)", what, err, err)
	}
}

func checkDecode(t *testing.T, data []byte) {
	wc, werr := png.DecodeConfig(bytes.NewReader(data))
	if werr == nil && wc.Width*wc.Height > fuzzMaxPixels {
		return
	}
	c, cerr := DecodeConfig(bytes.NewReader(data))
	m, err := Decode(bytes.NewReader(data))
	if cerr != nil {
		checkError(t, "DecodeConfig", cerr)
		if err == nil {
			t.Fatalf("Decode succeeded, DecodeConfig failed: %v", cerr)
		}
	}
	if err != nil {
		checkError(t, "Decode", err)
		return
	}
	// Decode reads only what png.Decode reads, so it succeeds only where
	// png.Decode does, with the same image; it rejects more, as its
	// documentation says.
	want, perr := png.Decode(bytes.NewReader(data))
	if perr != nil {
		t.Fatalf("Decode succeeded, png.Decode failed: %v", perr)
	}
	if !reflect.DeepEqual(m.Pixels, want) {
		t.Fatalf("Pixels %T %v are not the %T %v that png.Decode returns", m.Pixels, m.Pixels.Bounds(), want, want.Bounds())
	}
	if werr != nil || !reflect.DeepEqual(c.Config, wc) || !reflect.DeepEqual(c.Color, m.Color) {
		t.Fatalf("DecodeConfig returned %+v, %v, want %+v, %v with %+v", c, cerr, wc, werr, m.Color)
	}
	if m.Color.MasteringDisplay != nil && m.Color.CICP == nil {
		t.Fatal("mDCV without cICP")
	}
	_, tf, serr := m.Color.Space()
	l, lerr := m.Linear(ReferenceWhite, DefaultHLGPeak)
	if serr != nil {
		checkError(t, "Space", serr)
		if lerr == nil || lerr.Error() != serr.Error() {
			t.Fatalf("Linear returned %v where Space returned %v", lerr, serr)
		}
		return
	}
	if lerr != nil {
		t.Fatalf("Linear of %v: %v", tf, lerr)
	}
	if l.Rect != m.Pixels.Bounds() {
		t.Fatalf("Linear returned %v for an image of %v", l.Rect, m.Pixels.Bounds())
	}
}
