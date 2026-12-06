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
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"reflect"
	"slices"
	"sync"
	"testing"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// TestDecodeGainMap checks that DecodeGainMap returns the base image that
// Decode returns, the gain map that Decode returns from its codestream,
// and metadata that parses back to the values written, and that HDR
// applies it as internal/gainmap does. Decode, DecodeConfig, DecodeHDR,
// DecodeAll and image.Decode ignore the box.
func TestDecodeGainMap(t *testing.T) {
	base := filledRGBA(8, 4)
	for _, scale := range []int{1, 2} {
		gm := filledGray((8+scale-1)/scale, (4+scale-1)/scale)
		md := gainmap.Uniform(2)
		data := gainMapFile(t, base, gm, isoMetadata(t, md, true), nil, nil, false)
		checkDecodedGainMap(t, data, md, true)
	}
}

// TestDecodeGainMapBrotli checks that a 'brob' box of a 'jhgm' box is the
// same bundle.
func TestDecodeGainMapBrotli(t *testing.T) {
	md := gainmap.Uniform(1.5)
	data := gainMapFile(t, filledRGBA(8, 4), filledGray(4, 2), isoMetadata(t, md, true), nil, nil, true)
	checkDecodedGainMap(t, data, md, true)
}

// TestDecodeGainMapNone checks that a file with no 'jhgm' box returns the
// base image, a nil gain map and a nil error, and that HDR returns
// ErrNoGainMap.
func TestDecodeGainMapNone(t *testing.T) {
	data := encodeLossless(t, filledRGBA(8, 4))
	g, err := DecodeGainMap(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if g.GainMap != nil || g.Metadata != nil || g.GainMapError != nil || len(g.AlternateICC) != 0 {
		t.Fatalf("gain map %+v, metadata %+v, error %v", g.GainMap, g.Metadata, g.GainMapError)
	}
	if _, err := g.HDR(math.Inf(1)); err != ErrNoGainMap {
		t.Fatalf("HDR: %v, want ErrNoGainMap", err)
	}
	m, err := Decode(bytes.NewReader(data))
	if err != nil || !sameSamples(m, g.Base) {
		t.Fatalf("base differs from Decode: %v", err)
	}
}

// TestDecodeGainMapAlternate checks a bundle whose gain map is applied in
// the colour space of the alternate rendition, BT.2100 PQ, and one whose
// colour encoding Color.Space cannot convert.
func TestDecodeGainMapAlternate(t *testing.T) {
	base := filledRGBA(8, 4)
	gm := filledGray(8, 4)
	md := gainmap.Uniform(2)
	pq := jxl.WriteColorEncoding(jxl.ColorEncoding{
		ColorSpace: jxl.RGB, WhitePoint: jxl.D65, Primaries: jxl.BT2100Primaries,
		TransferFunction: jxl.PQ, RenderingIntent: jxl.Relative,
	})
	data := gainMapFile(t, base, gm, isoMetadata(t, md, false), pq, nil, false)
	g := checkDecodedGainMap(t, data, md, false)
	if g.Alternate.ColorPrimaries != ColorPrimariesBT2100 || g.Alternate.TransferFunction != TransferFunctionPQ {
		t.Fatalf("alternate %+v", g.Alternate)
	}
	if _, _, err := g.Alternate.Space(); err != nil {
		t.Fatal(err)
	}
	hdr, err := g.HDR(math.Inf(1))
	if err != nil {
		t.Fatal(err)
	}
	if hdr.Primaries != BT2100 {
		t.Fatalf("primaries %v, want BT.2100", hdr.Primaries)
	}

	bt709 := jxl.WriteColorEncoding(jxl.ColorEncoding{
		ColorSpace: jxl.RGB, WhitePoint: jxl.D65, Primaries: jxl.SRGBPrimaries,
		TransferFunction: jxl.BT709, RenderingIntent: jxl.Relative,
	})
	bad := gainMapFile(t, base, gm, isoMetadata(t, md, false), bt709, nil, false)
	g, err = DecodeGainMap(bytes.NewReader(bad))
	if err != nil {
		t.Fatal(err)
	}
	if g.GainMap != nil || g.GainMapError == nil {
		t.Fatalf("gain map %v, error %v", g.GainMap, g.GainMapError)
	}
	if _, ok := g.GainMapError.(UnsupportedError); !ok {
		t.Fatalf("GainMapError %T %v, want UnsupportedError", g.GainMapError, g.GainMapError)
	}
}

// TestDecodeGainMapICC checks that the compressed ICC profile of the
// bundle is returned decompressed, and that an encoding that asks for an
// ICC profile cannot be the colour space of the alternate rendition.
func TestDecodeGainMapICC(t *testing.T) {
	profile := []byte("profile")
	icc, err := jxl.EncodeICC(profile)
	if err != nil {
		t.Fatal(err)
	}
	md := gainmap.Uniform(2)
	data := gainMapFile(t, filledRGBA(8, 4), filledGray(8, 4), isoMetadata(t, md, true), nil, icc, false)
	g := checkDecodedGainMap(t, data, md, true)
	if !bytes.Equal(g.AlternateICC, profile) {
		t.Fatalf("alternate ICC %q", g.AlternateICC)
	}
	if !reflect.DeepEqual(g.Alternate, g.Color) {
		t.Fatalf("alternate %+v, want the base %+v", g.Alternate, g.Color)
	}

	wantICC := jxl.WriteColorEncoding(jxl.ColorEncoding{WantICC: true, ColorSpace: jxl.RGB})
	bad := gainMapFile(t, filledRGBA(8, 4), filledGray(8, 4), isoMetadata(t, md, false), wantICC, icc, false)
	g, err = DecodeGainMap(bytes.NewReader(bad))
	if err != nil || g.GainMap != nil {
		t.Fatalf("DecodeGainMap: %v, gain map %v", err, g)
	}
	if _, ok := g.GainMapError.(UnsupportedError); !ok {
		t.Fatalf("GainMapError %v", g.GainMapError)
	}
}

// TestDecodeGainMapErrors checks the gain maps that are returned as the
// base image with the reason in GainMapError.
func TestDecodeGainMapErrors(t *testing.T) {
	base := filledRGBA(8, 4)
	gm := filledGray(8, 4)
	meta := isoMetadata(t, gainmap.Uniform(2), true)
	cs := encodeLossless(t, gm)
	ok := gainMapBundle(meta, nil, nil, cs)

	equal := gainmap.Uniform(2)
	equal.HDRCapacityMax = equal.HDRCapacityMin
	back := append([]byte{}, meta...)
	back[4] |= gainmap.ISOBackwardDirection
	trailing := append(append([]byte{}, meta...), 0xff)

	cases := []struct {
		name string
		data []byte
		kind string // "format" or "unsupported"
	}{
		{"version", gainMapBundle(meta, nil, nil, cs), "unsupported"},
		{"truncated length", ok[:3], "format"},
		{"truncated colour encoding", func() []byte {
			b := gainMapBundle(meta, []byte{1, 2, 3, 4}, nil, cs)
			return b[:len(b)-len(cs)-2]
		}(), "format"},
		{"truncated ICC", func() []byte {
			b := gainMapBundle(meta, nil, []byte{1, 2, 3, 4, 5, 6, 7, 8}, cs)
			return b[:len(b)-len(cs)-3]
		}(), "format"},
		{"no codestream", gainMapBundle(meta, nil, nil, nil), "format"},
		{"equal headroom", gainMapBundle(isoMetadata(t, equal, true), nil, nil, cs), "unsupported"},
		{"backward direction", gainMapBundle(back, nil, nil, cs), "unsupported"},
		{"writer version trailing", gainMapBundle(trailing, nil, nil, cs), "format"},
		{"larger", gainMapBundle(meta, nil, nil, encodeLossless(t, filledGray(16, 8))), "unsupported"},
		{"aspect", gainMapBundle(meta, nil, nil, encodeLossless(t, filledGray(1, 2))), "format"},
		{"extra channel", gainMapBundle(meta, nil, nil, encodeLossless(t, filledNRGBA(8, 4))), "unsupported"},
		{"no alternate encoding", gainMapBundle(isoMetadata(t, gainmap.Uniform(2), false), nil, nil, cs), "format"},
	}
	cases[0].data[0] = 1

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file := wrapCodestream(t, encodeLossless(t, base), jxlcontainer.Box{Type: typeJHGM, Data: c.data})
			g, err := DecodeGainMap(bytes.NewReader(file))
			if err != nil {
				t.Fatalf("DecodeGainMap: %v", err)
			}
			if g.GainMap != nil || g.Metadata != nil || g.GainMapError == nil {
				t.Fatalf("gain map %v, metadata %v, error %v", g.GainMap, g.Metadata, g.GainMapError)
			}
			switch c.kind {
			case "format":
				if _, ok := g.GainMapError.(FormatError); !ok {
					t.Fatalf("GainMapError %T %v, want FormatError", g.GainMapError, g.GainMapError)
				}
			default:
				if _, ok := g.GainMapError.(UnsupportedError); !ok {
					t.Fatalf("GainMapError %T %v, want UnsupportedError", g.GainMapError, g.GainMapError)
				}
			}
			m, err := Decode(bytes.NewReader(file))
			if err != nil || !sameSamples(m, g.Base) {
				t.Fatalf("base differs from Decode: %v", err)
			}
		})
	}
}

