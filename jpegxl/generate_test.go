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

package jpegxl

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"io"
	"math"
	"reflect"
	"slices"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// scaledLinear returns the sRGB image m as linear light in primaries p,
// each sample multiplied by scale.
func scaledLinear(tb testing.TB, m image.Image, p Primaries, scale float32) *LinearImage {
	tb.Helper()
	s, err := hdrcolor.FromSRGB(m, hdrcolor.Primaries(p))
	if err != nil {
		tb.Fatal(err)
	}
	for i := range s.Pix {
		s.Pix[i] *= scale
	}
	return &LinearImage{Pix: s.Pix, Stride: s.Stride, Rect: s.Rect, Primaries: p}
}

func mustGainMap(tb testing.TB, multi bool) *GainMapImage {
	tb.Helper()
	sdr := filledRGBA(8, 6)
	o := DefaultGainMapOptions()
	o.Scale = 1
	o.MultiChannel = multi
	m, err := GenerateGainMap(sdr, scaledLinear(tb, sdr, BT709, 4), &o)
	if err != nil {
		tb.Fatal(err)
	}
	return m
}

func TestGenerateGainMap(t *testing.T) {
	sdr := filledRGBA(8, 6)
	def := DefaultGainMapOptions()
	if def.Scale != 4 || def.Gamma != 1 || def.OffsetSDR != 1.0/64 || def.MultiChannel || def.Primaries != BT709 {
		t.Fatalf("defaults %+v", def)
	}
	for _, multi := range []bool{false, true} {
		o := def
		o.Scale = 2
		o.MultiChannel = multi
		m, err := GenerateGainMap(sdr, scaledLinear(t, sdr, BT709, 4), &o)
		if err != nil {
			t.Fatal(err)
		}
		if m.Base != sdr {
			t.Fatal("base image was replaced")
		}
		b := m.GainMap.Bounds()
		if b.Min != (image.Point{}) || b.Dx() != 4 || b.Dy() != 3 {
			t.Fatalf("gain map bounds %v", b)
		}
		if _, gray := m.GainMap.(*image.Gray); gray == multi {
			t.Fatalf("gain map %T, multi %v", m.GainMap, multi)
		}
		if !m.Metadata.UseBaseColorSpace || m.Metadata.HDRCapacityMin != 0 || !(m.Metadata.HDRCapacityMax > 0) {
			t.Fatalf("metadata %+v", m.Metadata)
		}
		if m.Color.TransferFunction != TransferFunctionSRGB || m.Color.ColorPrimaries != ColorPrimariesSRGB || m.Color.ToneMapping.IntensityTarget != 255 {
			t.Fatalf("base colour %+v", m.Color)
		}
		if m.Alternate.TransferFunction != TransferFunctionPQ || m.Alternate.ColorPrimaries != ColorPrimariesSRGB {
			t.Fatalf("alternate %+v", m.Alternate)
		}
		hdr, err := m.HDR(math.Inf(1))
		if err != nil || hdr.Primaries != BT709 {
			t.Fatalf("HDR %v %v", hdr, err)
		}
	}
	// A nil options value is the defaults. Display P3 is kept, and an HDR
	// rendition in other primaries is converted without being changed.
	hdr := scaledLinear(t, sdr, BT2100, 4)
	before := append([]float32(nil), hdr.Pix...)
	o := DefaultGainMapOptions()
	o.Primaries = DisplayP3
	m, err := GenerateGainMap(sdr, hdr, &o)
	if err != nil {
		t.Fatal(err)
	}
	if m.Color.ColorPrimaries != ColorPrimariesP3 || m.Alternate.TransferFunction != TransferFunctionPQ || m.Alternate.ColorPrimaries != ColorPrimariesP3 {
		t.Fatalf("colour %+v alternate %+v", m.Color, m.Alternate)
	}
	if !slices.Equal(hdr.Pix, before) {
		t.Fatal("HDR rendition was changed")
	}
	if _, err := GenerateGainMap(sdr, hdr, nil); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateGainMapErrors(t *testing.T) {
	sdr := filledRGBA(4, 4)
	hdr := scaledLinear(t, sdr, BT709, 2)
	small := scaledLinear(t, filledRGBA(2, 2), BT709, 2)
	nan := scaledLinear(t, sdr, BT709, 2)
	nan.Pix[0] = float32(math.NaN())
	bad := DefaultGainMapOptions()
	bad.Gamma = 0
	for _, tc := range []struct {
		name string
		sdr  image.Image
		hdr  *LinearImage
		o    *GainMapOptions
	}{
		{"no SDR rendition", nil, hdr, nil},
		{"no HDR rendition", sdr, nil, nil},
		{"unknown primaries", sdr, hdr, &GainMapOptions{Primaries: 7, Scale: 1, Gamma: 1}},
		{"HDR rendition of unknown primaries", sdr, &LinearImage{Pix: hdr.Pix, Stride: hdr.Stride, Rect: hdr.Rect, Primaries: 7}, nil},
		{"different sizes", sdr, small, nil},
		{"NaN sample", sdr, nan, nil},
		{"gamma 0", sdr, hdr, &bad},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := GenerateGainMap(tc.sdr, tc.hdr, tc.o); err == nil || err == ErrNoGainMap {
				t.Fatalf("GenerateGainMap: %v", err)
			}
		})
	}
}

