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

	"manael.org/x/image/internal/gainmap"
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

// FuzzEncodeAll checks that EncodeAll returns a documented error for an
// Image built from arbitrary values, or a file that DecodeAll reads back
// with the images' sizes and the metadata, within the rounding to ISO
// 21496-1 fractions, that both kinds of metadata in it agree on, and that
// libultrahdr's and the decoder's way of locating the gain map agree on.
func FuzzEncodeAll(f *testing.F) {
	f.Add(uint8(64), uint8(48), uint8(16), uint8(12), uint8(0), 75, 85, int16(-32), int16(160), int16(128), int16(1), int16(1), int16(0), int16(160), 0.0)
	f.Add(uint8(9), uint8(7), uint8(3), uint8(3), uint8(0x0f), 0, 101, int16(0), int16(0), int16(64), int16(0), int16(0), int16(0), int16(1), 1.0/3)
	f.Add(uint8(5), uint8(5), uint8(6), uint8(6), uint8(0x02), 50, 50, int16(10), int16(5), int16(64), int16(1), int16(1), int16(0), int16(64), math.Pi)
	f.Fuzz(func(t *testing.T, w, h, mw, mh, flags uint8, q, gq int, lo, hi, gamma, osdr, ohdr, cmin, cmax int16, extra float64) {
		base := testRGBA(image.Rect(0, 0, int(w), int(h)))
		var gm image.Image
		if flags&1 != 0 {
			gm = testRGBA(image.Rect(0, 0, int(mw), int(mh)))
		} else {
			gm = testGray(int(mw), int(mh))
		}
		md := gainmap.Uniform(float64(hi) / 64)
		for c := range 3 {
			md.GainMapMin[c] = float64(lo) / 64
			md.Gamma[c] = float64(gamma) / 64
			md.OffsetSDR[c], md.OffsetHDR[c] = float64(osdr)/64, float64(ohdr)/64
		}
		md.HDRCapacityMin, md.HDRCapacityMax = float64(cmin)/64, float64(cmax)/64
		// One field of one channel takes an arbitrary value.
		switch flags >> 4 & 7 {
		case 1:
			md.GainMapMax[1] = extra
		case 2:
			md.Gamma[2] = extra
		case 3:
			md.OffsetHDR[0] = extra
		case 4:
			md.HDRCapacityMax = extra
		}
		m := &Image{Base: base, GainMap: gm, Metadata: publicMetadata(&md)}
		if flags&2 != 0 {
			m.ICCProfile = testICC(map[string][]byte{"cicp": cicpTag(12)})
			m.Primaries = Primaries(flags >> 2 & 3)
		}
		if flags&0x80 != 0 {
			m.GainMap, m.Metadata = nil, nil
		}
		var buf bytes.Buffer
		if err := EncodeAll(&buf, m, &Options{Quality: q, GainMapQuality: gq}); err != nil {
			var fe FormatError
			var ue UnsupportedError
			if !errors.As(err, &fe) && !errors.As(err, &ue) {
				t.Fatalf("EncodeAll: undocumented error %v (%T)", err, err)
			}
			if buf.Len() != 0 {
				t.Fatal("EncodeAll wrote before returning an error")
			}
			return
		}
		file := buf.Bytes()
		d, err := DecodeAll(bytes.NewReader(file))
		if err != nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		if d.Base.Bounds().Size() != base.Bounds().Size() || !bytes.Equal(d.ICCProfile, m.ICCProfile) {
			t.Fatalf("base image %v and ICC profile of %d bytes", d.Base.Bounds(), len(d.ICCProfile))
		}
		if m.GainMap == nil {
			if d.GainMap != nil || d.GainMapError != nil {
				t.Fatalf("gain map %v, %v in a file written without one", d.GainMap, d.GainMapError)
			}
			return
		}
		if d.GainMapError != nil || d.GainMap.Bounds().Size() != gm.Bounds().Size() {
			t.Fatalf("gain map %v: %v", d.GainMap, d.GainMapError)
		}
		got, want := d.Metadata.internal(), md
		near := func(a, b float64) bool { return math.Abs(a-b) <= 1e-9*max(1, math.Abs(b)) }
		ok := near(got.HDRCapacityMin, want.HDRCapacityMin) && near(got.HDRCapacityMax, want.HDRCapacityMax)
		for c := range 3 {
			ok = ok && near(got.GainMapMin[c], want.GainMapMin[c]) && near(got.GainMapMax[c], want.GainMapMax[c]) &&
				near(got.Gamma[c], want.Gamma[c]) && near(got.OffsetSDR[c], want.OffsetSDR[c]) && near(got.OffsetHDR[c], want.OffsetHDR[c])
		}
		if !ok {
			t.Fatalf("Metadata %+v, want %+v", got, want)
		}
		primary, err := scanJPEG(file)
		if err != nil {
			t.Fatal(err)
		}
		img, err := scanJPEG(file[primary.size:])
		if err != nil {
			t.Fatal(err)
		}
		px, err := parseXMP(img.xmp)
		if err != nil {
			t.Fatal(err)
		}
		fromXMP, err := px.metadata()
		if err != nil || fromXMP != got {
			t.Fatalf("XMP metadata %+v (%v), ISO 21496-1 metadata %+v", fromXMP, err, got)
		}
		entries, err := parseMPF(primary.mpf)
		if err != nil {
			t.Fatal(err)
		}
		if spans, err := mpfCandidates(entries, primary.mpfPos, primary.size, len(file)); err != nil ||
			len(spans) != 1 || spans[0] != (span{primary.size, len(file) - primary.size}) {
			t.Fatalf("MPF lists %v: %v", spans, err)
		}
	})
}
