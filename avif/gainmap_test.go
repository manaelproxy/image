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
	"math"
	"strings"
	"testing"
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
