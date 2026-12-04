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
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
)

// encodeJPEG encodes m with image/jpeg at quality 90.
func encodeJPEG(t testing.TB, m image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, m, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// testBase returns a w × h colour gradient as a JPEG.
func testBase(t testing.TB, w, h int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetRGBA(x, y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 128, 255})
		}
	}
	return encodeJPEG(t, m)
}

// testGainMap returns a w × h gain map JPEG, grayscale or in colour.
func testGainMap(t testing.TB, w, h int, colour bool) []byte {
	if colour {
		m := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				m.SetRGBA(x, y, color.RGBA{uint8(x * 255 / w), 200, uint8(y * 255 / h), 255})
			}
		}
		return encodeJPEG(t, m)
	}
	m := image.NewGray(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7)
	}
	return encodeJPEG(t, m)
}

// testMetadata are metadata of short binary fractions, which both XMP and
// ISO 21496-1 metadata hold exactly.
var testMetadata = func() gainmap.Metadata {
	md := gainmap.Uniform(2.5)
	md.GainMapMin = [3]float64{-0.5, -0.5, -0.5}
	md.Gamma = [3]float64{2, 2, 2}
	md.HDRCapacityMin = 0.25
	return md
}()

var perChannelMetadata = func() gainmap.Metadata {
	md := gainmap.Uniform(3)
	md.GainMapMin = [3]float64{-0.5, 0, -0.25}
	md.GainMapMax = [3]float64{2, 3, 2.5}
	md.Gamma = [3]float64{1, 2, 0.5}
	md.OffsetSDR = [3]float64{0, 1.0 / 64, 1.0 / 32}
	md.OffsetHDR = [3]float64{1.0 / 64, 0, 1.0 / 16}
	return md
}()

// xmpFile returns an Ultra HDR file with XMP metadata only, as Ultra HDR
// v1.0 defines it.
func xmpFile(t testing.TB, md *gainmap.Metadata, mpf bool) *imagetest.UltraHDR {
	return &imagetest.UltraHDR{
		Base:       testBase(t, 64, 48),
		GainMap:    testGainMap(t, 16, 12, false),
		PrimaryXMP: imagetest.PrimaryXMP,
		GainMapXMP: imagetest.GainMapXMP(fixture(md)),
		MPF:        mpf,
	}
}

// isoFile returns an Ultra HDR file with ISO 21496-1 metadata only, as
// libultrahdr writes it by default.
func isoFile(t testing.TB, md *gainmap.Metadata) *imagetest.UltraHDR {
	return &imagetest.UltraHDR{
		Base:       testBase(t, 64, 48),
		GainMap:    testGainMap(t, 16, 12, false),
		PrimaryISO: []byte{0, 0, 0, 0},
		GainMapISO: imagetest.ISO21496(fixture(md), true),
		MPF:        true,
	}
}

func publicOf(md gainmap.Metadata) Metadata { return *publicMetadata(&md) }

// fixture returns md in the form imagetest takes.
func fixture(md *gainmap.Metadata) imagetest.GainMapMetadata {
	return imagetest.GainMapMetadata(publicOf(*md))
}

// checkDecoded checks that m holds the base and gain map images of u, as
// image/jpeg decodes them, and the metadata want.
func checkDecoded(t *testing.T, m *Image, u *imagetest.UltraHDR, want gainmap.Metadata) {
	t.Helper()
	if m.GainMapError != nil {
		t.Fatalf("GainMapError: %v", m.GainMapError)
	}
	if m.GainMap == nil || m.Metadata == nil {
		t.Fatal("no gain map")
	}
	if *m.Metadata != publicOf(want) {
		t.Errorf("Metadata = %+v, want %+v", *m.Metadata, publicOf(want))
	}
	for _, c := range []struct {
		name string
		got  image.Image
		file []byte
	}{{"base", m.Base, u.Base}, {"gain map", m.GainMap, u.GainMap}} {
		want, err := jpeg.Decode(bytes.NewReader(c.file))
		if err != nil {
			t.Fatal(err)
		}
		d, err := imagetest.Compare(c.got, want, imagetest.CompareOptions{})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if d.Mismatched != 0 {
			t.Errorf("%s differs from image/jpeg's decoding: %v", c.name, d)
		}
	}
}

func TestDecodeAll(t *testing.T) {
	for _, tc := range []struct {
		name string
		u    *imagetest.UltraHDR
		want gainmap.Metadata
	}{
		{"xmp/container", xmpFile(t, &testMetadata, false), testMetadata},
		{"xmp/container-and-mpf", xmpFile(t, &testMetadata, true), testMetadata},
		{"xmp/per-channel", xmpFile(t, &perChannelMetadata, true), perChannelMetadata},
		{"iso/mpf", isoFile(t, &testMetadata), testMetadata},
		{"iso/per-channel", isoFile(t, &perChannelMetadata), perChannelMetadata},
		{"xmp/mpf-only", func() *imagetest.UltraHDR {
			// hdrgm:Version without a directory: the gain map is found by
			// MPF and the XMP of the gain map image.
			u := xmpFile(t, &testMetadata, true)
			u.PrimaryXMP = func(int) string {
				return `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
					`<rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/"><hdrgm:Version>1.0</hdrgm:Version></rdf:Description>` +
					`</rdf:RDF></x:xmpmeta>`
			}
			return u
		}(), testMetadata},
		{"colour-gain-map", func() *imagetest.UltraHDR {
			u := isoFile(t, &perChannelMetadata)
			u.GainMap = testGainMap(t, 16, 12, true)
			return u
		}(), perChannelMetadata},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := DecodeAll(bytes.NewReader(tc.u.Assemble()))
			if err != nil {
				t.Fatal(err)
			}
			checkDecoded(t, m, tc.u, tc.want)
		})
	}
}

