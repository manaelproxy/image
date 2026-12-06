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

//go:build interop

package interop

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"testing"

	"manael.org/x/image/avif"
	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
	"manael.org/x/image/jpegxl"
	"manael.org/x/image/ultrahdr"
)

// TestJPEGXLEncodeGainMap checks the files that jpegxl.EncodeGainMap
// writes from the gain map that jpegxl.GenerateGainMap makes, single- and
// multi-channel, for a small opaque corpus image and an HDR rendition
// four times as bright. The bundle is the layout of
// JxlGainMapWriteBundle. A multi-channel gain map reconstructs that HDR
// rendition within the tolerance of the Ultra HDR checks; a
// single-channel one is a luminance gain, and the file reconstructs the
// HDR rendition of the gain map within that tolerance.
func TestJPEGXLEncodeGainMap(t *testing.T) {
	base := opaqueCorpus(t)
	src, err := hdrcolor.FromSRGB(base, hdrcolor.BT709)
	if err != nil {
		t.Fatal(err)
	}
	for i := range src.Pix {
		src.Pix[i] *= 4
	}
	lin := &jpegxl.LinearImage{Pix: src.Pix, Stride: src.Stride, Rect: src.Rect, Primaries: jpegxl.BT709}
	for _, multi := range []bool{false, true} {
		t.Run(boolName(multi), func(t *testing.T) {
			o := jpegxl.DefaultGainMapOptions()
			o.Scale = 1
			o.MultiChannel = multi
			m, err := jpegxl.GenerateGainMap(base, lin, &o)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := jpegxl.EncodeGainMap(&buf, m, &jpegxl.Options{Lossless: true}); err != nil {
				t.Fatal(err)
			}
			file := buf.Bytes()
			meta, color, icc, cs := splitJXLGainMap(t, file)
			if _, _, err := gainmap.ParseISO(meta); err != nil {
				t.Fatal(err)
			}
			if len(icc) != 0 {
				t.Fatalf("ICC profile of %d bytes", len(icc))
			}
			enc, err := jxl.ReadColorEncoding(color)
			if err != nil || enc.TransferFunction != jxl.PQ || enc.Primaries != jxl.SRGBPrimaries {
				t.Fatalf("colour encoding %+v, %v", enc, err)
			}
			if len(cs) < 2 || cs[0] != 0xff || cs[1] != 0x0a {
				t.Fatalf("codestream %x", cs[:min(8, len(cs))])
			}
			g, err := jpegxl.DecodeGainMap(bytes.NewReader(file))
			if err != nil || g.GainMapError != nil {
				t.Fatal(err, g.GainMapError)
			}
			got, err := g.HDR(math.Inf(1))
			if err != nil {
				t.Fatal(err)
			}
			if multi {
				if n, worst := hdrBeyond(got.Pix, got.Stride, src.Pix, src.Stride, src.Rect.Dx(), src.Rect.Dy(), m.Metadata.GainMapMin, m.Metadata.GainMapMax); n != 0 {
					t.Fatalf("%d samples differ from the source, by up to %g", n, worst)
				}
			}
			before, err := m.HDR(math.Inf(1))
			if err != nil {
				t.Fatal(err)
			}
			if n, worst := hdrBeyond(got.Pix, got.Stride, before.Pix, before.Stride, before.Rect.Dx(), before.Rect.Dy(), m.Metadata.GainMapMin, m.Metadata.GainMapMax); n != 0 {
				t.Fatalf("%d samples differ from the gain map's HDR rendition, by up to %g", n, worst)
			}
		})
	}
}

func boolName(v bool) string {
	if v {
		return "multi"
	}
	return "single"
}