// gainMapChannelCases is the single- and multi-channel gain maps the
// encode tests write. The race detector runs the multi-channel one:
// the encoder is several times as slow there, and the package is
// already near the time the race job allows.
func gainMapChannelCases() []bool {
	if raceEnabled {
		return []bool{true}
	}
	return []bool{false, true}
}

func TestEncodeGainMapRoundTrip(t *testing.T) {
	for _, multi := range gainMapChannelCases() {
		t.Run("multi="+boolName(multi), func(t *testing.T) {
			m := mustGainMap(t, multi)
			m.Exif = append([]byte(nil), exifLittleEndian...)
			m.Exif = append(m.Exif, 0, 0, 0, 0)
			m.XMP = []byte("<x:xmpmeta/>")
			var buf bytes.Buffer
			if err := EncodeGainMap(&buf, m, &Options{Lossless: true}); err != nil {
				t.Fatal(err)
			}
			data := bytes.Clone(buf.Bytes())
			g, err := DecodeGainMap(bytes.NewReader(data))
			if err != nil || g.GainMapError != nil {
				t.Fatalf("DecodeGainMap: %v, gain map error %v", err, g.GainMapError)
			}
			if !samePixels(m.Base, g.Base) {
				t.Fatal("base image")
			}
			if !samePixels(m.GainMap, g.GainMap) {
				t.Fatal("gain map")
			}
			if _, gray := g.GainMap.(*image.Gray); gray == multi {
				t.Fatalf("decoded gain map %T", g.GainMap)
			}
			iso, err := gainmap.ToISO(m.Metadata.internal())
			if err != nil {
				t.Fatal(err)
			}
			want := iso.Metadata()
			got := *g.Metadata.internal()
			if got != want || !g.Metadata.UseBaseColorSpace {
				t.Fatalf("metadata %+v, want %+v use base", got, want)
			}
			if !bytes.Equal(g.Exif, m.Exif) || !bytes.Equal(g.XMP, m.XMP) {
				t.Fatalf("metadata exif %q xmp %q", g.Exif, g.XMP)
			}
			// UseBaseColorSpace makes DecodeGainMap report the base
			// colour as the alternate. The bundle still holds the PQ
			// encoding EncodeGainMap was given.
			if g.Alternate.TransferFunction != TransferFunctionSRGB {
				t.Fatalf("alternate %+v", g.Alternate)
			}
			bundle := readBundle(t, data)
			enc, err := jxl.ReadColorEncoding(bundle.encoding)
			if err != nil || enc.TransferFunction != jxl.PQ {
				t.Fatalf("bundle encoding %+v, %v", enc, err)
			}
			if bundle.metadata == nil || !bundle.metadata.UseBaseColorSpace {
				t.Fatal("bundle metadata")
			}
			gm, err := Decode(bytes.NewReader(bundle.codestream))
			if err != nil || !samePixels(gm, m.GainMap) {
				t.Fatalf("codestream %v", err)
			}
			hdr, err := g.HDR(math.Inf(1))
			if err != nil || hdr.Primaries != BT709 || hdr.Bounds().Size() != m.Base.Bounds().Size() {
				t.Fatalf("HDR %v %v", hdr, err)
			}
		})
	}
}

