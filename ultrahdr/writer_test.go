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
	"image/color"
	"image/jpeg"
	"math"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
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
			fromISO, err := parseISO(gm.iso)
			if err != nil {
				t.Fatal(err)
			}
			if fromXMP != fromISO.md || !fromISO.useBaseColorSpace {
				t.Errorf("XMP metadata %+v, ISO 21496-1 metadata %+v", fromXMP, fromISO)
			}
			if minV, writerV, err := isoVersion(primary.iso); err != nil || minV != 0 || writerV != 0 || len(primary.iso) != 4 {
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

func TestToFraction(t *testing.T) {
	for _, tc := range []struct {
		v      float64
		signed bool
		want   fraction
	}{
		{0, true, fraction{0, 1}},
		{0.5, false, fraction{1, 2}},
		{-0.25, true, fraction{-1, 4}},
		{1.0 / 64, true, fraction{1, 64}},
		{3, false, fraction{3, 1}},
		{1.0 / 3, false, fraction{1, 3}},
		{math.MaxInt32, true, fraction{math.MaxInt32, 1}},
		{-math.MaxInt32, true, fraction{-math.MaxInt32, 1}},
		{math.MinInt32, true, fraction{math.MinInt32, 1}},
		{math.MinInt32 + 0.75, true, fraction{math.MinInt32 + 1, 1}},
		{math.MaxUint32, false, fraction{math.MaxUint32, 1}},
		{1e-12, false, fraction{0, 1}},
		{3e-10, false, fraction{1, 3333333333}},
	} {
		got, ok := toFraction(tc.v, tc.signed)
		if !ok || got != tc.want {
			t.Errorf("toFraction(%g, %v) = %v, %v; want %v", tc.v, tc.signed, got, ok, tc.want)
		}
	}
	for _, tc := range []struct {
		v      float64
		signed bool
	}{
		{-1, false}, {math.MaxInt32 + 1, true}, {math.MinInt32 - 1, true}, {math.MaxUint32 + 1, false},
		{math.NaN(), true}, {math.Inf(1), false},
	} {
		if got, ok := toFraction(tc.v, tc.signed); ok {
			t.Errorf("toFraction(%g, %v) = %v, want no fraction", tc.v, tc.signed, got)
		}
	}
	// Any value is held within the spacing of fractions of the field:
	// 1/(2·(2^32-1)) below 1, and a relative 2^-31 above it.
	for _, v := range []float64{math.Pi, -math.E, 1e-7 / 203, 0.1, 12345.678, -1234567.891, 2.5e9} {
		f, ok := toFraction(v, v < 0 || math.Abs(v) < math.MaxInt32)
		if !ok {
			t.Fatalf("toFraction(%g) failed", v)
		}
		if e := math.Abs(f.float() - v); e > 0.5/math.MaxUint32*max(1, math.Abs(v)*2) {
			t.Errorf("toFraction(%g) = %d/%d, off by %g", v, f.n, f.d, e)
		}
	}
}

// TestGenerateGainMap checks that an HDR rendition survives
// GenerateGainMap, EncodeAll, DecodeAll and Image.HDR. The base image and
// the gain map are compressed, so the reconstruction is compared in
// stops, log2 of the luminance plus OffsetHDR, on a smooth image: a
// single-channel gain map gives every channel the gain of the luminance,
// which the offsets shift for a dark channel, as the package
// documentation of internal/gainmap describes.
func TestGenerateGainMap(t *testing.T) {
	const w, h = 96, 64
	sdr := testRGBA(image.Rect(0, 0, w, h))
	lin, err := hdrcolor.FromSRGB(sdr, hdrcolor.BT709)
	if err != nil {
		t.Fatal(err)
	}
	// An HDR rendition in BT.2100 primaries: the SDR one brightened
	// towards the right by up to 3 stops.
	hdr := &LinearImage{Pix: lin.Pix, Stride: lin.Stride, Rect: lin.Rect, Primaries: BT709}
	for y := range h {
		for x := range w {
			i := 3 * (y*w + x)
			for c := range 3 {
				hdr.Pix[i+c] *= float32(math.Exp2(3 * float64(x) / w))
			}
		}
	}
	want := &LinearImage{Pix: append([]float32(nil), hdr.Pix...), Stride: hdr.Stride, Rect: hdr.Rect, Primaries: BT709}
	if err := hdr.ConvertPrimaries(BT2100); err != nil {
		t.Fatal(err)
	}
	pix := append([]float32(nil), hdr.Pix...)
	lum := func(p []float32, i int) float64 {
		return 0.2126*float64(p[i]) + 0.7152*float64(p[i+1]) + 0.0722*float64(p[i+2])
	}
	// A multi-channel gain map loses the resolution of its chroma to the
	// 4:2:0 subsampling of image/jpeg, which costs it more where the gains
	// of the channels differ, as the offsets make them in the shadows.
	for _, tc := range []struct {
		o           *GainMapOptions
		mean, worst float64
	}{
		{nil, 0.02, 0.1},
		{&GainMapOptions{Scale: 1, MultiChannel: true, Gamma: 1, OffsetSDR: 1.0 / 64, OffsetHDR: 1.0 / 64}, 0.02, 0.25},
	} {
		o := tc.o
		m, err := GenerateGainMap(sdr, hdr, o)
		if err != nil {
			t.Fatal(err)
		}
		if !slicesEqual(hdr.Pix, pix) || hdr.Primaries != BT2100 {
			t.Fatal("GenerateGainMap changed the HDR rendition")
		}
		if m.Base != sdr || m.Primaries != BT709 || m.ICCProfile != nil {
			t.Errorf("Image %+v", m)
		}
		file := encodeAll(t, m, &Options{Quality: 95, GainMapQuality: 95})
		d, err := DecodeAll(bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.HDR(math.Inf(1))
		if err != nil {
			t.Fatal(err)
		}
		var sum, worst float64
		off := m.Metadata.OffsetHDR[0]
		for i := 0; i < len(got.Pix); i += 3 {
			e := math.Abs(math.Log2(lum(got.Pix, i)+off) - math.Log2(lum(want.Pix, i)+off))
			sum += e
			worst = max(worst, e)
		}
		mean := sum / float64(w*h)
		t.Logf("options %+v: mean error %.4f stops, worst %.4f", o, mean, worst)
		if mean > tc.mean || worst > tc.worst {
			t.Errorf("options %+v: mean error %.4f stops, worst %.4f", o, mean, worst)
		}
	}
}

func TestGenerateGainMapErrors(t *testing.T) {
	sdr := testRGBA(image.Rect(0, 0, 8, 8))
	lin, err := FromPQ(sdr, BT2100, ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	small, err := FromPQ(testRGBA(image.Rect(0, 0, 8, 4)), BT709, ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	bad := func(f func(*GainMapOptions)) *GainMapOptions {
		o := DefaultGainMapOptions()
		f(&o)
		return &o
	}
	for _, tc := range []struct {
		name string
		sdr  image.Image
		hdr  *LinearImage
		o    *GainMapOptions
	}{
		{"nil-sdr", nil, lin, nil},
		{"nil-hdr", sdr, nil, nil},
		{"zero-options", sdr, lin, &GainMapOptions{}},
		{"scale", sdr, lin, bad(func(o *GainMapOptions) { o.Scale = 0 })},
		{"offset", sdr, lin, bad(func(o *GainMapOptions) { o.OffsetHDR = -1 })},
		{"primaries", sdr, lin, bad(func(o *GainMapOptions) { o.Primaries = 7 })},
		{"hdr-primaries", sdr, &LinearImage{Pix: lin.Pix, Stride: lin.Stride, Rect: lin.Rect}, nil},
		{"size", sdr, small, nil},
		{"short-pix", sdr, &LinearImage{Pix: lin.Pix[:10], Stride: lin.Stride, Rect: lin.Rect, Primaries: BT709}, nil},
		{"nan", sdr, func() *LinearImage {
			m := *lin
			m.Pix = append([]float32(nil), lin.Pix...)
			m.Pix[5] = float32(math.NaN())
			return &m
		}(), bad(func(o *GainMapOptions) { o.Primaries = BT2100 })},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if m, err := GenerateGainMap(tc.sdr, tc.hdr, tc.o); err == nil {
				t.Errorf("GenerateGainMap returned %+v", m)
			}
		})
	}
}

// TestFromPQHLG checks that FromPQ and FromHLG invert LinearImage.PQ and
// LinearImage.HLG.
func TestFromPQHLG(t *testing.T) {
	src := &LinearImage{Rect: image.Rect(0, 0, 4, 1), Stride: 12, Primaries: BT2100,
		Pix: []float32{0, 0.5, 1, 2, 3, 4, 0.25, 0.125, 3, 1, 1, 1}}
	pq, _, err := src.PQ(ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	hlg, _, err := src.HLG(ReferenceWhite, 1000)
	if err != nil {
		t.Fatal(err)
	}
	fromPQ, err := FromPQ(pq, BT2100, ReferenceWhite)
	if err != nil {
		t.Fatal(err)
	}
	fromHLG, err := FromHLG(hlg, BT2100, ReferenceWhite, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range src.Pix {
		for _, got := range []*LinearImage{fromPQ, fromHLG} {
			if math.Abs(float64(got.Pix[i]-v)) > 2e-3*max(1, float64(v)) || got.Primaries != BT2100 {
				t.Errorf("sample %d: %g, want %g", i, got.Pix[i], v)
			}
		}
	}
	if _, err := FromPQ(pq, 0, ReferenceWhite); err == nil {
		t.Error("FromPQ accepted primaries 0")
	}
	if _, err := FromHLG(hlg, BT709, ReferenceWhite, 0); err == nil {
		t.Error("FromHLG accepted a peak of 0")
	}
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