// TestDecodeAllPrecedence checks which metadata DecodeAll takes from a
// gain map image that has both.
func TestDecodeAllPrecedence(t *testing.T) {
	both := func(iso []byte) *imagetest.UltraHDR {
		u := xmpFile(t, &perChannelMetadata, true)
		u.PrimaryISO, u.GainMapISO = []byte{0, 0, 0, 0}, iso
		return u
	}
	t.Run("iso-preferred", func(t *testing.T) {
		u := both(imagetest.ISO21496(fixture(&testMetadata), true))
		m, err := DecodeAll(bytes.NewReader(u.Assemble()))
		if err != nil {
			t.Fatal(err)
		}
		checkDecoded(t, m, u, testMetadata)
	})
	t.Run("iso-version-unsupported", func(t *testing.T) {
		iso := imagetest.ISO21496(fixture(&testMetadata), true)
		iso[1] = 1 // minimum version 1
		u := both(iso)
		m, err := DecodeAll(bytes.NewReader(u.Assemble()))
		if err != nil {
			t.Fatal(err)
		}
		checkDecoded(t, m, u, perChannelMetadata)
	})
	t.Run("iso-invalid", func(t *testing.T) {
		md := testMetadata
		md.HDRCapacityMax = md.HDRCapacityMin // invalid
		m, err := DecodeAll(bytes.NewReader(both(imagetest.ISO21496(fixture(&md), true)).Assemble()))
		if err != nil {
			t.Fatal(err)
		}
		var fe FormatError
		if !errors.As(m.GainMapError, &fe) || m.GainMap != nil || m.Metadata != nil {
			t.Fatalf("GainMapError = %v, GainMap %T: want a FormatError and no gain map", m.GainMapError, m.GainMap)
		}
	})
	t.Run("iso-backward-with-xmp", func(t *testing.T) {
		// The backward direction is what the preferred metadata says of
		// the gain map, so the XMP metadata must not be used instead.
		iso := imagetest.ISO21496(fixture(&testMetadata), true)
		iso[4] |= gainmap.ISOBackwardDirection
		m, err := DecodeAll(bytes.NewReader(both(iso).Assemble()))
		if err != nil {
			t.Fatal(err)
		}
		var ue UnsupportedError
		if !errors.As(m.GainMapError, &ue) || m.GainMap != nil || m.Metadata != nil {
			t.Fatalf("GainMapError = %v, GainMap %T: want an UnsupportedError and no gain map", m.GainMapError, m.GainMap)
		}
	})
	t.Run("iso-unsupported-without-xmp", func(t *testing.T) {
		u := isoFile(t, &testMetadata)
		u.GainMapISO[0] = 1
		m, err := DecodeAll(bytes.NewReader(u.Assemble()))
		if err != nil {
			t.Fatal(err)
		}
		var ue UnsupportedError
		if !errors.As(m.GainMapError, &ue) {
			t.Fatalf("GainMapError = %v, want an UnsupportedError", m.GainMapError)
		}
	})
}

