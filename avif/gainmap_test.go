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

package avif

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/ultrahdr"
)

// decodeGainMapFixture returns what DecodeGainMap returns for the file
// name under testdata.
func decodeGainMapFixture(t *testing.T, name string) *GainMapImage {
	t.Helper()
	g, err := DecodeGainMap(bytes.NewReader(readFixture(t, name)))
	if err != nil {
		t.Fatalf("DecodeGainMap: %v", err)
	}
	return g
}

// recoveryModel returns the recovery value of channel c of the gain map
// m at (x, y): the sample over its largest value for a single-channel
// gain map, and for a YCbCr one the colour that the conversion of JFIF,
// ITU-T T.871, Section 7, gives without rounding, clamped to [0, 255].
func recoveryModel(m image.Image, x, y, c int) float64 {
	switch m := m.(type) {
	case *image.Gray:
		return float64(m.GrayAt(x, y).Y) / 255
	case *image.Gray16:
		return float64(m.Gray16At(x, y).Y) / 65535
	case *image.YCbCr:
		yc := m.YCbCrAt(x, y)
		yy, cb, cr := float64(yc.Y), float64(yc.Cb)-128, float64(yc.Cr)-128
		v := [3]float64{yy + 1.402*cr, yy - 0.344136*cb - 0.714136*cr, yy + 1.772*cb}[c]
		return min(max(v, 0), 255) / 255
	}
	panic("gain map of another type")
}

// TestGainMapHDR checks HDR on the fixtures whose gain map has the size
// of the base image, so that it is sampled at each pixel, against the
// formula of Ultra HDR v1.1, "Use the gain map to create the adapted HDR
// rendition", in float64: on the base image that HDRImage.Linear
// converts, in the primaries of the alternate rendition when the
// metadata does not use the base colour space, at a display boost of 1,
// which gives the base image, of half the alternate headroom and without
// a limit.
func TestGainMapHDR(t *testing.T) {
	for _, tc := range []struct {
		name      string
		primaries Primaries
	}{
		{"gainmap-420.avif", BT709},
		{"gainmap-bt2100-10bit.avif", BT2100},
	} {
		g := decodeGainMapFixture(t, tc.name)
		md := g.Metadata
		for _, boost := range []float64{1, math.Exp2(md.HDRCapacityMax / 2), math.Inf(1)} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := g.HDR(boost)
				if err != nil {
					t.Fatalf("HDR(%g): %v", boost, err)
				}
				if got.Primaries != tc.primaries {
					t.Errorf("primaries %v, want %v", got.Primaries, tc.primaries)
				}
				base, err := (&HDRImage{Pixels: g.Base, Color: g.Color}).Linear(ReferenceWhite, DefaultHLGPeak)
				if err != nil {
					t.Fatal(err)
				}
				if err := base.ConvertPrimaries(tc.primaries); err != nil {
					t.Fatal(err)
				}
				if got.Rect != base.Rect {
					t.Fatalf("bounds %v, want %v", got.Rect, base.Rect)
				}
				weight := min(max((math.Log2(boost)-md.HDRCapacityMin)/(md.HDRCapacityMax-md.HDRCapacityMin), 0), 1)
				gb := g.GainMap.Bounds()
				for y := range base.Rect.Dy() {
					for x := range base.Rect.Dx() {
						br, bg, bb := base.RGB(x, y)
						gr, gg, gbl := got.RGB(x, y)
						for c, b := range [3]float32{br, bg, bb} {
							l := math.Pow(recoveryModel(g.GainMap, gb.Min.X+x, gb.Min.Y+y, c), 1/md.Gamma[c])
							want := (float64(b)+md.OffsetSDR[c])*math.Exp2(weight*(md.GainMapMin[c]*(1-l)+md.GainMapMax[c]*l)) - md.OffsetHDR[c]
							v := float64([3]float32{gr, gg, gbl}[c])
							if math.Abs(v-want) > 1e-5*math.Abs(want)+1e-6 {
								t.Fatalf("boost %g, (%d, %d) channel %d: %g, want %g", boost, x, y, c, v, want)
							}
						}
					}
				}
			})
		}
	}
}

