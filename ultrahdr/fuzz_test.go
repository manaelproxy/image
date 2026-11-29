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

package ultrahdr

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// fuzzMaxPixels bounds the primary images that FuzzDecodeAll decodes, so
// that a few bytes declaring a large image do not make the fuzzer run out
// of memory; DecodeAll allocates what image/jpeg allocates for them.
const fuzzMaxPixels = 1 << 16

// FuzzDecodeAll checks that DecodeAll returns a documented error for
// arbitrary bytes, or an Image that holds what it documents, and that HDR
// succeeds on every gain map that DecodeAll returns.
func FuzzDecodeAll(f *testing.F) {
	small := func(u *imagetest.UltraHDR) []byte {
		u.Base, u.GainMap = testBase(f, 16, 12), testGainMap(f, 4, 3, false)
		return u.Assemble()
	}
	f.Add(small(xmpFile(f, &testMetadata, false)))
	f.Add(small(xmpFile(f, &perChannelMetadata, true)))
	f.Add(small(isoFile(f, &testMetadata)))
	both := xmpFile(f, &testMetadata, true)
	both.PrimaryISO, both.GainMapISO = []byte{0, 0, 0, 0}, imagetest.ISO21496(fixture(&perChannelMetadata), false)
	both.ICC = testICC(colorantTags(iccColorants[1].m, 0))
	f.Add(small(both))
	f.Add(testBase(f, 9, 7))
	files, _ := filepath.Glob(filepath.Join("testdata", "*.jpg"))
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(checkDecodeAll)
}

// checkError fails unless err is one that DecodeAll documents.
func checkError(t *testing.T, what string, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if !errors.As(err, &fe) && !errors.As(err, &ue) && !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("%s: undocumented error %v (%T)", what, err, err)
	}
}

func checkDecodeAll(t *testing.T, data []byte) {
	if c, err := jpeg.DecodeConfig(bytes.NewReader(data)); err == nil && c.Width*c.Height > fuzzMaxPixels {
		return
	}
	m, err := DecodeAll(bytes.NewReader(data))
	if err != nil {
		checkError(t, "DecodeAll", err)
		return
	}
	want, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("DecodeAll succeeded, jpeg.Decode failed: %v", err)
	}
	if reflect.TypeOf(m.Base) != reflect.TypeOf(want) || m.Base.Bounds() != want.Bounds() {
		t.Fatalf("base image %T %v, jpeg.Decode returned %T %v", m.Base, m.Base.Bounds(), want, want.Bounds())
	}
	if m.Primaries != 0 && !m.Primaries.valid() {
		t.Fatalf("Primaries %d", m.Primaries)
	}
	if m.GainMap == nil {
		if m.Metadata != nil {
			t.Fatal("Metadata without a gain map")
		}
		if m.GainMapError != nil {
			checkError(t, "GainMapError", m.GainMapError)
		}
		if _, err := m.HDR(2); !errors.Is(err, ErrNoGainMap) {
			t.Fatalf("HDR without a gain map: %v", err)
		}
		return
	}
	if m.GainMapError != nil || m.Metadata == nil {
		t.Fatalf("gain map with GainMapError %v and Metadata %v", m.GainMapError, m.Metadata)
	}
	switch m.GainMap.(type) {
	case *image.Gray, *image.YCbCr:
	default:
		t.Fatalf("gain map of type %T", m.GainMap)
	}
	gb, bb := m.GainMap.Bounds(), m.Base.Bounds()
	if gb.Min != (image.Point{}) || gb.Dx() > bb.Dx() || gb.Dy() > bb.Dy() {
		t.Fatalf("gain map %v for a %v base image", gb, bb)
	}
	md := m.Metadata.internal()
	if err := md.Validate(); err != nil {
		t.Fatalf("Metadata %+v: %v", m.Metadata, err)
	}
	for _, boost := range []float64{1, 3, math.Inf(1)} {
		hdr, err := m.HDR(boost)
		if err != nil {
			// A finite gain whose result float32 cannot hold.
			var ue UnsupportedError
			if !errors.As(err, &ue) {
				t.Fatalf("HDR(%g): %v", boost, err)
			}
			continue
		}
		if hdr.Rect != bb || len(hdr.Pix) != 3*bb.Dx()*bb.Dy() {
			t.Fatalf("HDR(%g) is %v with %d samples for a %v base image", boost, hdr.Rect, len(hdr.Pix), bb)
		}
	}
}
