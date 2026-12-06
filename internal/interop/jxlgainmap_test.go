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
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
	"manael.org/x/image/jpegxl"
)

// TestJPEGXLGainMap checks a gain map that internal/gainmap produced,
// carried in a bundle laid out as JxlGainMapWriteBundle in libjxl's
// lib/extras/gain_map.cc writes it. cjxl and djxl have no gain map flag,
// and the pinned tools are not a library that exports that function, so
// the bytes are that layout. djxl must decode the primary image, which it
// does not know holds a gain map, and the naked gain map codestream.
// GainMapImage.HDR must reconstruct the HDR rendition within the
// tolerance of the Ultra HDR checks.
func TestJPEGXLGainMap(t *testing.T) {
	djxl.resolve(t)
	base := opaqueCorpus(t)
	sdr, err := hdrcolor.FromSRGB(base, hdrcolor.BT709)
	if err != nil {
		t.Fatal(err)
	}
	hdr := hdrcolor.NewImage(sdr.Rect, sdr.Primaries)
	copy(hdr.Pix, sdr.Pix)
	for i := range hdr.Pix {
		hdr.Pix[i] *= 4
	}
	opts := gainmap.DefaultOptions()
	opts.Scale = 1
	opts.MultiChannel = true
	gm, md, err := gainmap.Generate(sdr, hdr, &opts)
	if err != nil {
		t.Fatal(err)
	}
	baseCS := encodeJXL(t, base)
	gmCS := encodeJXL(t, gm)
	file := jxlGainMapFile(t, baseCS, gmCS, md)
	h, err := jxl.ParseHeaders(baseCS, 5)
	if err != nil {
		t.Fatal(err)
	}
	checkJPEGXLDecode(t, file, h, 0)
	gh, err := jxl.ParseHeaders(gmCS, 5)
	if err != nil {
		t.Fatal(err)
	}
	checkJPEGXLDecode(t, gmCS, gh, 0)

	got, err := jpegxl.DecodeGainMap(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if got.GainMapError != nil || got.GainMap == nil || got.Metadata == nil {
		t.Fatalf("gain map %v, error %v", got.GainMap, got.GainMapError)
	}
	decoded, err := jpegxl.Decode(bytes.NewReader(file))
	if err != nil || !sameJXL(t, decoded, got.Base) {
		t.Fatal(err)
	}
	mapped, err := jpegxl.Decode(bytes.NewReader(gmCS))
	if err != nil || !sameJXL(t, mapped, got.GainMap) {
		t.Fatal(err)
	}
	out, err := got.HDR(math.Inf(1))
	if err != nil {
		t.Fatal(err)
	}
	if out.Primaries != jpegxl.BT709 || out.Rect != hdr.Rect {
		t.Fatalf("HDR %v %v", out.Primaries, out.Rect)
	}
	var worstX, worstY, worstC int
	worst, worstLim := 0.0, 0.0
	for y := range hdr.Rect.Dy() {
		for x := range hdr.Rect.Dx() {
			for c := range 3 {
				gv := float64(out.Pix[(y*out.Stride + x*3 + c)])
				wv := float64(hdr.Pix[(y*hdr.Stride + x*3 + c)])
				span := math.Abs(md.GainMapMax[c]-md.GainMapMin[c]) * uhdrMapTol * math.Ln2
				lim := uhdrAbsTol + (uhdrRelTol+span)*math.Max(math.Abs(gv), math.Abs(wv))
				if d := math.Abs(gv - wv); d > lim && d > worst {
					worst, worstLim = d, lim
					worstX, worstY, worstC = x, y, c
				}
			}
		}
	}
	if worst > 0 {
		t.Fatalf("pixel (%d, %d) channel %d differs by %g, more than %g", worstX, worstY, worstC, worst, worstLim)
	}
}

// opaqueCorpus returns a small opaque corpus image as an *image.RGBA.
func opaqueCorpus(tb testing.TB) *image.RGBA {
	tb.Helper()
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if !imagetest.Opaque(c.Image) || b.Dx() < 8 || b.Dy() < 8 || b.Dx()*b.Dy() > 64*64 {
			continue
		}
		m := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(m, m.Rect, c.Image, b.Min, draw.Src)
		return m
	}
	tb.Fatal("no small opaque corpus image")
	return nil
}

func encodeJXL(tb testing.TB, m image.Image) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := jpegxl.Encode(&buf, m, &jpegxl.Options{Lossless: true}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// jxlGainMapFile wraps the base codestream with a 'jhgm' box whose
// payload is the bundle JxlGainMapWriteBundle writes: version 0, a
// big-endian uint16 length and the metadata, a uint8 length and no
// colour encoding, a big-endian uint32 length and no ICC profile, and
// the naked gain map codestream.
func jxlGainMapFile(tb testing.TB, base, gm []byte, md *gainmap.Metadata) []byte {
	tb.Helper()
	f, err := gainmap.ToISO(md)
	if err != nil {
		tb.Fatal(err)
	}
	meta := gainmap.AppendISO(nil, &f, true)
	bundle := []byte{0}
	bundle = binary.BigEndian.AppendUint16(bundle, uint16(len(meta)))
	bundle = append(bundle, meta...)
	bundle = append(bundle, 0)
	bundle = binary.BigEndian.AppendUint32(bundle, 0)
	bundle = append(bundle, gm...)
	var buf bytes.Buffer
	box := jxlcontainer.Box{Type: jxlcontainer.BoxType{'j', 'h', 'g', 'm'}, Data: bundle}
	if err := jxlcontainer.Write(&buf, base, &jxlcontainer.WriteOptions{Boxes: []jxlcontainer.Box{box}}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

func sameJXL(tb testing.TB, a, b image.Image) bool {
	tb.Helper()
	if a.Bounds() != b.Bounds() || a.ColorModel() != b.ColorModel() {
		tb.Fatalf("%T %v, want %T %v", a, a.Bounds(), b, b.Bounds())
	}
	for y := a.Bounds().Min.Y; y < a.Bounds().Max.Y; y++ {
		for x := a.Bounds().Min.X; x < a.Bounds().Max.X; x++ {
			if a.At(x, y) != b.At(x, y) {
				// color.Color values from the standard image types are
				// comparable; a mismatch is reported by the samples.
				ca, cb := color.RGBA64Model.Convert(a.At(x, y)), color.RGBA64Model.Convert(b.At(x, y))
				if ca != cb {
					tb.Fatalf("pixel (%d, %d) is %v, want %v", x, y, ca, cb)
				}
			}
		}
	}
	return true
}