func TestDecodeAllPlainJPEG(t *testing.T) {
	plain := testBase(t, 33, 17)
	withXMP := (&imagetest.UltraHDR{
		Base: plain, GainMap: testGainMap(t, 8, 4, false),
		PrimaryXMP: func(int) string { return "<not xml" },
	}).Assemble()
	for name, b := range map[string][]byte{"plain": plain, "unrelated-xmp": withXMP} {
		t.Run(name, func(t *testing.T) {
			m, err := DecodeAll(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if m.GainMap != nil || m.Metadata != nil || m.GainMapError != nil {
				t.Errorf("GainMap %T, Metadata %v, GainMapError %v: want none", m.GainMap, m.Metadata, m.GainMapError)
			}
			if got := m.Base.Bounds(); got != image.Rect(0, 0, 33, 17) {
				t.Errorf("Base bounds %v", got)
			}
			if _, err := m.HDR(4); !errors.Is(err, ErrNoGainMap) {
				t.Errorf("HDR: %v, want ErrNoGainMap", err)
			}
		})
	}
}

// TestDecodeAllExtraneousData checks that DecodeAll reads a primary image
// with bytes other than a marker where one is expected, which image/jpeg
// skips, and still locates the gain map after it.
func TestDecodeAllExtraneousData(t *testing.T) {
	file := xmpFile(t, &testMetadata, false).Assemble()
	// The end of the APP1 segment of the primary image's XMP packet.
	app1 := 4 + (int(file[4])<<8 | int(file[5]))
	for _, tc := range []struct {
		name string
		at   int
		data string
	}{
		{"after-soi", 2, "\x00\x12"},
		{"stuffed-zero", 2, "\xff\x00"},
		{"between-segments", app1, "0\xff\x00\x00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := slices.Concat(file[:tc.at], []byte(tc.data), file[tc.at:])
			m, err := DecodeAll(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			want, err := jpeg.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(m.Base, want) {
				t.Error("base image is not the one image/jpeg decodes")
			}
			if m.GainMap == nil || *m.Metadata != publicOf(testMetadata) {
				t.Errorf("gain map %v with metadata %v: %v", m.GainMap, m.Metadata, m.GainMapError)
			}
		})
	}
	// Extraneous data that follows fill bytes is not skipped, by image/jpeg
	// either.
	b := slices.Concat(file[:2], []byte("\xff\xff\x00"), file[2:])
	if _, err := jpeg.Decode(bytes.NewReader(b)); err == nil {
		t.Fatal("jpeg.Decode read 0x00 after fill bytes")
	}
	var fe FormatError
	if _, err := DecodeAll(bytes.NewReader(b)); !errors.As(err, &fe) {
		t.Errorf("DecodeAll: %v, want a FormatError", err)
	}
}

// TestDecodeAllGainMapErrors checks that a file whose gain map cannot be
// used still decodes, with GainMapError saying why.
func TestDecodeAllGainMapErrors(t *testing.T) {
	type kind int
	const (
		format kind = iota
		unsupported
		eof
	)
	xmpWith := func(edit func(string) string) []byte {
		u := xmpFile(t, &testMetadata, false)
		u.GainMapXMP = edit(u.GainMapXMP)
		return u.Assemble()
	}
	for _, tc := range []struct {
		name string
		file []byte
		want kind
	}{
		{"no-location", func() []byte {
			u := xmpFile(t, &testMetadata, false)
			u.PrimaryXMP = func(int) string { return imagetest.GainMapXMP(fixture(&testMetadata)) }
			return u.Assemble()
		}(), format},
		{"length-past-end", func() []byte {
			u := xmpFile(t, &testMetadata, false)
			u.PrimaryXMP = func(n int) string { return imagetest.PrimaryXMP(n + 1) }
			return u.Assemble()
		}(), format},
		{"length-short", func() []byte {
			u := xmpFile(t, &testMetadata, false)
			u.PrimaryXMP = func(n int) string { return imagetest.PrimaryXMP(n - 10) }
			return append(u.Assemble(), make([]byte, 10)...)
		}(), format},
		{"truncated", func() []byte {
			b := xmpFile(t, &testMetadata, false).Assemble()
			return b[:len(b)-20]
		}(), format},
		{"truncated-within-length", func() []byte {
			// The file ends where the GContainer item does, inside the
			// gain map image.
			u := xmpFile(t, &testMetadata, false)
			u.PrimaryXMP = func(n int) string { return imagetest.PrimaryXMP(n - 20) }
			b := u.Assemble()
			return b[:len(b)-20]
		}(), eof},
		{"truncated-mpf", func() []byte {
			b := isoFile(t, &testMetadata).Assemble()
			return b[:len(b)-20]
		}(), format},
		{"larger-than-base", func() []byte {
			u := xmpFile(t, &testMetadata, false)
			u.GainMap = testGainMap(t, 128, 96, false)
			return u.Assemble()
		}(), unsupported},
		{"aspect-ratio", func() []byte {
			u := xmpFile(t, &testMetadata, false)
			u.GainMap = testGainMap(t, 16, 4, false)
			return u.Assemble()
		}(), format},
		{"no-gain-map-max", xmpWith(func(s string) string {
			return strings.Replace(s, ` hdrgm:GainMapMax="2.5"`, "", 1)
		}), format},
		{"version", xmpWith(func(s string) string {
			return strings.Replace(s, `hdrgm:Version="1.0"`, `hdrgm:Version="2.0"`, 1)
		}), unsupported},
		{"base-rendition-hdr", xmpWith(func(s string) string {
			return strings.Replace(s, `hdrgm:BaseRenditionIsHDR="False"`, `hdrgm:BaseRenditionIsHDR="True"`, 1)
		}), format},
		{"gamma-zero", xmpWith(func(s string) string {
			return strings.Replace(s, `hdrgm:Gamma="2"`, `hdrgm:Gamma="0"`, 1)
		}), format},
		{"not-a-real", xmpWith(func(s string) string {
			return strings.Replace(s, `hdrgm:Gamma="2"`, `hdrgm:Gamma="two"`, 1)
		}), format},
		{"duplicate", xmpWith(func(s string) string {
			return strings.Replace(s, "  </rdf:Description>", "<hdrgm:Gamma>2</hdrgm:Gamma></rdf:Description>", 1)
		}), format},
		{"two-values", xmpWith(func(s string) string {
			return strings.Replace(strings.Replace(s, ` hdrgm:Gamma="2"`, "", 1), "  </rdf:Description>",
				"<hdrgm:Gamma><rdf:Seq><rdf:li>1</rdf:li><rdf:li>2</rdf:li></rdf:Seq></hdrgm:Gamma></rdf:Description>", 1)
		}), format},
		{"malformed-xml", xmpWith(func(s string) string { return s[:len(s)/2] }), format},
		{"iso-backward", func() []byte {
			u := isoFile(t, &testMetadata)
			u.GainMapISO[4] |= gainmap.ISOBackwardDirection
			return u.Assemble()
		}(), unsupported},
		{"iso-zero-denominator", func() []byte {
			u := isoFile(t, &testMetadata)
			binary.BigEndian.PutUint32(u.GainMapISO[9:], 0)
			return u.Assemble()
		}(), format},
		{"iso-truncated", func() []byte {
			u := isoFile(t, &testMetadata)
			u.GainMapISO = u.GainMapISO[:20]
			return u.Assemble()
		}(), format},
		{"iso-alternate-colour-space", func() []byte {
			u := isoFile(t, &testMetadata)
			u.GainMapISO = imagetest.ISO21496(fixture(&testMetadata), false)
			u.GainMapICC = testICC(map[string][]byte{"cicp": cicpTag(12)})
			return u.Assemble()
		}(), unsupported},
		{"cmyk-gain-map", func() []byte {
			u := xmpFile(t, &testMetadata, false)
			u.GainMap = cmykJPEG(t, u.GainMap)
			return u.Assemble()
		}(), unsupported},
		{"no-metadata", func() []byte {
			u := xmpFile(t, &testMetadata, false)
			u.GainMapXMP = ""
			return u.Assemble()
		}(), format},
		{"second-primary", func() []byte {
			u := xmpFile(t, &testMetadata, false)
			u.PrimaryXMP = func(n int) string {
				return strings.Replace(imagetest.PrimaryXMP(n), `Item:Semantic="GainMap"`, `Item:Semantic="Primary"`, 1)
			}
			return u.Assemble()
		}(), format},
		{"gain-map-not-jpeg", func() []byte {
			u := xmpFile(t, &testMetadata, false)
			u.PrimaryXMP = func(n int) string {
				return strings.Replace(imagetest.PrimaryXMP(n), `Item:Mime="image/jpeg" Item:Length`, `Item:Mime="image/png" Item:Length`, 1)
			}
			return u.Assemble()
		}(), unsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := DecodeAll(bytes.NewReader(tc.file))
			if err != nil {
				t.Fatalf("DecodeAll: %v", err)
			}
			if m.Base == nil || m.GainMap != nil || m.Metadata != nil {
				t.Fatalf("Base %T, GainMap %T, Metadata %v: want only the base image", m.Base, m.GainMap, m.Metadata)
			}
			var fe FormatError
			var ue UnsupportedError
			ok := false
			switch tc.want {
			case format:
				ok = errors.As(m.GainMapError, &fe)
			case unsupported:
				ok = errors.As(m.GainMapError, &ue)
			case eof:
				ok = errors.Is(m.GainMapError, io.ErrUnexpectedEOF)
			}
			if !ok {
				t.Errorf("GainMapError = %v (%T)", m.GainMapError, m.GainMapError)
			}
		})
	}
}