// TestDecodeGainMapDuplicate checks that a second 'jhgm' box is a
// FormatError in GainMapError and that the bundle is not decoded.
func TestDecodeGainMapDuplicate(t *testing.T) {
	base := encodeLossless(t, filledRGBA(8, 4))
	box := jxlcontainer.Box{Type: typeJHGM, Data: []byte{0}}
	file := wrapCodestream(t, base, box, box)
	g, err := DecodeGainMap(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	if g.GainMap != nil {
		t.Fatal("decoded a gain map from two boxes")
	}
	if _, ok := g.GainMapError.(FormatError); !ok {
		t.Fatalf("GainMapError %v", g.GainMapError)
	}
}

// TestDecodeGainMapSequences checks that an animation and a still image
// of several frames are an UnsupportedError from DecodeGainMap, and that
// Decode still reads the still image.
func TestDecodeGainMapSequences(t *testing.T) {
	anim := readFixture(t, "anim-lossless.jxl")
	if _, err := DecodeGainMap(bytes.NewReader(anim)); err != UnsupportedError("animation") {
		t.Fatalf("animation: %v", err)
	}
	patches := readFixture(t, "patches-lossless.jxl")
	if _, err := DecodeGainMap(bytes.NewReader(patches)); err != UnsupportedError("still image of several frames") {
		t.Fatalf("several frames: %v", err)
	}
	if _, err := Decode(bytes.NewReader(patches)); err != nil {
		t.Fatalf("Decode of a still image of several frames: %v", err)
	}
}

// TestGainMapLimits checks the bound on a decompressed bundle where an
// int is 32 bits, and that two frame-pixel counts that each fit in an int
// are rejected together when their sum does not.
func TestGainMapLimits(t *testing.T) {
	if _, err := jhgmLimit(math.MaxInt); err == nil {
		t.Fatal("jhgmLimit(MaxInt) succeeded")
	}
	if math.MaxInt == math.MaxInt32 {
		if _, err := jhgmLimit(1 << 28); err == nil {
			t.Fatal("jhgmLimit(1<<28) succeeded where an int is 32 bits")
		}
	}
	if _, err := jhgmLimit(1); err != nil {
		t.Fatal(err)
	}
	if pixelsFit(uint64(math.MaxInt), 1) || !pixelsFit(1, 1) || pixelsFit(math.MaxUint64, 0) {
		t.Fatal("pixelsFit")
	}
	// 65536² fits in an int where one is 64 bits and not where it is 32.
	_, err := pixelsOf(1<<16, 1<<16)
	if (err == nil) != (math.MaxInt > math.MaxInt32) {
		t.Fatalf("pixelsOf(65536, 65536): %v, MaxInt %d", err, math.MaxInt)
	}
}

// TestConcurrentGainMap runs DecodeGainMap and HDR from several
// goroutines at once on one file.
func TestConcurrentGainMap(t *testing.T) {
	data := gainMapFile(t, filledRGBA(8, 4), filledGray(4, 2), isoMetadata(t, gainmap.Uniform(2), true), nil, nil, false)
	want, err := DecodeGainMap(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	hdr, err := want.HDR(math.Inf(1))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for range 4 {
		wg.Go(func() {
			g, err := DecodeGainMap(bytes.NewReader(data))
			if err != nil {
				errs <- err
				return
			}
			if g.GainMapError != nil || !sameSamples(g.Base, want.Base) || !sameSamples(g.GainMap, want.GainMap) {
				errs <- errors.New("concurrent DecodeGainMap differed")
				return
			}
			got, err := g.HDR(math.Inf(1))
			if err != nil || !sameLinear(got, hdr) {
				errs <- errors.New("concurrent HDR differed")
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// TestCodestreamFramesPreviewIsLast checks that a preview frame whose
// header says it is the last frame does not end the scan: the image
// frame after it is counted, and a file that holds only that preview
// is not an image of no frames.
func TestCodestreamFramesPreviewIsLast(t *testing.T) {
	file := encodeLossless(t, filledRGBA(8, 4))
	z, err := jxlcontainer.NewReader(bytes.NewReader(file), false)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	rewritten, err := jxl.RewriteHeaders(cs, z.Level(), func(h *jxl.Headers) {
		h.Metadata.Preview = &jxl.Dimensions{Width: h.Size.Width, Height: h.Size.Height}
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := jxl.ParseHeaders(rewritten, z.Level())
	if err != nil {
		t.Fatal(err)
	}
	frame := rewritten[h.Len:]
	both := append(append([]byte{}, rewritten[:h.Len]...), frame...)
	both = append(both, frame...)
	n, pixels, err := codestreamFrames(both, h, z.Level())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || pixels == 0 {
		t.Fatalf("frames %d pixels %d, want the image frame after the preview", n, pixels)
	}
	if _, _, err := codestreamFrames(rewritten, h, z.Level()); err == nil {
		t.Fatal("a preview frame with no image frame was read as an image")
	}
}

// TestGainMapFuzzBudget checks that the budget of FuzzDecodeGainMap
// covers the gain map codestream, including one stored compressed, when
// that image is larger than maxFuzzSamples and the primary image is not.
func TestGainMapFuzzBudget(t *testing.T) {
	if !gainMapsWithinFuzzBudget(gainMapSeed(t)) {
		t.Fatal("seed over the fuzz budget")
	}
	small := encodeLossless(t, filledGray(8, 4))
	z, err := jxlcontainer.NewReader(bytes.NewReader(small), false)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	// 4096 × 256 is 2^20 pixels, within level 5 and past maxFuzzSamples.
	big, err := jxl.RewriteHeaders(cs, z.Level(), func(h *jxl.Headers) {
		h.Size.Width = 1 << 12
		h.Size.Height = 1 << 8
	})
	if err != nil {
		t.Fatal(err)
	}
	meta := isoMetadata(t, gainmap.Uniform(2), true)
	bundle := gainMapBundle(meta, nil, nil, big)
	base := encodeLossless(t, filledRGBA(8, 4))
	for _, compress := range []bool{false, true} {
		box := jxlcontainer.Box{Type: typeJHGM, Data: bundle}
		if compress {
			box = jxlcontainer.Box{Type: jxlcontainer.TypeBrotli, Data: append([]byte("jhgm"), storedBrotli(string(bundle))...)}
		}
		data := wrapCodestream(t, base, box)
		if gainMapsWithinFuzzBudget(data) {
			t.Errorf("compress %v: gain map image within the fuzz budget", compress)
		}
		if !withinFuzzBudget(data) {
			t.Errorf("compress %v: the primary image is over the fuzz budget", compress)
		}
	}
}

// gainMapSeed is a small file with a gain map, a seed for the fuzz
// targets.
func gainMapSeed(tb testing.TB) []byte {
	tb.Helper()
	return gainMapFile(tb, filledRGBA(4, 4), filledGray(4, 4), isoMetadata(tb, gainmap.Uniform(2), true), nil, nil, false)
}

func checkDecodedGainMap(t *testing.T, data []byte, md gainmap.Metadata, useBase bool) *GainMapImage {
	t.Helper()
	g, err := DecodeGainMap(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if g.GainMap == nil || g.Metadata == nil || g.GainMapError != nil {
		t.Fatalf("gain map %v, metadata %v, error %v", g.GainMap, g.Metadata, g.GainMapError)
	}
	base, err := Decode(bytes.NewReader(data))
	if err != nil || !sameSamples(base, g.Base) {
		t.Fatalf("base differs from Decode: %v", err)
	}
	if _, format, err := image.Decode(bytes.NewReader(data)); err != nil || format != "jxl" || !sameSamples(mustDecode(t, data), g.Base) {
		t.Fatalf("image.Decode: %q %v", format, err)
	}
	cfg, err := DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != g.Base.Bounds().Dx() || cfg.Height != g.Base.Bounds().Dy() {
		t.Fatalf("DecodeConfig %+v %v", cfg, err)
	}
	if _, err := DecodeHDR(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeAll(bytes.NewReader(data)); err != nil {
		t.Fatal(err)
	}
	naked := gainMapCodestream(t, data)
	got, err := Decode(bytes.NewReader(naked))
	if err != nil || !sameSamples(got, g.GainMap) {
		t.Fatalf("gain map differs from its codestream: %v", err)
	}
	if g.Metadata.UseBaseColorSpace != useBase || g.Metadata.HDRCapacityMax != md.HDRCapacityMax || g.Metadata.GainMapMax != md.GainMapMax {
		t.Fatalf("metadata %+v, want max %g and use base %v", g.Metadata, md.HDRCapacityMax, useBase)
	}
	hdr, err := g.HDR(math.Inf(1))
	if err != nil {
		t.Fatal(err)
	}
	lin, err := (&HDRImage{Pixels: g.Base, Color: g.Color}).Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		t.Fatal(err)
	}
	if !useBase {
		if err := lin.ConvertPrimaries(hdr.Primaries); err != nil {
			t.Fatal(err)
		}
	}
	want, err := gainmap.Apply(lin.internal(), g.GainMap, g.Metadata.internal(), math.Inf(1))
	if err != nil {
		t.Fatal(err)
	}
	if !sameLinear(hdr, &LinearImage{Pix: want.Pix, Stride: want.Stride, Rect: want.Rect, Primaries: lin.Primaries}) {
		t.Fatal("HDR differs from gainmap.Apply")
	}
	return g
}

func mustDecode(t *testing.T, data []byte) image.Image {
	t.Helper()
	m, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func sameLinear(a, b *LinearImage) bool {
	return a.Primaries == b.Primaries && a.Rect == b.Rect && slices.Equal(a.Pix, b.Pix)
}

func isoMetadata(tb testing.TB, md gainmap.Metadata, useBase bool) []byte {
	tb.Helper()
	f, err := gainmap.ToISO(&md)
	if err != nil {
		tb.Fatal(err)
	}
	return gainmap.AppendISO(nil, &f, useBase)
}

func gainMapFile(tb testing.TB, base, gm image.Image, meta, color, icc []byte, compress bool) []byte {
	tb.Helper()
	bundle := gainMapBundle(meta, color, icc, encodeLossless(tb, gm))
	box := jxlcontainer.Box{Type: typeJHGM, Data: bundle}
	if compress {
		box = jxlcontainer.Box{Type: jxlcontainer.TypeBrotli, Data: append([]byte("jhgm"), storedBrotli(string(bundle))...)}
	}
	return wrapCodestream(tb, encodeLossless(tb, base), box)
}

func encodeLossless(tb testing.TB, m image.Image) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, m, &Options{Lossless: true}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

func wrapCodestream(tb testing.TB, cs []byte, boxes ...jxlcontainer.Box) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := jxlcontainer.Write(&buf, cs, &jxlcontainer.WriteOptions{Boxes: boxes}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// gainMapBundle lays out a bundle as JxlGainMapWriteBundle writes it.
func gainMapBundle(meta, color, icc, cs []byte) []byte {
	b := []byte{0}
	b = binary.BigEndian.AppendUint16(b, uint16(len(meta)))
	b = append(b, meta...)
	b = append(b, byte(len(color)))
	b = append(b, color...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(icc)))
	b = append(b, icc...)
	return append(b, cs...)
}

// gainMapCodestream returns the naked codestream of the single 'jhgm'
// box of data, decompressing a 'brob' box.
func gainMapCodestream(tb testing.TB, data []byte) []byte {
	tb.Helper()
	g, err := DecodeGainMap(bytes.NewReader(data))
	if err != nil || g.GainMap == nil {
		tb.Fatalf("DecodeGainMap: %v", err)
	}
	// The codestream is what Decode of the gain map matched. Re-read the
	// box so the comparison is against the bytes of the file.
	z, err := jxlcontainer.NewReader(bytes.NewReader(data), true)
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := io.ReadAll(z); err != nil {
		tb.Fatal(err)
	}
	payloads, compressed := jhgmPayloads(z.Boxes())
	if len(payloads) != 1 {
		tb.Fatalf("%d gain map boxes", len(payloads))
	}
	bundle := payloads[0]
	if compressed[0] {
		var err error
		bundle, err = decompressJHGM(bundle, 1<<20)
		if err != nil {
			tb.Fatal(err)
		}
	}
	parsed, err := parseGainMapBundle(bundle)
	if err != nil {
		tb.Fatal(err)
	}
	return parsed.codestream
}

func filledRGBA(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetRGBA(x, y, color.RGBA{R: uint8(20 + x*20), G: uint8(30 + y*30), B: uint8(40 + x*5), A: 255})
		}
	}
	return m
}

func filledGray(w, h int) *image.Gray {
	m := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetGray(x, y, color.Gray{Y: uint8(15 + x*40 + y*20)})
		}
	}
	return m
}

func filledNRGBA(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, color.NRGBA{R: 10, G: 20, B: 30, A: 200})
		}
	}
	return m
}
