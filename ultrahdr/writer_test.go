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
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/imagetest"
)

// testRGBA returns a w × h colour gradient at the given origin.
func testRGBA(r image.Rectangle) *image.RGBA {
	m := image.NewRGBA(r)
	w, h := r.Dx(), r.Dy()
	for y := range h {
		for x := range w {
			m.SetRGBA(r.Min.X+x, r.Min.Y+y, color.RGBA{uint8(x * 255 / w), uint8(y * 255 / h), 128, 255})
		}
	}
	return m
}

// testGray returns a w × h grayscale gain map.
func testGray(w, h int) *image.Gray {
	m := image.NewGray(image.Rect(0, 0, w, h))
	for i := range m.Pix {
		m.Pix[i] = uint8(i * 7)
	}
	return m
}

// encodeAll encodes m with EncodeAll and fails the test on an error.
func encodeAll(t *testing.T, m *Image, o *Options) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := EncodeAll(&buf, m, o); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// jpegOf returns img as jpeg.Encode writes it at quality q.
func jpegOf(t *testing.T, img image.Image, q int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// checkCodedAs fails unless got is what image/jpeg decodes from img
// encoded at quality q, so that EncodeAll keeps image/jpeg's coded data.
func checkCodedAs(t *testing.T, what string, got, img image.Image, q int) {
	t.Helper()
	want, err := jpeg.Decode(bytes.NewReader(jpegOf(t, img, q)))
	if err != nil {
		t.Fatal(err)
	}
	if d, err := imagetest.Compare(got, want, imagetest.CompareOptions{}); err != nil || d.Mismatched != 0 {
		t.Errorf("%s is not image/jpeg's encoding at quality %d: %v %v", what, q, d, err)
	}
}

// splitFile returns the primary image and the gain map image of an Ultra
// HDR file that EncodeAll wrote, as scanJPEG reads them, with the offset
// and size of the gain map image.
func splitFile(t *testing.T, b []byte) (primary, gm *jpegImage, s span) {
	t.Helper()
	primary, err := scanJPEG(b)
	if err != nil {
		t.Fatal(err)
	}
	s = span{off: primary.size, size: len(b) - primary.size}
	if gm, err = scanJPEG(b[s.off:]); err != nil {
		t.Fatal(err)
	}
	if gm.size != s.size {
		t.Fatalf("%d bytes after the gain map image", s.size-gm.size)
	}
	return primary, gm, s
}

func TestEncodeAll(t *testing.T) {
	icc := testICC(map[string][]byte{"cicp": cicpTag(12)})
	for _, tc := range []struct {
		name    string
		gainMap image.Image
		md      gainmap.Metadata
		icc     []byte
		p       Primaries
		o       *Options
	}{
		{"single-channel", testGray(16, 12), testMetadata, nil, 0, nil},
		{"per-channel", testRGBA(image.Rect(0, 0, 16, 12)), perChannelMetadata, nil, BT709, &Options{Quality: 90, GainMapQuality: 95}},
		{"display-p3", testGray(64, 48), testMetadata, icc, DisplayP3, &Options{Quality: 0, GainMapQuality: 200}},
		{"gain-map-offset", testRGBA(image.Rect(-3, 5, 13, 17)), testMetadata, icc, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := testRGBA(image.Rect(7, -2, 71, 46))
			in := &Image{Base: base, ICCProfile: tc.icc, Primaries: tc.p, GainMap: tc.gainMap, Metadata: publicMetadata(&tc.md)}
			file := encodeAll(t, in, tc.o)
			m, err := DecodeAll(bytes.NewReader(file))
			if err != nil {
				t.Fatal(err)
			}
			if m.GainMapError != nil || m.GainMap == nil {
				t.Fatalf("no gain map: %v", m.GainMapError)
			}
			// The test metadata are short binary fractions, which ISO
			// 21496-1 fractions hold exactly.
			if *m.Metadata != publicOf(tc.md) {
				t.Errorf("Metadata = %+v, want %+v", *m.Metadata, publicOf(tc.md))
			}
			if !bytes.Equal(m.ICCProfile, tc.icc) {
				t.Errorf("ICC profile of %d bytes, want %d", len(m.ICCProfile), len(tc.icc))
			}
			wantP := tc.p
			if tc.icc == nil {
				wantP = 0
			} else if wantP == 0 {
				wantP = DisplayP3
			}
			if m.Primaries != wantP {
				t.Errorf("Primaries %v, want %v", m.Primaries, wantP)
			}
			q, gq := DefaultQuality, DefaultGainMapQuality
			if tc.o != nil {
				q, gq = clampQuality(tc.o.Quality), clampQuality(tc.o.GainMapQuality)
			}
			checkCodedAs(t, "base image", m.Base, base, q)
			checkCodedAs(t, "gain map", m.GainMap, tc.gainMap, gq)
			if _, gray := tc.gainMap.(*image.Gray); gray != (m.GainMap.ColorModel() == color.GrayModel) {
				t.Errorf("gain map of %T decoded as %T", tc.gainMap, m.GainMap)
			}

			// Both kinds of metadata say the same, and both ways of
			// locating the gain map find it.
			primary, gm, s := splitFile(t, file)
			px, err := parseXMP(gm.xmp)
			if err != nil {
				t.Fatal(err)
			}
			fromXMP, err := px.metadata()
			if err != nil {
				t.Fatal(err)
			}
			fromISO, _, err := gainmap.ParseISO(gm.iso)
			if err != nil {
				t.Fatal(err)
			}
			if fromXMP != fromISO.Metadata || !fromISO.UseBaseColorSpace {
				t.Errorf("XMP metadata %+v, ISO 21496-1 metadata %+v", fromXMP, fromISO)
			}
			if minV, writerV, err := gainmap.ISOVersion(primary.iso); err != nil || minV != 0 || writerV != 0 || len(primary.iso) != 4 {
				t.Errorf("primary ISO 21496-1 payload % x", primary.iso)
			}
			pp, err := parseXMP(primary.xmp)
			if err != nil {
				t.Fatal(err)
			}
			if v, ok := pp.version(); !ok || v != "1.0" {
				t.Errorf("primary hdrgm:Version %q", v)
			}
			if got, ok, err := pp.gainMapSpan(primary.size, len(file)); err != nil || !ok || got != s {
				t.Errorf("GContainer locates %v, %v, %v; want %v", got, ok, err, s)
			}
			entries, err := parseMPF(primary.mpf)
			if err != nil {
				t.Fatal(err)
			}
			spans, err := mpfCandidates(entries, primary.mpfPos, primary.size, len(file))
			if err != nil || len(spans) != 1 || spans[0] != s || entries[0].size != uint32(primary.size) {
				t.Errorf("MPF lists %v (%v, primary of %d bytes); want %v", spans, err, entries[0].size, s)
			}
		})
	}
}