func boolName(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func samePixels(a, b image.Image) bool {
	if a == nil || b == nil || a.Bounds().Size() != b.Bounds().Size() {
		return false
	}
	ab, bb := a.Bounds(), b.Bounds()
	for y := 0; y < ab.Dy(); y++ {
		for x := 0; x < ab.Dx(); x++ {
			if color.RGBA64Model.Convert(a.At(ab.Min.X+x, ab.Min.Y+y)) != color.RGBA64Model.Convert(b.At(bb.Min.X+x, bb.Min.Y+y)) {
				return false
			}
		}
	}
	return true
}

func readBundle(tb testing.TB, data []byte) *gainBundle {
	tb.Helper()
	z, err := jxlcontainer.NewReader(bytes.NewReader(data), true)
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := io.ReadAll(z); err != nil {
		tb.Fatal(err)
	}
	payloads, compressed := jhgmPayloads(z.Boxes())
	if len(payloads) != 1 || compressed[0] {
		tb.Fatalf("boxes %d compressed %v", len(payloads), compressed)
	}
	b, err := parseGainMapBundle(payloads[0])
	if err != nil {
		tb.Fatal(err)
	}
	return b
}

// TestEncodeGainMapHDR checks that a lossless file written from
// GenerateGainMap reconstructs the HDR rendition within the tolerance
// the Ultra HDR checks record, for a small opaque corpus image.
func TestEncodeGainMapHDR(t *testing.T) {
	// The corpus image is what the race detector leaves out of an encode.
	if raceEnabled {
		return
	}
	var sdr *image.RGBA
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if !imagetest.Opaque(c.Image) || b.Dx() < 8 || b.Dy() < 8 || b.Dx()*b.Dy() > 64*64 {
			continue
		}
		sdr = image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(sdr, sdr.Rect, c.Image, b.Min, draw.Src)
		break
	}
	if sdr == nil {
		t.Fatal("no small opaque corpus image")
	}
	src := scaledLinear(t, sdr, BT709, 4)
	for _, multi := range gainMapChannelCases() {
		t.Run(boolName(multi), func(t *testing.T) {
			o := DefaultGainMapOptions()
			o.Scale = 1
			o.MultiChannel = multi
			m, err := GenerateGainMap(sdr, src, &o)
			if err != nil {
				t.Fatal(err)
			}
			var buf bytes.Buffer
			if err := EncodeGainMap(&buf, m, &Options{Lossless: true}); err != nil {
				t.Fatal(err)
			}
			g, err := DecodeGainMap(&buf)
			if err != nil || g.GainMapError != nil {
				t.Fatal(err, g.GainMapError)
			}
			hdr, err := g.HDR(math.Inf(1))
			if err != nil {
				t.Fatal(err)
			}
			before, err := m.HDR(math.Inf(1))
			if err != nil {
				t.Fatal(err)
			}
			md := m.Metadata
			var overSrc, overBefore int
			worstSrc, worstBefore := 0.0, 0.0
			for y := range src.Rect.Dy() {
				for x := range src.Rect.Dx() {
					for c := range 3 {
						gv := float64(hdr.Pix[y*hdr.Stride+x*3+c])
						wv := float64(src.Pix[y*src.Stride+x*3+c])
						bv := float64(before.Pix[y*before.Stride+x*3+c])
						span := math.Abs(md.GainMapMax[c]-md.GainMapMin[c]) * (1.5 / 255) * math.Ln2
						lim := 1e-6 + (2e-3+span)*math.Max(math.Abs(gv), math.Abs(wv))
						if d := math.Abs(gv - wv); d > lim {
							overSrc++
							worstSrc = max(worstSrc, d)
						}
						if d := math.Abs(gv - bv); d > lim {
							overBefore++
							worstBefore = max(worstBefore, d)
						}
					}
				}
			}
			// A multi-channel gain map stays within the tolerance of the
			// HDR rendition it was generated from. A single-channel one
			// is a luminance gain, so a channel that is not the
			// luminance is not that close to the source; the file
			// still reconstructs the HDR rendition of the gain map.
			if multi && overSrc > 0 {
				t.Fatalf("%d samples differ from the source, by up to %g", overSrc, worstSrc)
			}
			if overBefore > 0 {
				t.Fatalf("%d samples differ from the gain map's HDR rendition, by up to %g", overBefore, worstBefore)
			}
		})
	}
}