// TestGainMapHDRErrors checks the errors of HDR: ErrNoGainMap without a
// gain map, an UnsupportedError for a base image or, when the gain map is
// applied in its colour space, an alternate rendition that it cannot
// convert, and an error of the package for a display boost below 1. An
// alternate rendition of unspecified primaries takes those of the base
// image, as libavif takes them.
func TestGainMapHDRErrors(t *testing.T) {
	if _, err := (&GainMapImage{}).HDR(2); err != ErrNoGainMap {
		t.Errorf("HDR of a GainMapImage without a gain map: %v, want ErrNoGainMap", err)
	}
	for _, tc := range []struct {
		name        string
		change      func(g *GainMapImage)
		unsupported bool
		primaries   Primaries
	}{
		{"ICC profile of the base image", func(g *GainMapImage) { g.Color.ICCProfile = []byte("a profile") }, true, 0},
		{"base image of unknown transfer characteristics", func(g *GainMapImage) { g.Color.CICP.TransferCharacteristics = 2 }, true, 0},
		{"ICC profile of the alternate rendition", func(g *GainMapImage) {
			g.Metadata.UseBaseColorSpace = false
			g.Alternate.ICCProfile = []byte("a profile")
		}, true, 0},
		{"ICC profile of an alternate rendition not used", func(g *GainMapImage) { g.Alternate.ICCProfile = []byte("a profile") }, false, BT709},
		{"alternate rendition of other primaries", func(g *GainMapImage) {
			g.Metadata.UseBaseColorSpace = false
			g.Alternate.CICP.ColorPrimaries = 5
		}, true, 0},
		{"alternate rendition of Display P3", func(g *GainMapImage) {
			g.Metadata.UseBaseColorSpace = false
			g.Alternate.CICP.ColorPrimaries = 12
		}, false, DisplayP3},
		{"alternate rendition of unspecified primaries", func(g *GainMapImage) {
			g.Metadata.UseBaseColorSpace = false
			g.Alternate.CICP.ColorPrimaries = 2
		}, false, BT709},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := decodeGainMapFixture(t, "gainmap-420.avif")
			tc.change(g)
			m, err := g.HDR(4)
			var ue UnsupportedError
			switch {
			case tc.unsupported && !errors.As(err, &ue):
				t.Errorf("HDR: %v, want an UnsupportedError", err)
			case !tc.unsupported && err != nil:
				t.Errorf("HDR: %v", err)
			case !tc.unsupported && m.Primaries != tc.primaries:
				t.Errorf("primaries %v, want %v", m.Primaries, tc.primaries)
			}
		})
	}
	g := decodeGainMapFixture(t, "gainmap-420.avif")
	for _, boost := range []float64{0.5, math.NaN()} {
		if _, err := g.HDR(boost); err == nil || !strings.HasPrefix(err.Error(), "avif: ") {
			t.Errorf("HDR(%g): %v, want an error of the package", boost, err)
		}
	}
}

// roundedMetadata returns md with each value rounded to the nearest
// fraction of ISO 21496-1 metadata, as EncodeGainMap writes it and
// DecodeGainMap reads it back.
func roundedMetadata(t *testing.T, md *GainMapMetadata) *GainMapMetadata {
	t.Helper()
	in := md.internal()
	f, err := gainmap.ToISO(&in)
	if err != nil {
		t.Fatal(err)
	}
	r := f.Metadata()
	return &GainMapMetadata{
		GainMapMin: r.GainMapMin, GainMapMax: r.GainMapMax, Gamma: r.Gamma,
		OffsetSDR: r.OffsetSDR, OffsetHDR: r.OffsetHDR,
		HDRCapacityMin: r.HDRCapacityMin, HDRCapacityMax: r.HDRCapacityMax,
		UseBaseColorSpace: md.UseBaseColorSpace,
	}
}

// smoothSDR returns an opaque image of w × h pixels whose colours change
// smoothly, which 4:2:0 subsampling and the AV1 encoder keep closely.
func smoothSDR(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetRGBA(x, y, color.RGBA{uint8(32 + 160*x/w), uint8(48 + 128*y/h), uint8(200 - 120*x/w), 0xff})
		}
	}
	return m
}