// TestEncodeAllDecodeAll checks that what DecodeAll returns is written
// again with the same metadata and profile, from files written by
// imagetest with XMP and with ISO 21496-1 metadata.
func TestEncodeAllDecodeAll(t *testing.T) {
	for _, u := range []*imagetest.UltraHDR{
		xmpFile(t, &perChannelMetadata, true),
		isoFile(t, &testMetadata),
	} {
		u.ICC = testICC(map[string][]byte{"cicp": cicpTag(9)})
		m, err := DecodeAll(bytes.NewReader(u.Assemble()))
		if err != nil {
			t.Fatal(err)
		}
		again, err := DecodeAll(bytes.NewReader(encodeAll(t, m, nil)))
		if err != nil {
			t.Fatal(err)
		}
		if again.GainMap == nil || *again.Metadata != *m.Metadata || !bytes.Equal(again.ICCProfile, m.ICCProfile) ||
			again.Primaries != BT2100 {
			t.Errorf("DecodeAll after EncodeAll: %+v, want %+v", again, m)
		}
	}
}

// TestEncodeAllWithoutGainMap checks that an Image without a gain map is
// written as a JPEG file that DecodeAll reads without one.
func TestEncodeAllWithoutGainMap(t *testing.T) {
	icc := testICC(map[string][]byte{"cicp": cicpTag(1)})
	base := image.NewGray(image.Rect(0, 0, 9, 7))
	for i := range base.Pix {
		base.Pix[i] = uint8(i * 5)
	}
	file := encodeAll(t, &Image{Base: base, ICCProfile: icc}, nil)
	m, err := DecodeAll(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if m.GainMap != nil || m.GainMapError != nil || !bytes.Equal(m.ICCProfile, icc) || m.Primaries != BT709 {
		t.Errorf("DecodeAll: %+v", m)
	}
	checkCodedAs(t, "base image", m.Base, base, DefaultQuality)
	if p, _ := scanJPEG(file); p.size != len(file) || p.xmp != nil || p.iso != nil || p.mpf != nil {
		t.Error("Ultra HDR segments in a file without a gain map")
	}
}

// TestEncodeAllLargeICC checks that a profile larger than one segment
// holds is split across segments that assembleICC joins again.
func TestEncodeAllLargeICC(t *testing.T) {
	icc := make([]byte, 2*maxICCChunk+100)
	for i := range icc {
		icc[i] = byte(i * 31)
	}
	m := &Image{Base: testRGBA(image.Rect(0, 0, 8, 8)), ICCProfile: icc, GainMap: testGray(2, 2), Metadata: publicMetadata(&testMetadata)}
	file := encodeAll(t, m, nil)
	p, _ := scanJPEG(file)
	if len(p.icc) != 3 {
		t.Errorf("%d ICC segments, want 3", len(p.icc))
	}
	got, err := DecodeAll(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.ICCProfile, icc) || got.GainMap == nil {
		t.Errorf("ICC profile of %d bytes and gain map %v", len(got.ICCProfile), got.GainMapError)
	}
}

// failWriter fails every write, and records whether there was one.
type failWriter struct{ called bool }

var errWrite = errors.New("write failed")

func (w *failWriter) Write([]byte) (int, error) {
	w.called = true
	return 0, errWrite
}

func TestEncodeAllErrors(t *testing.T) {
	base := testRGBA(image.Rect(0, 0, 64, 48))
	md := func(f func(*Metadata)) *Metadata {
		m := publicMetadata(&testMetadata)
		f(m)
		return m
	}
	good := publicMetadata(&testMetadata)
	for _, tc := range []struct {
		name        string
		m           *Image
		unsupported bool
	}{
		{"nil", nil, false},
		{"no-base", &Image{}, false},
		{"empty-base", &Image{Base: image.NewRGBA(image.Rect(3, 3, 3, 9))}, false},
		{"too-wide", &Image{Base: image.NewGray(image.Rect(0, 0, 65536, 1))}, false},
		{"metadata-without-gain-map", &Image{Base: base, Metadata: good}, false},
		{"gain-map-without-metadata", &Image{Base: base, GainMap: testGray(16, 12)}, false},
		{"empty-gain-map", &Image{Base: base, GainMap: image.NewGray(image.Rect(0, 0, 0, 12)), Metadata: good}, false},
		{"aspect-ratio", &Image{Base: base, GainMap: testGray(16, 4), Metadata: good}, false},
		{"larger-gain-map", &Image{Base: base, GainMap: testGray(128, 96), Metadata: good}, true},
		{"invalid-metadata", &Image{Base: base, GainMap: testGray(16, 12), Metadata: md(func(m *Metadata) { m.Gamma[1] = 0 })}, false},
		{"capacity", &Image{Base: base, GainMap: testGray(16, 12), Metadata: md(func(m *Metadata) { m.HDRCapacityMax = m.HDRCapacityMin })}, false},
		{"nan", &Image{Base: base, GainMap: testGray(16, 12), Metadata: md(func(m *Metadata) { m.GainMapMax[0] = math.NaN() })}, false},
		{"too-large-for-iso", &Image{Base: base, GainMap: testGray(16, 12), Metadata: md(func(m *Metadata) { m.GainMapMax = [3]float64{1 << 32, 1 << 32, 1 << 32} })}, false},
		{"rounded-capacity", &Image{Base: base, GainMap: testGray(16, 12), Metadata: md(func(m *Metadata) {
			m.HDRCapacityMin, m.HDRCapacityMax = 1, 1+1e-12
		})}, false},
		{"unknown-primaries", &Image{Base: base, Primaries: 9}, false},
		{"p3-without-icc", &Image{Base: base, Primaries: DisplayP3}, true},
		{"icc-mismatch", &Image{Base: base, Primaries: BT709, ICCProfile: testICC(map[string][]byte{"cicp": cicpTag(12)})}, false},
		{"icc-too-large", &Image{Base: base, ICCProfile: make([]byte, 255*maxICCChunk+1)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var w failWriter
			err := EncodeAll(&w, tc.m, nil)
			var fe FormatError
			var ue UnsupportedError
			if tc.unsupported && !errors.As(err, &ue) || !tc.unsupported && !errors.As(err, &fe) {
				t.Errorf("EncodeAll: %v (%T)", err, err)
			}
			if w.called {
				t.Error("EncodeAll wrote before returning an error")
			}
		})
	}
	t.Run("writer", func(t *testing.T) {
		err := EncodeAll(&failWriter{}, &Image{Base: base, GainMap: testGray(16, 12), Metadata: good}, nil)
		if !errors.Is(err, errWrite) {
			t.Errorf("EncodeAll: %v, want the writer's error", err)
		}
	})
}

// TestEncodeAllAlpha checks that EncodeAll writes the colour of a
// translucent image unassociated with its alpha, as GenerateGainMap reads
// it, so that the HDR rendition comes back from a translucent base image,
// and the samples of a translucent gain map are kept.
func TestEncodeAllAlpha(t *testing.T) {
	const w, h = 16, 16
	r := image.Rect(0, 0, w, h)
	nrgba := image.NewNRGBA(r)
	nrgba64 := image.NewNRGBA64(r)
	for i := range w * h {
		copy(nrgba.Pix[4*i:], []byte{255, 255, 255, 128})
		nrgba64.SetNRGBA64(i%w, i/w, color.NRGBA64{0xffff, 0xffff, 0xffff, 0x8000})
	}
	hdr := &LinearImage{Pix: make([]float32, 3*w*h), Stride: 3 * w, Rect: r, Primaries: BT709}
	for i := range hdr.Pix {
		hdr.Pix[i] = 4
	}
	for _, sdr := range []image.Image{nrgba, nrgba64} {
		m, err := GenerateGainMap(sdr, hdr, nil)
		if err != nil {
			t.Fatal(err)
		}
		d, err := DecodeAll(bytes.NewReader(encodeAll(t, m, &Options{Quality: 100, GainMapQuality: 100})))
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.HDR(math.Inf(1))
		if err != nil {
			t.Fatal(err)
		}
		for i, v := range got.Pix {
			if math.Abs(float64(v)-4) > 0.05 {
				t.Fatalf("%T: sample %d of the HDR rendition is %g, want 4", sdr, i, v)
			}
		}
	}

	gm := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for i := range 16 {
		copy(gm.Pix[4*i:], []byte{200, 200, 200, 64})
	}
	d, err := DecodeAll(bytes.NewReader(encodeAll(t, &Image{Base: testRGBA(r), GainMap: gm, Metadata: publicMetadata(&testMetadata)},
		&Options{Quality: 100, GainMapQuality: 100})))
	if err != nil || d.GainMap == nil {
		t.Fatalf("DecodeAll: %v, %v", err, d.GainMapError)
	}
	if c := color.GrayModel.Convert(d.GainMap.At(1, 1)).(color.Gray); c.Y < 198 || c.Y > 202 {
		t.Errorf("gain map sample %d, want 200", c.Y)
	}
	if !nrgba.Opaque() && nrgba.Pix[3] != 128 {
		t.Error("EncodeAll changed its input")
	}
}

// TestFileSize checks the size of the file that EncodeAll joins against
// the 4 GiB that MPF locates and against the most that a byte slice holds,
// for parts of sizes that an int of 32 bits holds and whose sum it does
// not, on every platform, against both a 32-bit and a 64-bit limit. Where
// an int is 32 bits it checks the limit that EncodeAll uses too.
func TestFileSize(t *testing.T) {
	const max32, max64 = math.MaxInt32, math.MaxInt64
	for _, tc := range []struct {
		mpf   bool
		sizes []int
		limit uint64
		want  uint64 // the size, or 0 for an UnsupportedError, 1 for a FormatError
	}{
		{true, []int{100, mpfSize, 1 << 20, 1 << 10}, max32, 100 + mpfSize + 1<<20 + 1<<10},
		{true, []int{max32 - 1, 1}, max32, max32},
		{true, []int{max32, 1}, max32, 0},
		{true, []int{100, mpfSize, 1 << 30, 1 << 30}, max32, 0},
		{true, []int{100, mpfSize, 1 << 30, 1 << 30}, max64, 100 + mpfSize + 1<<31},
		// The largest file that MPF locates, and one byte more.
		{true, []int{max32, max32, 1}, max64, math.MaxUint32},
		{true, []int{max32, max32, 2}, max64, 1},
		{true, []int{max32, max32, 2}, max32, 1},
		// A file without MPF has no limit of its own.
		{false, []int{max32, max32, 2}, max64, math.MaxUint32 + 1},
		{false, []int{max32, max32, 2}, max32, 0},
	} {
		n, err := fileSize(tc.limit, tc.mpf, tc.sizes...)
		var fe FormatError
		var ue UnsupportedError
		switch tc.want {
		case 0:
			if !errors.As(err, &ue) {
				t.Errorf("fileSize(%d, %t, %v) = %d, %v, want an UnsupportedError", tc.limit, tc.mpf, tc.sizes, n, err)
			}
		case 1:
			if !errors.As(err, &fe) {
				t.Errorf("fileSize(%d, %t, %v) = %d, %v, want a FormatError", tc.limit, tc.mpf, tc.sizes, n, err)
			}
		default:
			if err != nil || n != tc.want {
				t.Errorf("fileSize(%d, %t, %v) = %d, %v, want %d", tc.limit, tc.mpf, tc.sizes, n, err, tc.want)
			}
		}
	}
	if math.MaxInt == math.MaxInt32 {
		var ue UnsupportedError
		if _, err := fileSize(maxBuffer, true, 1<<30, 1<<30); !errors.As(err, &ue) {
			t.Errorf("fileSize of 2 GiB: %v, want an UnsupportedError", err)
		}
	}
}

// segment is a marker segment of a JPEG image.
type segment struct {
	marker  byte
	payload []byte
}

// headerSegments returns the marker segments of the JPEG image at the
// start of b from SOI to its first scan, which image/jpeg and EncodeAll
// write without fill bytes or extraneous data.
func headerSegments(t *testing.T, b []byte) []segment {
	t.Helper()
	var segs []segment
	for i := 2; ; {
		if i+4 > len(b) || b[i] != 0xff {
			t.Fatalf("no marker segment at offset %d", i)
		}
		m, n := b[i+1], int(b[i+2])<<8|int(b[i+3])
		segs = append(segs, segment{m, b[i+4 : i+2+n]})
		if m == markerSOS {
			return segs
		}
		i += 2 + n
	}
}

// testExif is big-endian Exif of a TIFF header and an empty IFD.
var testExif = []byte("MM\x00*\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00")

// TestEncodeAllMetadata checks the segments that EncodeAll writes for the
// Exif and XMP of an image with and without a gain map: Exif in the first
// segment after SOI, XMP after it, and the ISO 21496-1 version, the ICC
// profile and MPF after that; the XMP as given without a gain map, and
// merged with the container's otherwise; and that DecodeAll reads the
// file and returns the Exif and XMP, as checkDecodedMetadata describes.
func TestEncodeAllMetadata(t *testing.T) {
	icc := testICC(map[string][]byte{"cicp": cicpTag(1)})
	xmps := []string{
		testXMP,
		`<x:xmpmeta xmlns:x="adobe:ns:meta/"/>`,
		`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description rdf:about="" xmlns:a="u:a" a:b="c"/></rdf:RDF>`,
	}
	for _, gainMap := range []bool{false, true} {
		for _, exif := range [][]byte{nil, testExif, []byte("II*\x00")} {
			for _, xmp := range append([]string{""}, xmps...) {
				name := fmt.Sprintf("gain-map=%t/exif=%d/xmp=%d", gainMap, len(exif), len(xmp))
				t.Run(name, func(t *testing.T) {
					m := &Image{Base: testRGBA(image.Rect(0, 0, 32, 24)), ICCProfile: icc, Exif: exif}
					if xmp != "" {
						m.XMP = []byte(xmp)
					}
					if gainMap {
						m.GainMap, m.Metadata = testGray(8, 6), publicMetadata(&testMetadata)
					}
					file := encodeAll(t, m, nil)
					d, err := DecodeAll(bytes.NewReader(file))
					if err != nil {
						t.Fatal(err)
					}
					if (d.GainMap != nil) != gainMap || d.GainMapError != nil || !bytes.Equal(d.ICCProfile, icc) {
						t.Fatalf("DecodeAll: gain map %v, %v, ICC profile of %d bytes", d.GainMap, d.GainMapError, len(d.ICCProfile))
					}
					checkDecodedMetadata(t, d, m)
					segs := headerSegments(t, file)
					var app []segment
					for _, s := range segs {
						if s.marker == markerAPP1 || s.marker == markerAPP2 {
							app = append(app, s)
						}
					}
					var want []string
					if len(exif) != 0 {
						want = append(want, exifSignature)
					}
					if len(xmp) != 0 || gainMap {
						want = append(want, xmpNamespace)
					}
					if gainMap {
						want = append(want, isoNamespace)
					}
					want = append(want, iccSignature)
					if gainMap {
						want = append(want, mpfSignature)
					}
					if len(app) != len(want) || segs[0].marker != app[0].marker {
						t.Fatalf("%d APP1 and APP2 segments, want %q first", len(app), want)
					}
					for k, id := range want {
						if !bytes.HasPrefix(app[k].payload, []byte(id)) {
							t.Fatalf("APP segment %d starts with %q, want %q", k, app[k].payload[:min(len(app[k].payload), 12)], id)
						}
					}
					if len(exif) != 0 && (app[0].marker != markerAPP1 || !bytes.Equal(app[0].payload[len(exifSignature):], exif)) {
						t.Errorf("Exif segment % x, want the Exif % x", app[0].payload, exif)
					}
					primary, err := scanJPEG(file)
					if err != nil {
						t.Fatal(err)
					}
					switch {
					case !gainMap && !bytes.Equal(primary.xmp, m.XMP):
						t.Errorf("XMP %q, want it as given", primary.xmp)
					case gainMap && xmp != "":
						p, err := parseRDF(m.XMP, math.MaxInt)
						if err != nil {
							t.Fatal(err)
						}
						q, err := parseRDF(primary.xmp, math.MaxInt)
						if err != nil {
							t.Fatal(err)
						}
						if got, want := canonicalRDF(q, nsHDRGM, nsContainer), canonicalRDF(p); !slices.Equal(got, want) {
							t.Errorf("merged XMP holds %q, want %q", got, want)
						}
					}
					if gainMap {
						gm, err := scanJPEG(file[primary.size:])
						if err != nil {
							t.Fatal(err)
						}
						for _, s := range headerSegments(t, file[primary.size:]) {
							if s.marker == markerAPP1 && bytes.HasPrefix(s.payload, []byte(exifSignature)) {
								t.Error("Exif in the gain map image")
							}
						}
						if !bytes.Equal(gm.xmp, gainMapXMP(&testMetadata)) {
							t.Errorf("gain map XMP %q", gm.xmp)
						}
					}
				})
			}
		}
	}
}

// checkDecodedMetadata checks that DecodeAll returned in d the Exif and
// XMP of m, which EncodeAll wrote: the Exif as given, and the XMP as given
// without a gain map, and with one the properties of the XMP, or nil when
// it has none.
func checkDecodedMetadata(t *testing.T, d, m *Image) {
	t.Helper()
	if !bytes.Equal(d.Exif, m.Exif) || (d.Exif == nil) != (len(m.Exif) == 0) {
		t.Errorf("DecodeAll returned Exif %q, want %q", d.Exif, m.Exif)
	}
	if m.GainMap == nil || len(m.XMP) == 0 {
		if !bytes.Equal(d.XMP, m.XMP) || (d.XMP == nil) != (len(m.XMP) == 0) {
			t.Errorf("DecodeAll returned XMP %q, want %q", d.XMP, m.XMP)
		}
		return
	}
	p, err := parseRDF(m.XMP, math.MaxInt)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.props) == 0 {
		if d.XMP != nil {
			t.Errorf("DecodeAll returned XMP %q for XMP without properties", d.XMP)
		}
		return
	}
	q, err := parseRDF(d.XMP, math.MaxInt)
	if err != nil {
		t.Fatalf("DecodeAll returned XMP %q that parseRDF rejects: %v", d.XMP, err)
	}
	if got, want := canonicalRDF(q), canonicalRDF(p); !slices.Equal(got, want) || q.about != p.about {
		t.Errorf("DecodeAll returned XMP about %q holding %q, want about %q %q", q.about, got, p.about, want)
	}
}