func TestEncodeGainMapGray(t *testing.T) {
	// The race detector runs TestEncodeGainMapRoundTrip for this encode.
	if raceEnabled {
		return
	}
	sdr := filledGray(8, 6)
	m, err := GenerateGainMap(sdr, scaledLinear(t, sdr, BT709, 4), nil)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := EncodeGainMap(&buf, m, &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	g, err := DecodeGainMap(bytes.NewReader(buf.Bytes()))
	if err != nil || g.GainMapError != nil {
		t.Fatal(err, g.GainMapError)
	}
	if !samePixels(sdr, g.Base) || !samePixels(m.GainMap, g.GainMap) {
		t.Fatal("samples")
	}
	if g.Color.ColorSpace != ColorSpaceGray {
		t.Fatalf("colour %+v", g.Color)
	}
}

func TestEncodeGainMapColor(t *testing.T) {
	// The race detector runs TestEncodeGainMapRoundTrip for this encode.
	if raceEnabled {
		return
	}
	sdr := filledRGBA(8, 6)
	o := DefaultGainMapOptions()
	o.Primaries = DisplayP3
	o.Scale = 1
	m, err := GenerateGainMap(sdr, scaledLinear(t, sdr, DisplayP3, 4), &o)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := EncodeGainMap(&buf, m, &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	g, err := DecodeGainMap(&buf)
	if err != nil || g.GainMapError != nil {
		t.Fatalf("DecodeGainMap: %v %v", err, g.GainMapError)
	}
	if g.Color.ColorPrimaries != ColorPrimariesP3 || g.Color.TransferFunction != TransferFunctionSRGB {
		t.Fatalf("colour %+v", g.Color)
	}
	if !samePixels(sdr, g.Base) || !samePixels(m.GainMap, g.GainMap) {
		t.Fatal("samples")
	}
	// Lossy coding converts to XYB as sRGB, so other primaries are
	// refused before anything is written.
	buf.Reset()
	err = EncodeGainMap(&buf, m, nil)
	if err == nil || buf.Len() != 0 {
		t.Fatalf("lossy Display P3: %v, %d bytes", err, buf.Len())
	}
	if _, ok := err.(UnsupportedError); !ok {
		t.Fatalf("%T", err)
	}
}

func TestEncodeGainMapAlternate(t *testing.T) {
	// The race detector runs TestEncodeGainMapRoundTrip for this encode.
	if raceEnabled {
		return
	}
	m := mustGainMap(t, false)
	m.Metadata.UseBaseColorSpace = false
	var buf bytes.Buffer
	if err := EncodeGainMap(&buf, m, &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	g, err := DecodeGainMap(&buf)
	if err != nil || g.GainMapError != nil {
		t.Fatal(err, g.GainMapError)
	}
	if g.Metadata.UseBaseColorSpace || g.Alternate.TransferFunction != TransferFunctionPQ || g.Alternate.ColorPrimaries != ColorPrimariesSRGB {
		t.Fatalf("alternate %+v use base %v", g.Alternate, g.Metadata.UseBaseColorSpace)
	}
	m.AlternateICC = []byte("profile")
	m.Metadata.UseBaseColorSpace = true
	buf.Reset()
	if err := EncodeGainMap(&buf, m, &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	g, err = DecodeGainMap(&buf)
	if err != nil || g.GainMapError != nil || !bytes.Equal(g.AlternateICC, m.AlternateICC) {
		t.Fatalf("ICC %q, %v, %v", g.AlternateICC, err, g.GainMapError)
	}
}

func TestEncodeGainMapWithoutGainMap(t *testing.T) {
	// The race detector runs TestEncodeGainMapRoundTrip for this encode.
	if raceEnabled {
		return
	}
	m := mustGainMap(t, false)
	m.GainMap, m.Metadata = nil, nil
	m.Alternate = Color{}
	var buf bytes.Buffer
	if err := EncodeGainMap(&buf, m, &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	g, err := DecodeGainMap(bytes.NewReader(data))
	if err != nil || g.GainMap != nil || g.GainMapError != nil {
		t.Fatalf("%v, gain map %v, %v", err, g.GainMap, g.GainMapError)
	}
	if !samePixels(m.Base, g.Base) {
		t.Fatal("base image")
	}
	base, err := Decode(bytes.NewReader(data))
	if err != nil || !samePixels(base, g.Base) {
		t.Fatal(err)
	}
}

func TestEncodeGainMapLossy(t *testing.T) {
	// The race detector runs TestEncodeGainMapRoundTrip for this encode.
	if raceEnabled {
		return
	}
	m := mustGainMap(t, true)
	var buf bytes.Buffer
	if err := EncodeGainMap(&buf, m, nil); err != nil {
		t.Fatal(err)
	}
	g, err := DecodeGainMap(&buf)
	if err != nil || g.GainMapError != nil {
		t.Fatal(err, g.GainMapError)
	}
	if !samePixels(m.GainMap, g.GainMap) {
		t.Fatal("lossy file did not keep the gain map")
	}
	if g.Base.Bounds().Size() != m.Base.Bounds().Size() {
		t.Fatalf("base %v", g.Base.Bounds())
	}
}

func TestEncodeGainMapErrors(t *testing.T) {
	large := make([]byte, 1<<24+1)
	for _, tc := range []struct {
		name   string
		change func(*GainMapImage)
		o      *Options
		want   error
	}{
		{"nil base image", func(m *GainMapImage) { m.Base = nil }, nil, FormatError("")},
		{"empty base image", func(m *GainMapImage) { m.Base = image.NewRGBA(image.Rectangle{}) }, nil, FormatError("")},
		{"PQ base image", func(m *GainMapImage) { m.Color.TransferFunction = TransferFunctionPQ }, nil, UnsupportedError("")},
		{"ICC base image", func(m *GainMapImage) { m.Color.ICCProfile = []byte("profile") }, nil, UnsupportedError("")},
		{"tone mapping", func(m *GainMapImage) { m.Color.ToneMapping.IntensityTarget = 1000 }, nil, UnsupportedError("")},
		{"Exif in the options", func(*GainMapImage) {}, &Options{Exif: exifLittleEndian}, FormatError("")},
		{"XMP in the options", func(*GainMapImage) {}, &Options{XMP: []byte("<x/>")}, FormatError("")},
		{"ICC profile in the options", func(*GainMapImage) {}, &Options{ICCProfile: []byte("profile"), Lossless: true}, FormatError("")},
		{"Exif without a byte-order mark", func(m *GainMapImage) { m.Exif = []byte("not exif") }, nil, FormatError("")},
		{"large XMP", func(m *GainMapImage) { m.XMP = large }, nil, UnsupportedError("")},
		{"gain map without metadata", func(m *GainMapImage) { m.Metadata = nil }, nil, FormatError("")},
		{"metadata without a gain map", func(m *GainMapImage) { m.GainMap = nil }, nil, FormatError("")},
		{"empty gain map", func(m *GainMapImage) { m.GainMap = image.NewGray(image.Rect(3, 3, 3, 5)) }, nil, FormatError("")},
		{"gain map of another aspect ratio", func(m *GainMapImage) { m.GainMap = image.NewGray(image.Rect(0, 0, 8, 3)) }, nil, FormatError("")},
		{"gain map larger than the base image", func(m *GainMapImage) { m.GainMap = image.NewGray(image.Rect(0, 0, 16, 12)) }, nil, UnsupportedError("")},
		{"translucent gain map", func(m *GainMapImage) { m.GainMap = filledNRGBA(8, 6) }, nil, UnsupportedError("")},
		{"gamma 0", func(m *GainMapImage) { m.Metadata.Gamma[1] = 0 }, nil, FormatError("")},
		{"equal headrooms", func(m *GainMapImage) { m.Metadata.HDRCapacityMax = m.Metadata.HDRCapacityMin }, nil, UnsupportedError("")},
		{"base headroom above the alternate one", func(m *GainMapImage) { m.Metadata.HDRCapacityMin = 5 }, nil, UnsupportedError("")},
		{"gain beyond a fraction", func(m *GainMapImage) { m.Metadata.GainMapMax[0] = 1 << 32 }, nil, FormatError("")},
		{"large alternate ICC profile", func(m *GainMapImage) { m.AlternateICC = large }, nil, UnsupportedError("")},
		{"alternate encoding that cannot be written", func(m *GainMapImage) {
			m.Metadata.UseBaseColorSpace = false
			m.Alternate = Color{}
		}, nil, UnsupportedError("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := mustGainMap(t, false)
			tc.change(m)
			var buf bytes.Buffer
			err := EncodeGainMap(&buf, m, tc.o)
			if reflect.TypeOf(err) != reflect.TypeOf(tc.want) || buf.Len() != 0 {
				t.Errorf("EncodeGainMap: %v (%T), %d bytes written; want a %T and none", err, err, buf.Len(), tc.want)
			}
		})
	}
	var buf bytes.Buffer
	if err := EncodeGainMap(&buf, nil, nil); reflect.TypeOf(err) != reflect.TypeOf(FormatError("")) || buf.Len() != 0 {
		t.Errorf("nil image: %v, %d bytes", err, buf.Len())
	}
	errWrite := errors.New("write failed")
	if err := EncodeGainMap(failWriter{errWrite}, mustGainMap(t, false), &Options{Lossless: true}); err != errWrite {
		t.Errorf("failing writer: %v", err)
	}
}

type failWriter struct{ err error }

func (w failWriter) Write([]byte) (int, error) { return 0, w.err }

func TestEncodeGainMapGray16(t *testing.T) {
	// The race detector runs TestEncodeGainMapRoundTrip for this encode.
	if raceEnabled {
		return
	}
	m := mustGainMap(t, false)
	g16 := image.NewGray16(m.GainMap.Bounds())
	draw.Draw(g16, g16.Bounds(), m.GainMap, m.GainMap.Bounds().Min, draw.Src)
	m.GainMap = g16
	var buf bytes.Buffer
	err := EncodeGainMap(&buf, m, &Options{Lossless: true})
	if err != nil {
		// A 16-bit codestream needs level 10, and the naked codestream
		// is read at level 5. Refusing it is the documented error.
		if _, ok := err.(UnsupportedError); !ok || buf.Len() != 0 {
			t.Fatalf("%v, %d bytes", err, buf.Len())
		}
		return
	}
	g, err := DecodeGainMap(&buf)
	if err != nil || g.GainMapError != nil || !samePixels(g16, g.GainMap) {
		t.Fatalf("round trip %v %v", err, g.GainMapError)
	}
}

func TestConcurrentEncodeGainMap(t *testing.T) {
	m := mustGainMap(t, true)
	var once bytes.Buffer
	if err := EncodeGainMap(&once, m, &Options{Lossless: true}); err != nil {
		t.Fatal(err)
	}
	want, err := DecodeGainMap(&once)
	if err != nil {
		t.Fatal(err)
	}
	// Two calls still overlap, which is what the race detector checks.
	// Eight encodes of even a small image spend the time the package
	// has left under that detector.
	n := 8
	if raceEnabled {
		n = 2
	}
	errc := make(chan error, n)
	for range n {
		go func() {
			var buf bytes.Buffer
			if err := EncodeGainMap(&buf, m, &Options{Lossless: true}); err != nil {
				errc <- err
				return
			}
			g, err := DecodeGainMap(&buf)
			if err != nil || g.GainMapError != nil || !samePixels(want.Base, g.Base) || !samePixels(want.GainMap, g.GainMap) {
				errc <- errors.New("concurrent EncodeGainMap differed")
				return
			}
			errc <- nil
		}()
	}
	for range n {
		if err := <-errc; err != nil {
			t.Fatal(err)
		}
	}
}
