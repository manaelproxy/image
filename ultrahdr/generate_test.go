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
	"math"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
)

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

// TestHugeImage checks that HDR, FromPQ, FromHLG and GenerateGainMap
// return an UnsupportedError, rather than panic, for an image whose linear
// version, of 12 bytes per pixel, takes more bytes than an int counts. An
// image.Rectangle is an image.Image without pixels, so nothing is
// allocated for it, and the check comes before any pixel is read. Where an
// int is 32 bits, the test includes a grayscale base image that DecodeAll
// decodes into 400 MB, which HDR's buffers of 4.8 GB overflowed.
func TestHugeImage(t *testing.T) {
	sizes := []image.Rectangle{image.Rect(0, 0, 1<<30, 1<<30)}
	if math.MaxInt == math.MaxInt32 {
		sizes = append(sizes, image.Rect(0, 0, 20000, 20000))
	}
	for _, m := range sizes {
		for name, f := range map[string]func() error{
			"HDR": func() error {
				img := &Image{Base: m, GainMap: image.NewGray(image.Rect(0, 0, 1, 1)), Metadata: publicMetadata(&testMetadata)}
				_, err := img.HDR(math.Inf(1))
				return err
			},
			"FromPQ": func() error {
				_, err := FromPQ(m, BT2100, ReferenceWhite)
				return err
			},
			"FromHLG": func() error {
				_, err := FromHLG(m, BT2100, ReferenceWhite, 1000)
				return err
			},
			"GenerateGainMap": func() error {
				hdr := &LinearImage{Pix: make([]float32, 3), Stride: 3, Rect: image.Rect(0, 0, 1, 1), Primaries: BT709}
				_, err := GenerateGainMap(m, hdr, nil)
				return err
			},
		} {
			t.Run(name+"/"+m.String(), func(t *testing.T) {
				var ue UnsupportedError
				if err := f(); !errors.As(err, &ue) {
					t.Errorf("got %v, want an UnsupportedError", err)
				}
			})
		}
	}
}