// TestEncodeAllMetadataMemory checks what EncodeAll allocates for XMP of
// an image with a gain map at the 16 MiB bound whose merged packet would
// be far longer than the XMP: property elements that share a long
// xml:lang, which the merged packet writes with each of them, the
// elements of one property in a namespace with a long prefix, which it
// writes with each of their names, and namespaces of quotation marks,
// which it declares with each escaped; and for a start tag of as many
// attributes as fit, which encoding/xml would read whole. EncodeAll
// returns a FormatError for each, and takes at most the XMP and the few
// MiB that its documentation gives.
func TestEncodeAllMetadataMemory(t *testing.T) {
	const slack = 4 << 20
	// fill returns open, then item repeated as often as fits in an XMP
	// packet of the largest size with end, then end. item may hold %d,
	// which is replaced with the number of the item.
	fill := func(open, item, end string) []byte {
		b := []byte(open)
		for k := 0; ; k++ {
			s := item
			if strings.Contains(item, "%d") {
				s = strings.ReplaceAll(item, "%d", strconv.Itoa(k))
			}
			if len(b)+len(s)+len(end) > maxMetadata {
				break
			}
			b = append(b, s...)
		}
		return append(b, end...)
	}
	long := strings.Repeat("a", 30000)
	for _, tc := range []struct {
		name string
		xmp  []byte
	}{
		{"property elements in a long xml:lang", fill(
			`<rdf:RDF xmlns:rdf="`+nsRDF+`"><rdf:Description xmlns:a="u:a" xml:lang="`+long+`">`,
			`<a:p%d/>`, `</rdf:Description></rdf:RDF>`)},
		{"property element of a long prefix", fill(
			`<rdf:RDF xmlns:rdf="`+nsRDF+`" xmlns:`+long+`="u:a"><rdf:Description xmlns:a="u:a"><a:p>`,
			"<a:x/>", `</a:p></rdf:Description></rdf:RDF>`)},
		{"namespaces of quotation marks", fill(
			`<rdf:RDF xmlns:rdf="`+nsRDF+`"><rdf:Description>`,
			`<a:p xmlns:a='u:%d`+strings.Repeat(`"`, 60000)+`'/>`, `</rdf:Description></rdf:RDF>`)},
		{"start tag of many attributes", fill(
			`<rdf:RDF xmlns:rdf="`+nsRDF+`"><rdf:Description xmlns:a="u:a"`,
			` a:p%d=""`, `/></rdf:RDF>`)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.xmp) < maxMetadata-1<<16 {
				t.Fatalf("XMP of %d bytes, want nearly %d", len(tc.xmp), maxMetadata)
			}
			m := &Image{Base: testRGBA(image.Rect(0, 0, 16, 12)), XMP: tc.xmp, GainMap: testGray(4, 3), Metadata: publicMetadata(&testMetadata)}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			err := EncodeAll(io.Discard, m, nil)
			runtime.ReadMemStats(&after)
			var fe FormatError
			if !errors.As(err, &fe) {
				t.Errorf("EncodeAll: %v (%T), want a FormatError", err, err)
			}
			n := after.TotalAlloc - before.TotalAlloc
			t.Logf("%d-byte XMP, %d bytes allocated: %v", len(tc.xmp), n, err)
			if limit := uint64(len(tc.xmp) + slack); n > limit {
				t.Errorf("EncodeAll allocated %d bytes, more than the %d of the XMP and %d", n, len(tc.xmp), slack)
			}
		})
	}
}