// splitJXLGainMap returns the parts of the single uncompressed 'jhgm'
// box: metadata, colour encoding, compressed ICC profile and naked
// codestream, as JxlGainMapWriteBundle lays them out.
func splitJXLGainMap(t *testing.T, file []byte) (meta, color, icc, cs []byte) {
	t.Helper()
	z, err := jxlcontainer.NewReader(bytes.NewReader(file), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(z); err != nil {
		t.Fatal(err)
	}
	var bundle []byte
	for _, b := range z.Boxes() {
		if b.Type == (jxlcontainer.BoxType{'j', 'h', 'g', 'm'}) {
			if bundle != nil {
				t.Fatal("two jhgm boxes")
			}
			bundle = b.Data
		}
	}
	if len(bundle) < 8 || bundle[0] != 0 {
		t.Fatalf("bundle %d bytes", len(bundle))
	}
	b := bundle[1:]
	n := int(binary.BigEndian.Uint16(b))
	b = b[2:]
	if n > len(b) {
		t.Fatal("metadata longer than the bundle")
	}
	meta, b = b[:n], b[n:]
	if len(b) < 1 {
		t.Fatal("no colour-encoding length")
	}
	n, b = int(b[0]), b[1:]
	if n > len(b) {
		t.Fatal("colour encoding longer than the bundle")
	}
	color, b = b[:n], b[n:]
	if len(b) < 4 {
		t.Fatal("no ICC length")
	}
	n = int(binary.BigEndian.Uint32(b))
	b = b[4:]
	if n > len(b) {
		t.Fatal("ICC profile longer than the bundle")
	}
	return meta, color, b[:n], b[n:]
}

// hdrBeyond reports how many samples of got differ from want by more
// than the tolerance of the Ultra HDR checks, and the greatest such
// difference. min and max are the log2 content boosts of the gain map.
func hdrBeyond(got []float32, gotStride int, want []float32, wantStride, w, h int, min, max [3]float64) (int, float64) {
	n := 0
	worst := 0.0
	for y := range h {
		for x := range w {
			for c := range 3 {
				gv := float64(got[y*gotStride+x*3+c])
				wv := float64(want[y*wantStride+x*3+c])
				span := math.Abs(max[c]-min[c]) * uhdrMapTol * math.Ln2
				lim := uhdrAbsTol + (uhdrRelTol+span)*math.Max(math.Abs(gv), math.Abs(wv))
				if d := math.Abs(gv - wv); d > lim {
					n++
					worst = math.Max(worst, d)
				}
			}
		}
	}
	return n, worst
}

// TestJPEGXLEncodeGainMapReference checks that djxl decodes the primary
// image of a file that EncodeGainMap writes, and the naked gain map
// codestream, to the samples jpegxl.Decode returns.
func TestJPEGXLEncodeGainMapReference(t *testing.T) {
	djxl.resolve(t)
	base := opaqueCorpus(t)
	src, err := hdrcolor.FromSRGB(base, hdrcolor.BT709)
	if err != nil {
		t.Fatal(err)
	}
	for i := range src.Pix {
		src.Pix[i] *= 4
	}
	lin := &jpegxl.LinearImage{Pix: src.Pix, Stride: src.Stride, Rect: src.Rect, Primaries: jpegxl.BT709}
	for _, multi := range []bool{false, true} {
		t.Run(boolName(multi), func(t *testing.T) {
			o := jpegxl.DefaultGainMapOptions()
			o.Scale = 1
			o.MultiChannel = multi
			m, err := jpegxl.GenerateGainMap(base, lin, &o)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := jpegxl.EncodeGainMap(&buf, m, &jpegxl.Options{Lossless: true}); err != nil {
				t.Fatal(err)
			}
			file := buf.Bytes()
			z, err := jxlcontainer.NewReader(bytes.NewReader(file), true)
			if err != nil {
				t.Fatal(err)
			}
			baseCS, err := io.ReadAll(z)
			if err != nil {
				t.Fatal(err)
			}
			h, err := jxl.ParseHeaders(baseCS, 5)
			if err != nil {
				t.Fatal(err)
			}
			checkJPEGXLDecode(t, file, h, 0)
			_, _, _, gmCS := splitJXLGainMap(t, file)
			gh, err := jxl.ParseHeaders(gmCS, 5)
			if err != nil {
				t.Fatal(err)
			}
			checkJPEGXLDecode(t, gmCS, gh, 0)
		})
	}
}

// TestJPEGXLEncodeGainMapConverted checks that an Ultra HDR JPEG file and
// an AVIF file, read by ultrahdr.DecodeAll and avif.DecodeGainMap and
// written by jpegxl.EncodeGainMap, reconstruct the HDR rendition of the
// file they were read from within the tolerance of the Ultra HDR checks.
func TestJPEGXLEncodeGainMapConverted(t *testing.T) {
	base := opaqueCorpus(t)
	s, err := hdrcolor.FromSRGB(base, hdrcolor.BT709)
	if err != nil {
		t.Fatal(err)
	}
	for i := range s.Pix {
		s.Pix[i] *= 4
	}
	t.Run("ultrahdr", func(t *testing.T) {
		u, err := ultrahdr.GenerateGainMap(base, &ultrahdr.LinearImage{Pix: s.Pix, Stride: s.Stride, Rect: s.Rect, Primaries: ultrahdr.BT709}, &ultrahdr.GainMapOptions{Scale: 1, Gamma: 1, OffsetSDR: 1.0 / 64, OffsetHDR: 1.0 / 64})
		if err != nil {
			t.Fatal(err)
		}
		var jpg bytes.Buffer
		if err := ultrahdr.EncodeAll(&jpg, u, &ultrahdr.Options{Quality: 95, GainMapQuality: 95}); err != nil {
			t.Fatal(err)
		}
		got, err := ultrahdr.DecodeAll(&jpg)
		if err != nil || got.GainMap == nil || got.Metadata == nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		j := jpegxlFromUltra(got)
		checkConvertedHDR(t, j, func() (pix []float32, stride int, err error) {
			h, err := got.HDR(math.Inf(1))
			if err != nil {
				return nil, 0, err
			}
			return h.Pix, h.Stride, nil
		})
	})
	t.Run("avif", func(t *testing.T) {
		m, err := avif.GenerateGainMap(base, &avif.LinearImage{Pix: append([]float32(nil), s.Pix...), Stride: s.Stride, Rect: s.Rect, Primaries: avif.BT709}, &avif.GainMapOptions{Scale: 1, Gamma: 1, OffsetSDR: 1.0 / 64, OffsetHDR: 1.0 / 64})
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := avif.EncodeGainMap(&buf, m, &avif.Options{Quality: 100, GainMapQuality: 100}); err != nil {
			t.Fatal(err)
		}
		got, err := avif.DecodeGainMap(&buf)
		if err != nil || got.GainMap == nil || got.Metadata == nil || got.GainMapError != nil {
			t.Fatalf("DecodeGainMap: %v, %v", err, got.GainMapError)
		}
		j := jpegxlFromAVIF(got)
		checkConvertedHDR(t, j, func() (pix []float32, stride int, err error) {
			h, err := got.HDR(math.Inf(1))
			if err != nil {
				return nil, 0, err
			}
			return h.Pix, h.Stride, nil
		})
	})
}

func checkConvertedHDR(t *testing.T, m *jpegxl.GainMapImage, source func() ([]float32, int, error)) {
	t.Helper()
	var buf bytes.Buffer
	if err := jpegxl.EncodeGainMap(&buf, m, &jpegxl.Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	g, err := jpegxl.DecodeGainMap(&buf)
	if err != nil || g.GainMapError != nil {
		t.Fatal(err, g.GainMapError)
	}
	hdr, err := g.HDR(math.Inf(1))
	if err != nil {
		t.Fatal(err)
	}
	pix, stride, err := source()
	if err != nil {
		t.Fatal(err)
	}
	if n, worst := hdrBeyond(hdr.Pix, hdr.Stride, pix, stride, hdr.Rect.Dx(), hdr.Rect.Dy(), m.Metadata.GainMapMin, m.Metadata.GainMapMax); n != 0 {
		t.Fatalf("%d samples differ from the source HDR rendition, by up to %g", n, worst)
	}
}

func jpegxlFromUltra(u *ultrahdr.Image) *jpegxl.GainMapImage {
	p := jpegxl.BT709
	switch u.Primaries {
	case ultrahdr.DisplayP3:
		p = jpegxl.DisplayP3
	case ultrahdr.BT2100:
		p = jpegxl.BT2100
	}
	md := u.Metadata
	return &jpegxl.GainMapImage{
		Base: u.Base, Exif: u.Exif, XMP: u.XMP, GainMap: u.GainMap,
		Color:     jxlSRGB(p),
		Alternate: jxlPQ(p),
		Metadata: &jpegxl.GainMapMetadata{
			GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
			OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
			HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
			UseBaseColorSpace: true,
		},
	}
}

func jpegxlFromAVIF(g *avif.GainMapImage) *jpegxl.GainMapImage {
	p := jpegxl.BT709
	switch g.Color.CICP.ColorPrimaries {
	case 12:
		p = jpegxl.DisplayP3
	case 9:
		p = jpegxl.BT2100
	}
	md := g.Metadata
	alt := jxlPQ(p)
	if !md.UseBaseColorSpace {
		switch g.Alternate.CICP.ColorPrimaries {
		case 12:
			alt = jxlPQ(jpegxl.DisplayP3)
		case 9:
			alt = jxlPQ(jpegxl.BT2100)
		}
		switch g.Alternate.CICP.TransferCharacteristics {
		case 13:
			alt.TransferFunction = jpegxl.TransferFunctionSRGB
		case 16:
			alt.TransferFunction = jpegxl.TransferFunctionPQ
		case 18:
			alt.TransferFunction = jpegxl.TransferFunctionHLG
		case 8:
			alt.TransferFunction = jpegxl.TransferFunctionLinear
		}
	}
	return &jpegxl.GainMapImage{
		Base: g.Base, Exif: g.Exif, XMP: g.XMP, GainMap: g.GainMap,
		Color: jxlSRGB(p), Alternate: alt,
		Metadata: &jpegxl.GainMapMetadata{
			GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
			OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
			HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
			UseBaseColorSpace: md.UseBaseColorSpace,
		},
	}
}

func jxlSRGB(p jpegxl.Primaries) jpegxl.Color {
	c := jxlPQ(p)
	c.TransferFunction = jpegxl.TransferFunctionSRGB
	return c
}

func jxlPQ(p jpegxl.Primaries) jpegxl.Color {
	c := jpegxl.Color{
		ColorSpace: jpegxl.ColorSpaceRGB, WhitePoint: jpegxl.WhitePointD65,
		TransferFunction: jpegxl.TransferFunctionPQ, RenderingIntent: jpegxl.RenderingIntentRelative,
		ToneMapping: jpegxl.ToneMapping{IntensityTarget: 255},
	}
	switch p {
	case jpegxl.DisplayP3:
		c.ColorPrimaries = jpegxl.ColorPrimariesP3
	case jpegxl.BT2100:
		c.ColorPrimaries = jpegxl.ColorPrimariesBT2100
	default:
		c.ColorPrimaries = jpegxl.ColorPrimariesSRGB
	}
	return c
}