// brightened returns the linear version of sdr in the primaries p,
// brightened towards the right by up to 3 stops, as an HDR rendition of
// sdr, and the same in BT709 primaries.
func brightened(t *testing.T, sdr image.Image, p Primaries) (hdr, want *LinearImage) {
	t.Helper()
	lin, err := (&HDRImage{Pixels: sdr, Color: Color{CICP: CICP{ColorPrimaries: cicpBT709, TransferCharacteristics: cicpSRGB}}}).Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	w, h := lin.Rect.Dx(), lin.Rect.Dy()
	for y := range h {
		for x := range w {
			i := y*lin.Stride + 3*x
			for c := range 3 {
				lin.Pix[i+c] *= float32(math.Exp2(3 * float64(x) / float64(w)))
			}
		}
	}
	want = &LinearImage{Pix: slices.Clone(lin.Pix), Stride: lin.Stride, Rect: lin.Rect, Primaries: BT709}
	if err := lin.ConvertPrimaries(p); err != nil {
		t.Fatal(err)
	}
	return lin, want
}

// TestGenerateGainMap checks that GenerateGainMap returns the gain map
// and metadata that ultrahdr.GenerateGainMap returns for the same
// renditions and options, with the colour descriptions that it documents,
// and that the HDR rendition survives GenerateGainMap, EncodeGainMap,
// DecodeGainMap and GainMapImage.HDR. The base image and the gain map are
// compressed, so the reconstruction is compared in stops, log2 of the
// luminance plus OffsetHDR, as the ultrahdr test of GenerateGainMap
// compares it.
func TestGenerateGainMap(t *testing.T) {
	const w, h = 96, 64
	sdr := smoothSDR(w, h)
	hdr, want := brightened(t, sdr, BT2100)
	pix := slices.Clone(hdr.Pix)
	lum := func(p []float32, i int) float64 {
		return 0.2126*float64(p[i]) + 0.7152*float64(p[i+1]) + 0.0722*float64(p[i+2])
	}
	for _, tc := range []struct {
		o           *GainMapOptions
		mean, worst float64
	}{
		{nil, 0.02, 0.1},
		{&GainMapOptions{Scale: 1, MultiChannel: true, Gamma: 1, OffsetSDR: 1.0 / 64, OffsetHDR: 1.0 / 64}, 0.02, 0.1},
		{&GainMapOptions{Primaries: BT709, Scale: 3, Gamma: 2, OffsetSDR: 1.0 / 32, OffsetHDR: 1.0 / 32}, 0.03, 0.15},
	} {
		o := tc.o
		m, err := GenerateGainMap(sdr, hdr, o)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(hdr.Pix, pix) || hdr.Primaries != BT2100 {
			t.Fatal("GenerateGainMap changed the HDR rendition")
		}
		uo := (*ultrahdr.GainMapOptions)(nil)
		if o != nil {
			uo = &ultrahdr.GainMapOptions{Primaries: ultrahdr.Primaries(o.Primaries), Scale: o.Scale, MultiChannel: o.MultiChannel, Gamma: o.Gamma, OffsetSDR: o.OffsetSDR, OffsetHDR: o.OffsetHDR}
		}
		u, err := ultrahdr.GenerateGainMap(sdr, &ultrahdr.LinearImage{Pix: hdr.Pix, Stride: hdr.Stride, Rect: hdr.Rect, Primaries: ultrahdr.BT2100}, uo)
		if err != nil {
			t.Fatal(err)
		}
		um := u.Metadata
		wantMD := &GainMapMetadata{
			GainMapMin: um.GainMapMin, GainMapMax: um.GainMapMax, Gamma: um.Gamma,
			OffsetSDR: um.OffsetSDR, OffsetHDR: um.OffsetHDR,
			HDRCapacityMin: um.HDRCapacityMin, HDRCapacityMax: um.HDRCapacityMax,
			UseBaseColorSpace: true,
		}
		if !reflect.DeepEqual(m.GainMap, u.GainMap) || !reflect.DeepEqual(m.Metadata, wantMD) {
			t.Errorf("options %+v: gain map and metadata %+v differ from those of ultrahdr, %+v", o, m.Metadata, wantMD)
		}
		wantColor := Color{CICP: CICP{ColorPrimaries: cicpBT709, TransferCharacteristics: cicpSRGB, MatrixCoefficients: 6, FullRange: true}}
		wantAlt := wantColor
		wantAlt.CICP.TransferCharacteristics = cicpPQ
		if m.Base != image.Image(sdr) || !reflect.DeepEqual(m.Color, wantColor) || !reflect.DeepEqual(m.Alternate, wantAlt) || m.Exif != nil || m.XMP != nil || m.GainMapError != nil {
			t.Errorf("options %+v: GainMapImage %+v", o, m)
		}

		var buf bytes.Buffer
		if err := EncodeGainMap(&buf, m, &Options{Quality: 95, GainMapQuality: 95}); err != nil {
			t.Fatal(err)
		}
		d, err := DecodeGainMap(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if d.GainMapError != nil || !reflect.DeepEqual(d.Metadata, roundedMetadata(t, m.Metadata)) || !reflect.DeepEqual(d.Color, m.Color) || !reflect.DeepEqual(d.Alternate, m.Alternate) {
			t.Fatalf("options %+v: DecodeGainMap returned %+v, GainMapError %v", o, d, d.GainMapError)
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

// TestGenerateGainMapColor checks the colour descriptions that
// GenerateGainMap gives the base image and the alternate rendition for
// each of the primaries: those of o.Primaries, with the matrix
// coefficients that EncodeHDR writes for them.
func TestGenerateGainMapColor(t *testing.T) {
	sdr := smoothSDR(8, 8)
	for _, tc := range []struct {
		p          Primaries
		cp, matrix uint16
	}{
		{0, cicpBT709, 6},
		{BT709, cicpBT709, 6},
		{DisplayP3, cicpDisplayP3, 6},
		{BT2100, cicpBT2020, 9},
	} {
		hdr, _ := brightened(t, sdr, BT709)
		o := DefaultGainMapOptions()
		o.Primaries = tc.p
		m, err := GenerateGainMap(sdr, hdr, &o)
		if err != nil {
			t.Fatal(err)
		}
		c := CICP{ColorPrimaries: tc.cp, TransferCharacteristics: cicpSRGB, MatrixCoefficients: tc.matrix, FullRange: true}
		alt := c
		alt.TransferCharacteristics = cicpPQ
		if m.Color.CICP != c || m.Alternate.CICP != alt {
			t.Errorf("primaries %v: Color %+v and Alternate %+v, want %+v and %+v", tc.p, m.Color.CICP, m.Alternate.CICP, c, alt)
		}
	}
}

func TestGenerateGainMapErrors(t *testing.T) {
	sdr := smoothSDR(8, 8)
	hdr, _ := brightened(t, sdr, BT709)
	small, _ := brightened(t, smoothSDR(8, 4), BT709)
	nan := &LinearImage{Pix: slices.Clone(hdr.Pix), Stride: hdr.Stride, Rect: hdr.Rect, Primaries: BT709}
	nan.Pix[5] = float32(math.NaN())
	bad := DefaultGainMapOptions()
	bad.Primaries = BT2100 + 1
	for _, tc := range []struct {
		name string
		sdr  image.Image
		hdr  *LinearImage
		o    GainMapOptions
	}{
		{"no SDR rendition", nil, hdr, DefaultGainMapOptions()},
		{"no HDR rendition", sdr, nil, DefaultGainMapOptions()},
		{"unknown primaries", sdr, hdr, bad},
		{"HDR rendition of unknown primaries", sdr, &LinearImage{Pix: hdr.Pix, Stride: hdr.Stride, Rect: hdr.Rect, Primaries: 7}, DefaultGainMapOptions()},
		{"different sizes", sdr, small, DefaultGainMapOptions()},
		{"NaN sample", sdr, nan, DefaultGainMapOptions()},
		{"scale 0", sdr, hdr, GainMapOptions{Gamma: 1}},
		{"gamma 0", sdr, hdr, GainMapOptions{Scale: 1}},
		{"negative offset", sdr, hdr, GainMapOptions{Scale: 1, Gamma: 1, OffsetHDR: -1}},
	} {
		if _, err := GenerateGainMap(tc.sdr, tc.hdr, &tc.o); err == nil || !strings.HasPrefix(err.Error(), "avif: ") {
			t.Errorf("%s: GenerateGainMap returned %v, want an error of the package", tc.name, err)
		}
	}
}