// TestEncodeAllMetadataErrors checks the errors that EncodeAll returns,
// before writing anything, for Exif and XMP that it does not write, and
// that it writes those at its bounds.
func TestEncodeAllMetadataErrors(t *testing.T) {
	big := func(prefix string, n int) []byte {
		b := bytes.Repeat([]byte{'a'}, n)
		copy(b, prefix)
		return b
	}
	// An XMP packet with a property of n bytes, and the n that makes its
	// merged packet as large as an APP1 segment holds.
	sized := func(n int) []byte {
		return fmt.Appendf(nil, `<rdf:RDF xmlns:rdf="%s"><rdf:Description xmlns:a="u:a" a:b="%s"/></rdf:RDF>`, nsRDF, strings.Repeat("v", n))
	}
	p, err := parseRDF(sized(0), math.MaxInt)
	if err != nil {
		t.Fatal(err)
	}
	fits := maxXMP - len(mergedXMP(math.MaxUint32, p))
	for _, tc := range []struct {
		name    string
		gainMap bool
		icc     []byte
		exif    []byte
		xmp     []byte
		want    error // nil, a FormatError or an UnsupportedError
	}{
		{"exif-without-byte-order-mark", false, nil, append([]byte(exifSignature), testExif...), nil, FormatError("")},
		{"exif-short", false, nil, []byte("MM\x00"), nil, FormatError("")},
		{"exif-largest", true, nil, big("II*\x00", maxExif), nil, nil},
		{"exif-too-large-for-segment", false, nil, big("II*\x00", maxExif+1), nil, FormatError("")},
		{"exif-too-large", false, nil, big("II*\x00", maxMetadata+1), nil, UnsupportedError("")},
		{"icc-too-large", false, big("", maxMetadata+1), nil, nil, UnsupportedError("")},
		{"xmp-largest", false, nil, nil, big("", maxXMP), nil},
		{"xmp-too-large-for-segment", false, nil, nil, big("", maxXMP+1), FormatError("")},
		{"xmp-too-large", true, nil, nil, big("", maxMetadata+1), UnsupportedError("")},
		{"xmp-not-rdf", true, nil, nil, []byte("not XML"), FormatError("")},
		{"xmp-not-rdf-without-gain-map", false, nil, nil, []byte("not XML"), nil},
		{"xmp-hdrgm", true, nil, nil, []byte(`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xmlns:h="` + nsHDRGM + `" h:Version="1.0"/></rdf:RDF>`), FormatError("")},
		{"xmp-hdrgm-without-gain-map", false, nil, nil, []byte(`<rdf:RDF xmlns:rdf="` + nsRDF + `"><rdf:Description xmlns:h="` + nsHDRGM + `" h:Version="1.0"/></rdf:RDF>`), nil},
		{"xmp-container", true, nil, nil, []byte(`<rdf:RDF xmlns:rdf="` + nsRDF + `" xmlns:a="u:a"><rdf:Description><a:b><c:Directory xmlns:c="` + nsContainer + `"/></a:b></rdf:Description></rdf:RDF>`), FormatError("")},
		{"xmp-item", true, nil, nil, []byte(`<rdf:RDF xmlns:rdf="` + nsRDF + `" xmlns:a="u:a"><rdf:Description><a:b xmlns:i="` + nsItem + `" i:Length="1"/></rdf:Description></rdf:RDF>`), FormatError("")},
		{"xmp-merged-largest", true, nil, nil, sized(fits), nil},
		{"xmp-merged-too-large", true, nil, nil, sized(fits + 1), FormatError("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &Image{Base: testRGBA(image.Rect(0, 0, 16, 12)), ICCProfile: tc.icc, Exif: tc.exif, XMP: tc.xmp}
			if tc.gainMap {
				m.GainMap, m.Metadata = testGray(4, 3), publicMetadata(&testMetadata)
			}
			var buf bytes.Buffer
			err := EncodeAll(&buf, m, nil)
			var fe FormatError
			var ue UnsupportedError
			switch tc.want.(type) {
			case nil:
				if err != nil {
					t.Fatalf("EncodeAll: %v", err)
				}
				if _, err := DecodeAll(&buf); err != nil {
					t.Errorf("DecodeAll: %v", err)
				}
				return
			case FormatError:
				if !errors.As(err, &fe) {
					t.Errorf("EncodeAll: %v (%T), want a FormatError", err, err)
				}
			case UnsupportedError:
				if !errors.As(err, &ue) {
					t.Errorf("EncodeAll: %v (%T), want an UnsupportedError", err, err)
				}
			}
			if buf.Len() != 0 {
				t.Error("EncodeAll wrote before returning an error")
			}
		})
	}
}