// cmykJPEG returns a 16 × 12 baseline JPEG of four components, which
// image/jpeg decodes as *image.CMYK, since image/jpeg writes none.
func cmykJPEG(t *testing.T, _ []byte) []byte {
	t.Helper()
	b := zeroJPEG(16, 12, []byte{0x11, 0x11, 0x11, 0x11}, 0, false)
	m, err := jpeg.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("CMYK fixture: %v", err)
	}
	if _, ok := m.(*image.CMYK); !ok {
		t.Fatalf("CMYK fixture decodes as %T", m)
	}
	return b
}

// TestDecodeAllPrimaryErrors checks the errors of a file whose primary
// image cannot be decoded.
func TestDecodeAllPrimaryErrors(t *testing.T) {
	b := xmpFile(t, &testMetadata, true).Assemble()
	primary, err := scanJPEG(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range imagetest.Truncations(b[:primary.size]) {
		if _, err := DecodeAll(bytes.NewReader(p)); !errors.Is(err, io.ErrUnexpectedEOF) {
			var fe FormatError
			if len(p) >= 2 || !errors.As(err, &fe) {
				if len(p) >= 2 {
					t.Errorf("%d bytes: %v, want io.ErrUnexpectedEOF", len(p), err)
				}
			}
		}
	}
	var fe FormatError
	if _, err := DecodeAll(strings.NewReader("GIF89a....")); !errors.As(err, &fe) {
		t.Errorf("GIF: %v, want a FormatError", err)
	}
	readErr := errors.New("read error")
	if _, err := DecodeAll(io.MultiReader(bytes.NewReader(b[:100]), errReader{readErr})); !errors.Is(err, readErr) {
		t.Errorf("reader error: %v", err)
	}
}

type errReader struct{ err error }

func (r errReader) Read([]byte) (int, error) { return 0, r.err }

// TestGContainerPadding checks the location of a gain map after an
// Item:Padding and an item before it, Ultra HDR v1.1, "Item element".
func TestGContainerPadding(t *testing.T) {
	u := xmpFile(t, &testMetadata, false)
	filler := bytes.Repeat([]byte{0x55}, 37)
	u.PrimaryXMP = func(n int) string {
		x := imagetest.PrimaryXMP(n)
		x = strings.Replace(x, `Item:Semantic="Primary" Item:Mime="image/jpeg"`, `Item:Semantic="Primary" Item:Mime="image/jpeg" Item:Padding="5"`, 1)
		return strings.Replace(x, `     <rdf:li rdf:parseType="Resource">
      <Container:Item Item:Semantic="GainMap"`, `     <rdf:li rdf:parseType="Resource">
      <Container:Item Item:Semantic="Depth" Item:Mime="image/jpeg"><Item:Length>30</Item:Length><Item:Padding>2</Item:Padding></Container:Item>
     </rdf:li>
     <rdf:li rdf:parseType="Resource">
      <Container:Item Item:Semantic="GainMap"`, 1)
	}
	b := u.Assemble()
	primary, err := scanJPEG(b)
	if err != nil {
		t.Fatal(err)
	}
	// Insert the primary's padding, the 30-byte item and its padding.
	var f []byte
	f = append(f, b[:primary.size]...)
	f = append(f, filler...)
	f = append(f, b[primary.size:]...)
	m, err := DecodeAll(bytes.NewReader(f))
	if err != nil {
		t.Fatal(err)
	}
	checkDecoded(t, m, u, testMetadata)
}

func TestHDR(t *testing.T) {
	u := xmpFile(t, &testMetadata, false)
	m, err := DecodeAll(bytes.NewReader(u.Assemble()))
	if err != nil {
		t.Fatal(err)
	}
	base, err := hdrcolor.FromSRGB(m.Base, hdrcolor.BT709)
	if err != nil {
		t.Fatal(err)
	}
	for _, boost := range []float64{1, 2, 4, math.Inf(1)} {
		got, err := m.HDR(boost)
		if err != nil {
			t.Fatal(err)
		}
		md := testMetadata
		want, err := gainmap.Apply(base, m.GainMap, &md, boost)
		if err != nil {
			t.Fatal(err)
		}
		if got.Primaries != BT709 || got.Rect != want.Rect || !slicesEqual(got.Pix, want.Pix) {
			t.Errorf("boost %g: HDR differs from gainmap.Apply", boost)
		}
		if boost == 1 {
			// At or below HDRCapacityMin the SDR rendition is shown.
			if !slicesEqual(got.Pix, base.Pix) {
				t.Errorf("boost 1: HDR is not the linear base image")
			}
		}
	}
	if _, err := m.HDR(0.5); err == nil || !strings.HasPrefix(err.Error(), "ultrahdr: ") {
		t.Errorf("HDR(0.5): %v, want an ultrahdr error", err)
	}
	hdr, _ := m.HDR(math.Inf(1))
	if err := hdr.ConvertPrimaries(BT2100); err != nil || hdr.Primaries != BT2100 {
		t.Fatalf("ConvertPrimaries: %v, %v", err, hdr.Primaries)
	}
	if _, _, err := hdr.PQ(ReferenceWhite); err != nil {
		t.Error(err)
	}
	if _, _, err := hdr.HLG(ReferenceWhite, 1000); err != nil {
		t.Error(err)
	}
	if _, n, err := hdr.SRGB(); err != nil || n == 0 {
		t.Errorf("SRGB: %d clipped, %v; want some clipped", n, err)
	}
	if _, _, err := hdr.PQ(0); err == nil || !strings.HasPrefix(err.Error(), "ultrahdr: ") {
		t.Errorf("PQ(0): %v", err)
	}

	// The SDR rendition of the HDR one: tone-mapped to its greatest
	// gain, 2^GainMapMax, it is clipped less than before.
	if err := hdr.ConvertPrimaries(BT709); err != nil {
		t.Fatal(err)
	}
	_, before, _ := hdr.SRGB()
	if err := hdr.ToneMap(math.Exp2(m.Metadata.GainMapMax[0])); err != nil {
		t.Fatal(err)
	}
	if _, n, err := hdr.SRGB(); err != nil || n >= before {
		t.Errorf("SRGB after ToneMap: %d clipped, %v; want fewer than %d", n, err, before)
	}
	if err := hdr.ToneMap(0.5); err == nil || !strings.HasPrefix(err.Error(), "ultrahdr: ") {
		t.Errorf("ToneMap(0.5): %v", err)
	}
	hdr.Pix[4] = float32(math.NaN())
	if _, _, err := hdr.SRGB(); err == nil || !strings.HasPrefix(err.Error(), "ultrahdr: ") {
		t.Errorf("SRGB of a NaN sample: %v", err)
	}
}

func slicesEqual(a, b []float32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestDecodeAllMetadataMemory checks what DecodeAll allocates, besides the
// images, for the largest metadata that a file can hold for a small
// primary image: an ICC profile in the 255 APP2 segments that its sequence
// numbers count, which DecodeAll copies into one profile; an XMP packet
// filling its APP1 segment with elements nested as deep as they go, the
// most that encoding/xml allocates for one; an MPF segment listing as many
// images as it holds, each of which DecodeAll scans for gain map metadata;
// an XMP packet signalling a gain map whose properties share a long
// xml:lang, which DecodeAll would write with each of them for Image.XMP,
// and one whose property element names a namespace with a long prefix;
// and a gain map whose frame header declares 65535 × 65535 pixels, which
// DecodeAll rejects before decoding it. Each takes at most the ICC profile
// and the few MiB that the package documentation gives. decode is called
// rather than DecodeAll, so that the count leaves out io.ReadAll reading
// the file.
func TestDecodeAllMetadataMemory(t *testing.T) {
	const slack = 8 << 20
	base := testBase(t, 16, 12)
	// withSegments returns base with the segments b after its SOI.
	withSegments := func(b []byte) []byte {
		return append(append(bytes.Clone(base[:2]), b...), base[2:]...)
	}
	for _, tc := range []struct {
		name string
		file func() []byte
		// gainMapError reports whether a GainMapError is expected.
		gainMapError bool
	}{
		{"ICC profile in 255 segments", func() []byte {
			return withSegments(appendICC(nil, bytes.Repeat([]byte{1}, 255*maxICCChunk)))
		}, false},
		{"nested XMP packet", func() []byte {
			open := `<x:xmpmeta xmlns:x="adobe:ns:meta/" xmlns:hdrgm="` + nsHDRGM + `">`
			const end = `</x:xmpmeta>`
			n := (maxSegment - len(xmpNamespace) - len(open) - len(end)) / len("<a></a>")
			xmp := open + strings.Repeat("<a>", n) + strings.Repeat("</a>", n) + end
			return withSegments(appendSegment(nil, markerAPP1, xmpNamespace, []byte(xmp)))
		}, false},
		{"XMP packet of properties in a long xml:lang", func() []byte {
			// DecodeAll writes the properties again for Image.XMP, each
			// with the xml:lang in its scope, and stops once the packet
			// is longer than a segment holds.
			open := `<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xmlns:a="u:a" xmlns:hdrgm="` + nsHDRGM + `" hdrgm:Version="1.0" xml:lang="`
			const end = `/></rdf:RDF>`
			lang := strings.Repeat("a", 30000)
			xmp := open + lang + `"`
			for k := 0; ; k++ {
				attr := fmt.Sprintf(` a:p%d=""`, k)
				if len(xmpNamespace)+len(xmp)+len(attr)+len(end) > maxSegment {
					break
				}
				xmp += attr
			}
			return withSegments(appendSegment(nil, markerAPP1, xmpNamespace, []byte(xmp+end)))
		}, true},
		{"XMP property element of a long prefix", func() []byte {
			// The packet first binds a long prefix to the namespace, which
			// DecodeAll keeps, and then a short one, which the elements of
			// the property use.
			long := strings.Repeat("a", 30000)
			open := `<rdf:RDF xmlns:rdf="` + nsRDF + `" xmlns:` + long + `="u:a"><rdf:Description xmlns:a="u:a" xmlns:hdrgm="` + nsHDRGM + `" hdrgm:Version="1.0"><a:p>`
			const end = `</a:p></rdf:Description></rdf:RDF>`
			n := (maxSegment - len(xmpNamespace) - len(open) - len(end)) / len("<a:x/>")
			xmp := open + strings.Repeat("<a:x/>", n) + end
			return withSegments(appendSegment(nil, markerAPP1, xmpNamespace, []byte(xmp)))
		}, true},
		{"MPF segment of most images", func() []byte {
			// The smallest image that scanJPEG reads: SOI, a scan
			// header without components, and EOI.
			tiny := []byte{0xff, 0xd8, 0xff, 0xda, 0, 2, 0xff, 0xd9}
			const head = 8 + 2 + 12 + 4 // byte order and IFD offset, an IFD of one entry
			n := (maxSegment - len(mpfSignature) - head) / mpEntrySize
			iso := appendSegment(nil, markerAPP2, isoNamespace, []byte{0, 0, 0, 0})
			primarySize := len(base) + len(iso) + 4 + len(mpfSignature) + head + n*mpEntrySize
			mpfPos := 2 + len(iso) + 4 + len(mpfSignature)
			le := binary.LittleEndian
			mpf := append([]byte("II*\x00"), 8, 0, 0, 0, 1, 0)
			mpf = le.AppendUint16(mpf, tagMPEntry)
			mpf = le.AppendUint16(mpf, mpTypeUndefined)
			mpf = le.AppendUint32(mpf, uint32(n*mpEntrySize))
			mpf = le.AppendUint32(mpf, head)
			mpf = le.AppendUint32(mpf, 0) // no next IFD
			for k := range n {
				off := 0
				if k > 0 {
					off = primarySize + (k-1)*len(tiny) - mpfPos
				}
				mpf = le.AppendUint32(mpf, 0)
				mpf = le.AppendUint32(mpf, uint32(len(tiny)))
				mpf = le.AppendUint32(mpf, uint32(off))
				mpf = le.AppendUint32(mpf, 0)
			}
			b := withSegments(append(iso, appendSegment(nil, markerAPP2, mpfSignature, mpf)...))
			if len(b) != primarySize {
				t.Fatalf("primary image of %d bytes, want %d", len(b), primarySize)
			}
			return append(b, bytes.Repeat(tiny, n-1)...)
		}, true},
		{"gain map of 65535x65535", func() []byte {
			u := xmpFile(t, &testMetadata, true)
			u.Base = base
			u.GainMap = declare(zeroJPEG(8, 8, []byte{0x11, 0x11, 0x11}, -1, true), maxJPEGSide, maxJPEGSide)
			return u.Assemble()
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := tc.file()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			m, err := decode(data)
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatal(err)
			}
			if (m.GainMapError != nil) != tc.gainMapError {
				t.Errorf("GainMapError %v, want one: %v", m.GainMapError, tc.gainMapError)
			}
			n := after.TotalAlloc - before.TotalAlloc
			t.Logf("%d-byte file, %d-byte ICC profile, %d bytes allocated", len(data), len(m.ICCProfile), n)
			if limit := uint64(len(m.ICCProfile) + slack); n > limit {
				t.Errorf("decode allocated %d bytes, more than the %d of the ICC profile and %d", n, limit, slack)
			}
		})
	}
}

// withPrimarySegments returns file with the segments b after the SOI of
// its primary image. The gain map image stays where the GContainer
// directory and the MPF segment locate it, after the primary image and at
// the same offset from the MPF segment.
func withPrimarySegments(file, b []byte) []byte {
	return append(append(bytes.Clone(file[:2]), b...), file[2:]...)
}

// userXMP is an XMP packet as photo tools write it into the primary image
// of an Ultra HDR file: the GContainer directory and hdrgm:Version, as
// imagetest.PrimaryXMP has them, and the properties of the image beside
// them, in attributes and elements of two rdf:Description elements.
func userXMP(gainMapLength int) string {
	return strings.Replace(strings.Replace(imagetest.PrimaryXMP(gainMapLength),
		`hdrgm:Version="1.0">`,
		`hdrgm:Version="1.0" xmlns:xmp="http://ns.adobe.com/xap/1.0/" xmp:CreatorTool="tool &amp; 1">`, 1),
		"  </rdf:Description>\n",
		"  </rdf:Description>\n"+
			`  <rdf:Description xml:lang="en" xmlns:dc="http://purl.org/dc/elements/1.1/" dc:format="image/jpeg">`+
			`<dc:title><rdf:Alt><rdf:li xml:lang="x-default">A title</rdf:li></rdf:Alt></dc:title></rdf:Description>`+"\n", 1)
}

// TestDecodeAllExifXMP checks the Exif and XMP that DecodeAll returns:
// the Exif of the first Exif segment of the primary image; the XMP packet
// as the file holds it when the file signals no gain map; and, when it
// signals one, the properties of the packet but the container's, in a
// packet of their own, or nil.
func TestDecodeAllExifXMP(t *testing.T) {
	exif := func(data string) []byte { return appendSegment(nil, markerAPP1, exifSignature, []byte(data)) }
	xmp := func(packet string) []byte { return appendSegment(nil, markerAPP1, xmpNamespace, []byte(packet)) }
	assemble := func(u *imagetest.UltraHDR, primaryXMP func(int) string) []byte {
		u.PrimaryXMP = primaryXMP
		return u.Assemble()
	}
	fixed := func(s string) func(int) string { return func(int) string { return s } }
	// The properties that DecodeAll returns from a packet of a file with a
	// gain map, in canonical form.
	userProps := func(packet string) []string {
		p, err := parseRDF([]byte(packet), math.MaxInt)
		if err != nil {
			t.Fatal(err)
		}
		return canonicalRDF(p, nsHDRGM, nsContainer, nsItem)
	}
	langs := strings.Repeat("a", 30000)
	var manyProps strings.Builder
	for k := range 3000 {
		fmt.Fprintf(&manyProps, ` a:p%d=""`, k)
	}
	for _, tc := range []struct {
		name string
		file []byte
		// exif is the Exif that DecodeAll returns.
		exif string
		// xmp is the packet that DecodeAll returns as it is, if asIs, and
		// otherwise the properties it holds, or nil for no packet.
		xmp          []string
		asIs         string
		gainMap      bool
		gainMapError bool
	}{
		{
			name: "plain",
			file: withPrimarySegments(testBase(t, 16, 12), slices.Concat(exif(string(testExif)), xmp(testXMP))),
			exif: string(testExif), asIs: testXMP,
		},
		{
			name: "plain/first-exif",
			file: withPrimarySegments(testBase(t, 16, 12), slices.Concat(exif("II*\x00first"), exif(string(testExif)))),
			exif: "II*\x00first",
		},
		{
			name: "plain/empty-exif",
			file: withPrimarySegments(testBase(t, 16, 12), slices.Concat(exif(""), exif(string(testExif)))),
		},
		{
			name: "plain/exif-without-byte-order-mark",
			file: withPrimarySegments(testBase(t, 16, 12), exif("not TIFF")),
			exif: "not TIFF",
		},
		{
			// The hdrgm namespace without hdrgm:Version signals nothing.
			name: "plain/hdrgm-namespace",
			file: withPrimarySegments(testBase(t, 16, 12), xmp(`<x:xmpmeta xmlns:x="adobe:ns:meta/" xmlns:hdrgm="`+nsHDRGM+`"/>`)),
			asIs: `<x:xmpmeta xmlns:x="adobe:ns:meta/" xmlns:hdrgm="` + nsHDRGM + `"/>`,
		},
		{
			name:    "gain-map/user-properties",
			file:    withPrimarySegments(assemble(xmpFile(t, &testMetadata, true), userXMP), exif(string(testExif))),
			exif:    string(testExif),
			xmp:     userProps(userXMP(0)),
			gainMap: true,
		},
		{
			name: "gain-map/merged-by-encode-all",
			file: assemble(xmpFile(t, &testMetadata, false), func(n int) string {
				p, err := parseRDF([]byte(testXMP), math.MaxInt)
				if err != nil {
					t.Fatal(err)
				}
				return string(mergedXMP(int64(n), p))
			}),
			xmp:     userProps(testXMP),
			gainMap: true,
		},
		{
			name:    "gain-map/container-only",
			file:    assemble(xmpFile(t, &testMetadata, false), imagetest.PrimaryXMP),
			gainMap: true,
		},
		{
			// A file signalled by its ISO 21496-1 segment has its packet
			// serialized again, though it holds none of the container's
			// properties.
			name:    "gain-map/iso",
			file:    assemble(isoFile(t, &testMetadata), fixed(testXMP)),
			xmp:     userProps(testXMP),
			gainMap: true,
		},
		{
			name: "gain-map/property-using-hdrgm",
			file: assemble(isoFile(t, &testMetadata), fixed(`<rdf:RDF xmlns:rdf="`+nsRDF+`"><rdf:Description xmlns:a="u:a" xmlns:hdrgm="`+nsHDRGM+`" a:b="c">`+
				`<a:d><hdrgm:e/></a:d><a:f a:g="h"/></rdf:Description></rdf:RDF>`)),
			xmp:     userProps(`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xmlns:a="u:a" a:b="c"><a:f a:g="h"/></rdf:Description></rdf:RDF>`),
			gainMap: true,
		},
		{
			name: "gain-map/not-rdf-xml",
			file: assemble(xmpFile(t, &testMetadata, true), func(n int) string {
				return strings.Replace(userXMP(n), `<rdf:Description xml:lang="en"`, `<rdf:Description rdf:about="u:other" xml:lang="en"`, 1)
			}),
			gainMap: true,
		},
		{
			// Each of the properties is written with the xml:lang in its
			// scope, which would make the packet some 90 MB long.
			name: "gain-map/long-xml-lang",
			file: assemble(isoFile(t, &testMetadata), fixed(`<rdf:RDF xmlns:rdf="`+nsRDF+`"><rdf:Description xml:lang="`+langs+`" xmlns:a="u:a"`+
				manyProps.String()+`/></rdf:RDF>`)),
			gainMap: true,
		},
		{
			name: "gain-map-error/user-properties",
			file: func() []byte {
				u := xmpFile(t, &testMetadata, false)
				u.GainMapXMP = ""
				return assemble(u, userXMP)
			}(),
			xmp:          userProps(userXMP(0)),
			gainMapError: true,
		},
		{
			name:         "gain-map-error/malformed",
			file:         assemble(xmpFile(t, &testMetadata, false), fixed(`<x:xmpmeta xmlns:x="adobe:ns:meta/" xmlns:hdrgm="`+nsHDRGM+`">`)),
			gainMapError: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := DecodeAll(bytes.NewReader(tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if (m.GainMap != nil) != tc.gainMap || (m.GainMapError != nil) != tc.gainMapError {
				t.Fatalf("gain map %v, GainMapError %v", m.GainMap != nil, m.GainMapError)
			}
			if tc.exif == "" && m.Exif != nil || string(m.Exif) != tc.exif {
				t.Errorf("Exif %q, want %q", m.Exif, tc.exif)
			}
			if tc.asIs != "" {
				if string(m.XMP) != tc.asIs {
					t.Errorf("XMP %q, want it as the file holds it", m.XMP)
				}
				return
			}
			if tc.xmp == nil {
				if m.XMP != nil {
					t.Errorf("XMP %q, want nil", m.XMP)
				}
				return
			}
			if len(m.XMP) > maxXMP {
				t.Errorf("XMP of %d bytes, more than an APP1 segment holds", len(m.XMP))
			}
			p, err := parseRDF(m.XMP, math.MaxInt)
			if err != nil {
				t.Fatalf("parseRDF of XMP %q: %v", m.XMP, err)
			}
			if got := canonicalRDF(p); !slices.Equal(got, tc.xmp) {
				t.Errorf("XMP holds %q, want %q", got, tc.xmp)
			}
			for _, ns := range p.namespaces() {
				if ns == nsHDRGM || ns == nsContainer || ns == nsItem {
					t.Errorf("XMP uses the namespace %s:\n%s", ns, m.XMP)
				}
			}
		})
	}
}
