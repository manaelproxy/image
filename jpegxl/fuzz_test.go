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
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/hdrcolor"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// maxFuzzSamples bounds the pixels of the image and of each frame that
// FuzzDecode decodes, and those of its frames together, as a caller with
// a budget bounds them, so that a small file that declares a large image
// or many frames does not stall the fuzzer.
const maxFuzzSamples = 1 << 18

// withinFuzzBudget reports whether the image of data, each of its frames
// that Decode reads, and those frames together, as FramePixels counts
// them, have at most maxFuzzSamples pixels. It parses the frames with
// internal/jxl, since a frame may be larger than the image that
// DecodeConfig reports.
func withinFuzzBudget(data []byte) bool {
	z, err := jxlcontainer.NewReader(bytes.NewReader(data), false)
	if err != nil {
		return true
	}
	codestream, err := io.ReadAll(z)
	if err != nil {
		return true
	}
	h, err := jxl.ParseHeaders(codestream, z.Level())
	if err != nil {
		return true
	}
	if uint64(h.Size.Width)*uint64(h.Size.Height) > maxFuzzSamples {
		return false
	}
	s := jxl.NewFrameScan(h)
	for offset := h.Len; ; {
		fr, err := jxl.ParseFrame(codestream, offset, h, z.Level())
		if err != nil {
			return true
		}
		if d := &fr.Dimensions; uint64(d.UpsampledWidth)*uint64(d.UpsampledHeight) > maxFuzzSamples {
			return false
		}
		done, err := s.Next(fr)
		if s.FramePixels() > maxFuzzSamples {
			return false
		}
		if err != nil || done {
			return true
		}
		offset = fr.End
	}
}

// codestreamWithinFuzzBudget reports whether the image of cs, of the
// given level, each frame that Decode reads and those frames together
// have at most maxFuzzSamples pixels. A codestream that does not parse
// is within the budget: the decoder returns before it decodes a frame.
func codestreamWithinFuzzBudget(cs []byte, level int) bool {
	h, err := jxl.ParseHeaders(cs, level)
	if err != nil {
		return true
	}
	if uint64(h.Size.Width)*uint64(h.Size.Height) > maxFuzzSamples {
		return false
	}
	s := jxl.NewFrameScan(h)
	for offset := h.Len; ; {
		fr, err := jxl.ParseFrame(cs, offset, h, level)
		if err != nil {
			return true
		}
		if d := &fr.Dimensions; uint64(d.UpsampledWidth)*uint64(d.UpsampledHeight) > maxFuzzSamples {
			return false
		}
		done, err := s.Next(fr)
		if s.FramePixels() > maxFuzzSamples {
			return false
		}
		if err != nil || done {
			return true
		}
		if fr.End <= offset || fr.End > len(cs) {
			return true
		}
		offset = fr.End
	}
}

// gainMapsWithinFuzzBudget reports whether data and each gain map
// codestream it holds, including one compressed in a 'brob' box, are
// within the budget of withinFuzzBudget. A bundle that does not parse is
// within it, since DecodeGainMap returns before it decodes the gain map.
// A compressed bundle that would expand past the bound DecodeGainMap
// uses for an image of maxFuzzSamples pixels is not.
func gainMapsWithinFuzzBudget(data []byte) bool {
	if !withinFuzzBudget(data) {
		return false
	}
	z, err := jxlcontainer.NewReader(bytes.NewReader(data), true)
	if err != nil {
		return true
	}
	if _, err := io.ReadAll(z); err != nil {
		return true
	}
	payloads, compressed := jhgmPayloads(z.Boxes())
	if len(payloads) != 1 {
		return true
	}
	bundle := payloads[0]
	if compressed[0] {
		limit, err := jhgmLimit(maxFuzzSamples)
		if err != nil {
			return false
		}
		bundle, err = decompressJHGM(bundle, limit)
		if err != nil {
			var ue UnsupportedError
			return !errors.As(err, &ue)
		}
	}
	parsed, err := parseGainMapBundle(bundle)
	if err != nil {
		return true
	}
	return codestreamWithinFuzzBudget(parsed.codestream, 5)
}

// fuzzSeeds returns files that Encode writes, of each layout that Decode
// returns, lossy and lossless, with metadata, uncompressed and in 'brob'
// boxes, with an orientation, and with spot colour channels, the CMYK
// files of cmykSeeds, and the fixtures of animations and patches.
func fuzzSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	nrgba := image.NewNRGBA(image.Rect(0, 0, 13, 9))
	for i := range nrgba.Pix {
		nrgba.Pix[i] = uint8(i * 29)
	}
	rgba64 := image.NewRGBA64(image.Rect(0, 0, 9, 5))
	for i := range rgba64.Pix {
		rgba64.Pix[i] = uint8(i * 31)
	}
	for i := 0; i < len(rgba64.Pix); i += 8 {
		rgba64.Pix[i+6] = 0xff
	}
	gray := image.NewGray(image.Rect(0, 0, 11, 6))
	for i := range gray.Pix {
		gray.Pix[i] = uint8(i * 17)
	}
	var seeds [][]byte
	for _, m := range []image.Image{nrgba, rgba64, gray} {
		for _, o := range []*Options{nil, {Lossless: true}, {Lossless: true, ICCProfile: []byte("icc"), Exif: []byte("II*\x00"), XMP: []byte("<x/>")}} {
			var buf bytes.Buffer
			if err := Encode(&buf, m, o); err != nil {
				tb.Fatal(err)
			}
			seeds = append(seeds, buf.Bytes())
		}
	}
	var buf bytes.Buffer
	if err := jxlcontainer.Write(&buf, seeds[len(seeds)-2], &jxlcontainer.WriteOptions{Boxes: []jxlcontainer.Box{
		{Type: jxlcontainer.TypeBrotli, Data: []byte("Exif" + storedBrotli("\x00\x00\x00\x00II*\x00"))},
		{Type: jxlcontainer.TypeBrotli, Data: []byte("xml " + storedBrotli("<x/>"))},
	}}); err != nil {
		tb.Fatal(err)
	}
	seeds = append(seeds, buf.Bytes())
	hd := baseHeaders(tb, 3, 2)
	hd.Metadata.Orientation = 6
	seeds = append(seeds, modularFile(tb, hd, [][]int32{{1, 2, 3, 4, 5, 6}, {7, 8, 9, 10, 11, 12}, {0, 0, 0, 0, 0, 0}, {255, 0, 255, 0, 255, 0}}))
	hd = baseHeaders(tb, 3, 2)
	for _, col := range [][4]float32{{1, 0, 0.25, 1}, {0, 0.5, 1, 0.5}} {
		spot := extraChannel(tb, jxl.SpotColor, 8, false)
		spot.SpotColor = col
		hd.Metadata.ExtraChannels = append(hd.Metadata.ExtraChannels, spot)
	}
	seeds = append(seeds, modularFile(tb, hd, [][]int32{{1, 2, 3, 4, 5, 6}, {7, 8, 9, 10, 11, 12}, {0, 0, 0, 0, 0, 0}, {255, 0, 255, 0, 255, 0}, {51, 0, 255, 0, 9, 0}, {0, 128, 0, 255, 0, 7}}))
	seeds = append(seeds, cmykSeeds(tb)...)
	for _, fx := range animationFixtures {
		seeds = append(seeds, readFixture(tb, fx.name))
	}
	for _, fx := range patchFixtures {
		seeds = append(seeds, readFixture(tb, fx.name))
	}
	seeds = append(seeds, gainMapSeed(tb))
	return seeds
}

// cmykSeeds returns files of a CMYK ICC profile: a CMYK image that
// Decode returns, turned by its orientation, and those that it rejects,
// with an alpha channel, without a black channel, and with a black
// channel and a profile too short for its header or of another colour
// space.
func cmykSeeds(tb testing.TB) [][]byte {
	tb.Helper()
	var seeds [][]byte
	for _, set := range []func(hd *jxl.Headers){
		func(hd *jxl.Headers) {
			hd.Metadata.Orientation = 3
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
		},
		func(hd *jxl.Headers) {
			hd.Metadata.ExtraChannels = append(hd.Metadata.ExtraChannels, extraChannel(tb, jxl.Black, 8, false))
		},
		func(hd *jxl.Headers) { hd.Metadata.ExtraChannels[0].Type = jxl.Depth },
		func(hd *jxl.Headers) {
			hd.ICC = hd.ICC[:100]
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
		},
		func(hd *jxl.Headers) {
			copy(hd.ICC[16:], "GRAY")
			hd.Metadata.ExtraChannels[0].Type = jxl.Black
		},
	} {
		hd := baseHeaders(tb, 3, 2)
		setCMYK(hd, cmykTestProfile(160))
		set(hd)
		var chans [][]int32
		for i := range numChannels(hd) {
			chans = append(chans, ramp(6, 8, 40*i))
		}
		seeds = append(seeds, modularFile(tb, hd, chans))
	}
	return seeds
}

// FuzzDecode checks that Decode, DecodeConfig, DecodeAll and
// DecodeAllConfig return only the errors that they document, without a
// panic, for any input; that DecodeAllConfig fails where DecodeConfig
// does, but for the UnsupportedError of an animation, which only
// DecodeConfig returns, and Decode and DecodeAll where DecodeAllConfig
// does, since each reads what the one before it reads; that whenever
// Decode returns an image, DecodeConfig reports its colour model and
// size, DecodeAllConfig them, one frame and at least its pixels, and
// DecodeAll returns it unless the metadata makes it fail; and that
// whenever DecodeAll returns frames, of a still image or an animation,
// DecodeAllConfig reports their colour model, size and number, and at
// least their pixels. It starts from the files that Encode writes and
// the animations under testdata.
func FuzzDecode(f *testing.F) {
	for _, s := range fuzzSeeds(f) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if !withinFuzzBudget(data) {
			return
		}
		c, cerr := DecodeConfig(bytes.NewReader(data))
		ac, acerr := DecodeAllConfig(bytes.NewReader(data))
		m, err := Decode(bytes.NewReader(data))
		a, aerr := DecodeAll(bytes.NewReader(data))
		for fn, e := range map[string]error{"DecodeConfig": cerr, "DecodeAllConfig": acerr, "Decode": err, "DecodeAll": aerr} {
			if e != nil && !documented(e) {
				t.Fatalf("%s returned %v", fn, e)
			}
		}
		if cerr != nil && cerr != UnsupportedError("animation") && acerr == nil {
			t.Fatalf("DecodeAllConfig returned %+v, but DecodeConfig %v", ac, cerr)
		}
		if acerr != nil && err == nil {
			t.Fatalf("Decode returned an image, but DecodeAllConfig %v", acerr)
		}
		if acerr != nil && aerr == nil {
			t.Fatalf("DecodeAll returned an image, but DecodeAllConfig %v", acerr)
		}
		if acerr == nil && cerr == nil && ac.Config != c {
			t.Fatalf("DecodeAllConfig returned %+v, but DecodeConfig %+v", ac.Config, c)
		}
		if aerr == nil {
			if a.Config != ac.Config || len(a.Frames) != ac.Frames || ac.FramePixels < ac.Frames*ac.Config.Width*ac.Config.Height {
				t.Fatalf("DecodeAll returned %d frames of %+v, but DecodeAllConfig %+v", len(a.Frames), a.Config, ac)
			}
			for i, fr := range a.Frames {
				if b := fr.Image.Bounds(); b.Min != (image.Point{}) || b.Dx() != a.Config.Width || b.Dy() != a.Config.Height || fr.Image.ColorModel() != a.Config.ColorModel || fr.Duration < 0 {
					t.Fatalf("frame %d: %T of bounds %v and duration %v, but DecodeAllConfig %+v", i, fr.Image, b, fr.Duration, ac.Config)
				}
			}
		}
		if err != nil {
			if aerr == nil && err != UnsupportedError("animation") {
				t.Fatalf("DecodeAll returned an image, but Decode %v", err)
			}
			return
		}
		if b := m.Bounds(); b.Min != (image.Point{}) || b.Dx() != c.Width || b.Dy() != c.Height || m.ColorModel() != c.ColorModel {
			t.Fatalf("%T of bounds %v, but DecodeConfig %d × %d with %v", m, b, c.Width, c.Height, c.ColorModel)
		}
		if ac.Frames != 1 || ac.FramePixels < c.Width*c.Height {
			t.Fatalf("DecodeAllConfig reported %d frames of %d pixels for an image of %d × %d", ac.Frames, ac.FramePixels, c.Width, c.Height)
		}
		if aerr != nil {
			var fe FormatError
			var ue UnsupportedError
			if !errors.As(aerr, &fe) && !errors.As(aerr, &ue) {
				t.Fatalf("DecodeAll returned %v for a file that Decode reads", aerr)
			}
			return
		}
		if a.Config != ac.Config || len(a.Frames) != ac.Frames || !sameSamples(a.Frames[0].Image, m) {
			t.Fatalf("DecodeAll returned %+v, unlike Decode and DecodeConfig", a)
		}
	})
}

// FuzzDecodeHDR checks that DecodeHDR and DecodeHDRConfig return only the
// errors that they document, without a panic, for any input; that
// DecodeHDR fails where DecodeHDRConfig does, since it reads what
// DecodeHDRConfig reads; that whenever DecodeHDR returns an image,
// DecodeHDRConfig reports its colour model, size, type and colour
// encoding, and frame pixels no fewer than those of the image, and Linear
// converts it or returns an error of the package; and that DecodeHDR
// returns the image that Decode returns, unless the metadata makes it
// fail as it makes DecodeAll fail. It starts from the seeds of FuzzDecode
// and the HDR files under testdata.
func FuzzDecodeHDR(f *testing.F) {
	for _, s := range fuzzSeeds(f) {
		f.Add(s)
	}
	for _, name := range []string{"hdr-pq-lossless.jxl", "hdr-hlg-lossless.jxl", "hdr-float-lossless.jxl", "hdr-float-lossy.jxl", "hdr-int24.jxl", "hdr-pq-lossy.jxl", "hdr-hlg-lossy.jxl"} {
		f.Add(readFixture(f, name))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if !withinFuzzBudget(data) {
			return
		}
		c, cerr := DecodeHDRConfig(bytes.NewReader(data))
		m, err := DecodeHDR(bytes.NewReader(data))
		for fn, e := range map[string]error{"DecodeHDRConfig": cerr, "DecodeHDR": err} {
			if e != nil && !documented(e) {
				t.Fatalf("%s returned %v", fn, e)
			}
		}
		if cerr != nil && err == nil {
			t.Fatalf("DecodeHDR returned an image, but DecodeHDRConfig %v", cerr)
		}
		sdr, serr := Decode(bytes.NewReader(data))
		if err != nil {
			if serr == nil {
				var fe FormatError
				var ue UnsupportedError
				if !errors.As(err, &fe) && !errors.As(err, &ue) {
					t.Fatalf("DecodeHDR returned %v for a file that Decode reads", err)
				}
			}
			return
		}
		px := m.Pixels
		_, float := px.(*FloatImage)
		if b := px.Bounds(); b.Min != (image.Point{}) || b.Dx() != c.Width || b.Dy() != c.Height || px.ColorModel() != c.ColorModel || float != c.Float {
			t.Fatalf("%T of bounds %v, but DecodeHDRConfig %+v", px, b, c)
		}
		if !reflect.DeepEqual(m.Color, c.Color) {
			t.Fatalf("DecodeHDR returned %+v, but DecodeHDRConfig %+v", m.Color, c.Color)
		}
		if c.FramePixels < c.Width*c.Height {
			t.Fatalf("DecodeHDRConfig reports %d frame pixels for an image of %d×%d", c.FramePixels, c.Width, c.Height)
		}
		if serr == nil && !sameSamples(sdr, px) {
			t.Fatalf("DecodeHDR returned a %T unlike the %T of Decode", px, sdr)
		}
		l, lerr := m.Linear(ReferenceWhite, DefaultHLGPeak)
		switch {
		case lerr != nil && !strings.HasPrefix(lerr.Error(), "jpegxl: "):
			t.Fatalf("Linear returned %v", lerr)
		case lerr == nil && l.Rect != px.Bounds():
			t.Fatalf("Linear returned %v for an image of %v", l.Rect, px.Bounds())
		}
	})
}

// FuzzDecodeGainMap checks that DecodeGainMap returns only the errors
// that it documents, without a panic, for any input; that a file it
// reads is one Decode reads to the same base image; and that HDR does
// not panic, returning ErrNoGainMap when there is no gain map. It starts
// from the seeds of FuzzDecode, one of which is a file with a gain map.
// A gain map codestream is budgeted too, compressed or not: a frame of
// it can be larger than its image, which withinFuzzBudget does not see.
func FuzzDecodeGainMap(f *testing.F) {
	for _, s := range fuzzSeeds(f) {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if !gainMapsWithinFuzzBudget(data) {
			return
		}
		g, err := DecodeGainMap(bytes.NewReader(data))
		if err != nil {
			if !documented(err) {
				t.Fatalf("DecodeGainMap returned %v", err)
			}
			return
		}
		m, derr := Decode(bytes.NewReader(data))
		if derr != nil || !sameSamples(m, g.Base) {
			t.Fatalf("Decode returned %v, unlike the base image", derr)
		}
		if g.GainMap == nil {
			if _, herr := g.HDR(math.Inf(1)); herr != ErrNoGainMap {
				t.Fatalf("HDR returned %v, want ErrNoGainMap", herr)
			}
			return
		}
		if g.GainMapError != nil || g.Metadata == nil {
			t.Fatalf("gain map set with error %v and metadata %v", g.GainMapError, g.Metadata)
		}
		for _, boost := range []float64{2, math.Inf(1)} {
			if _, herr := g.HDR(boost); herr != nil && !documented(herr) {
				t.Fatalf("HDR(%v) returned %v", boost, herr)
			}
		}
	})
}

// fuzzMaxJPEGBlocks bounds the JPEG files that FuzzRecompressJPEG
// recompresses, so that it spends its time on their structure rather
// than on large frames.
const fuzzMaxJPEGBlocks = 1 << 14

// FuzzRecompressJPEG checks that RecompressJPEG returns only the errors
// that it documents, without writing anything, for any input, and that
// DecodeAll reads every file that it writes, to an image of the size of
// the JPEG file, turned by its orientation. It starts from the JPEG files
// that image/jpeg writes of the corpus images of at most 64 × 64 pixels,
// of which the greyscale ones are not recompressed, and one with Exif
// and XMP.
func FuzzRecompressJPEG(f *testing.F) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() <= 64*64 {
			f.Add(testJPEG(f, c.Image))
		}
	}
	jpg := testJPEG(f, corpusImage(f, "odd-17x13"))
	f.Add(slices.Concat(jpg[:2],
		jpegSegment(0xe1, []byte("Exif\x00\x00MM\x00*\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")),
		jpegSegment(0xe1, []byte("http://ns.adobe.com/xap/1.0/\x00<x/>")),
		jpg[2:]))
	f.Fuzz(func(t *testing.T, data []byte) {
		var buf bytes.Buffer
		err := recompressJPEG(&buf, data, fuzzMaxJPEGBlocks)
		if err != nil {
			if !documented(err) {
				t.Fatalf("RecompressJPEG returned %v", err)
			}
			if buf.Len() != 0 {
				t.Fatalf("%d bytes written with %v", buf.Len(), err)
			}
			return
		}
		a, err := DecodeAll(&buf)
		if err != nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		w, h, err := jpegdata.FrameSize(data)
		if err != nil {
			t.Fatal(err)
		}
		if a.Config.Width != w || a.Config.Height != h {
			w, h = h, w
		}
		if a.Config.Width != w || a.Config.Height != h {
			t.Fatalf("DecodeAll returned an image of %d × %d for a JPEG file of %d × %d", a.Config.Width, a.Config.Height, h, w)
		}
	})
}

// FuzzReconstructJPEG checks that ReconstructJPEG returns only the
// errors that it documents, without writing anything, for any input, and
// that whenever it writes a JPEG file that RecompressJPEG recompresses,
// ReconstructJPEG writes that file again from what RecompressJPEG writes.
// It starts from the files that RecompressJPEG writes of the JPEG files
// that image/jpeg writes of the corpus images of at most 64 × 64 pixels,
// but for the greyscale ones, of one with Exif and XMP, and of one with
// its 'jbrd' box between two 'jxlp' boxes.
func FuzzReconstructJPEG(f *testing.F) {
	for _, c := range imagetest.Corpus() {
		if b := c.Image.Bounds(); b.Dx()*b.Dy() <= 64*64 && c.Image.ColorModel() != color.GrayModel {
			f.Add(recompressed(f, testJPEG(f, c.Image)))
		}
	}
	f.Add(recompressed(f, metadataJPEG(f)))
	f.Add(splitFile(f, recompressed(f, testJPEG(f, corpusImage(f, "odd-17x13"))), 20))
	f.Fuzz(func(t *testing.T, data []byte) {
		if !withinFuzzBudget(data) {
			return
		}
		var buf bytes.Buffer
		err := ReconstructJPEG(&buf, bytes.NewReader(data))
		if err != nil {
			if !documented(err) {
				t.Fatalf("ReconstructJPEG returned %v", err)
			}
			if buf.Len() != 0 {
				t.Fatalf("%d bytes written with %v", buf.Len(), err)
			}
			return
		}
		jpg := slices.Clone(buf.Bytes())
		buf.Reset()
		if err := RecompressJPEG(&buf, bytes.NewReader(jpg)); err != nil {
			return
		}
		var again bytes.Buffer
		if err := ReconstructJPEG(&again, &buf); err != nil {
			t.Fatalf("ReconstructJPEG of the file that RecompressJPEG writes of its JPEG file: %v", err)
		}
		if !bytes.Equal(again.Bytes(), jpg) {
			t.Fatalf("reconstructed %d bytes from the file that RecompressJPEG writes of a JPEG file of %d", again.Len(), len(jpg))
		}
	})
}

// fuzzKinds is the number of image types that fuzzImage makes.
const fuzzKinds = 12

// fuzzImage returns an image of type kind%fuzzKinds, of the bits of kind
// below the highest, w pixels wide and as tall as pix fills, at least 1,
// with its bounds at (x0, y0), or at a non-negative origin for the 4:2:0
// *image.YCbCr, its samples taken from pix in turn. With the highest bit
// of kind set, the image is wrapped in a generic, so that Encode reads it
// through its colour model and At, as it reads a type that is not the
// standard library's.
func fuzzImage(kind uint8, w, x0, y0 int, pix []byte) image.Image {
	m := standardImage((kind&0x7f)%fuzzKinds, w, x0, y0, pix)
	if kind&0x80 != 0 {
		return generic{m}
	}
	return m
}

// generic is an image of a type that Encode does not know, which reads
// the image that it holds.
type generic struct{ image.Image }

// standardImage returns the image of the standard library type of kind,
// which is less than fuzzKinds, as fuzzImage describes.
func standardImage(kind uint8, w, x0, y0 int, pix []byte) image.Image {
	bpp := []int{1, 2, 4, 8, 4, 8, 1, 3, 4, 1, 2, 4}[kind]
	h := max(1, min(len(pix)/(bpp*w), 32))
	r := image.Rect(x0, y0, x0+w, y0+h)
	next := func(i int) uint8 {
		if len(pix) == 0 {
			return uint8(i)
		}
		return pix[i%len(pix)]
	}
	var buf []uint8
	var m image.Image
	switch kind {
	case 0:
		g := image.NewGray(r)
		buf, m = g.Pix, g
	case 1:
		g := image.NewGray16(r)
		buf, m = g.Pix, g
	case 2:
		g := image.NewRGBA(r)
		buf, m = g.Pix, g
	case 3:
		g := image.NewRGBA64(r)
		buf, m = g.Pix, g
	case 4:
		g := image.NewNRGBA(r)
		buf, m = g.Pix, g
	case 5:
		g := image.NewNRGBA64(r)
		buf, m = g.Pix, g
	case 6:
		g := image.NewPaletted(r, color.Palette{color.NRGBA{1, 2, 3, 0}, color.NRGBA{200, 100, 50, 128}, color.Gray{77}, color.RGBA{10, 20, 30, 40}})
		for i := range g.Pix {
			g.Pix[i] = next(i) % 4
		}
		return g
	case 7:
		// image.NewYCbCr halves coordinates by truncating division, which
		// makes the chroma planes too small for an odd negative origin,
		// and At then panics, so the image is moved to a non-negative one.
		r = r.Sub(image.Pt(min(r.Min.X, 0), min(r.Min.Y, 0)))
		g := image.NewYCbCr(r, image.YCbCrSubsampleRatio420)
		for _, p := range [][]uint8{g.Y, g.Cb, g.Cr} {
			for i := range p {
				p[i] = next(i)
			}
		}
		return g
	case 8:
		g := image.NewNYCbCrA(r, image.YCbCrSubsampleRatio444)
		for i, p := range [][]uint8{g.Y, g.Cb, g.Cr, g.A} {
			for j := range p {
				p[j] = next(i + j)
			}
		}
		return g
	case 9:
		g := image.NewAlpha(r)
		buf, m = g.Pix, g
	case 10:
		g := image.NewAlpha16(r)
		buf, m = g.Pix, g
	case 11:
		g := image.NewCMYK(r)
		buf, m = g.Pix, g
	}
	for i := range buf {
		buf[i] = next(i)
	}
	// Premultiplied colour is at most its alpha.
	switch g := m.(type) {
	case *image.RGBA:
		for i := 0; i < len(g.Pix); i += 4 {
			for k := range 3 {
				g.Pix[i+k] = min(g.Pix[i+k], g.Pix[i+3])
			}
		}
	case *image.RGBA64:
		for i := 0; i < len(g.Pix); i += 8 {
			a := uint16(g.Pix[i+6])<<8 | uint16(g.Pix[i+7])
			for k := 0; k < 6; k += 2 {
				v := min(uint16(g.Pix[i+k])<<8|uint16(g.Pix[i+k+1]), a)
				g.Pix[i+k], g.Pix[i+k+1] = uint8(v>>8), uint8(v)
			}
		}
	}
	return m
}

// FuzzEncode checks that Encode writes any image of each standard library
// type, and of a type that it does not know, of any size and bounds, with
// any options, or returns the error that it documents for them, and that
// DecodeAll returns its metadata and its pixels: exactly for a lossless
// file, and with its alpha exactly for a lossy one.
func FuzzEncode(f *testing.F) {
	f.Add(uint8(0), uint8(7), int8(0), int8(0), uint8(75), uint8(0), []byte{1, 2, 3}, []byte{}, []byte{}, []byte{})
	for kind := range uint8(fuzzKinds) {
		f.Add(kind, uint8(5+kind), int8(kind)-4, int8(3), uint8(8*kind), uint8(kind%2), bytes.Repeat([]byte{9, 200, 31, 0, 255, 77}, 20), []byte{}, []byte{}, []byte{})
		f.Add(kind|0x80, uint8(3+kind), int8(2), int8(kind)-5, uint8(9*kind), uint8(1-kind%2), bytes.Repeat([]byte{255, 3, 128, 64, 0, 251}, 20), []byte{}, []byte{}, []byte{})
	}
	f.Add(uint8(4), uint8(6), int8(1), int8(-1), uint8(90), uint8(1), []byte{1, 2, 3, 4, 5}, []byte("icc"), []byte("MM\x00*exif"), []byte("<x/>"))
	f.Add(uint8(2), uint8(6), int8(0), int8(0), uint8(90), uint8(0), []byte{1, 2, 3, 4, 5}, []byte("icc"), []byte{}, []byte{})
	f.Add(uint8(2), uint8(6), int8(0), int8(0), uint8(90), uint8(2), []byte{1, 2, 3, 4, 5}, []byte{}, []byte("Exif\x00\x00MM\x00*"), []byte{})
	f.Fuzz(func(t *testing.T, kind, width uint8, x0, y0 int8, quality, flags uint8, pix, icc, exif, xmp []byte) {
		m := fuzzImage(kind, int(width)%32+1, int(x0), int(y0), pix)
		o := &Options{Quality: int(quality), Lossless: flags&1 != 0, ICCProfile: icc, Exif: exif, XMP: xmp}
		if flags&2 != 0 {
			o = nil
			icc, exif, xmp = nil, nil, nil
		}
		var buf bytes.Buffer
		err := Encode(&buf, m, o)
		// Encode does not document which of two faults of the options it
		// reports, so either error is the one it returns for both.
		badExif := len(exif) != 0 && !bytes.HasPrefix(exif, exifLittleEndian) && !bytes.HasPrefix(exif, exifBigEndian)
		lossyICC := len(icc) != 0 && !o.Lossless
		switch {
		case badExif || lossyICC:
			switch err.(type) {
			case FormatError:
				if badExif {
					return
				}
			case UnsupportedError:
				if lossyICC {
					return
				}
			}
			t.Fatalf("Encode: %v for Exif without a byte-order mark %t and an ICC profile without Lossless %t", err, badExif, lossyICC)
		case err != nil:
			t.Fatalf("Encode: %v", err)
		}
		a, err := DecodeAll(&buf)
		if err != nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		for _, md := range [][2][]byte{{a.ICCProfile, icc}, {a.Exif, exif}, {a.XMP, xmp}} {
			if !bytes.Equal(md[0], md[1]) || (md[0] == nil) != (len(md[1]) == 0) {
				t.Fatalf("DecodeAll returned metadata %q, want %q", md[0], md[1])
			}
		}
		got := a.Frames[0].Image
		if want := wantModel(m); got.ColorModel() != want {
			t.Fatalf("colour model %v, want %v", got.ColorModel(), want)
		}
		b := m.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				want, have := m.At(x, y), got.At(x-b.Min.X, y-b.Min.Y)
				_, _, _, wa := want.RGBA()
				_, _, _, ha := have.RGBA()
				if wa != ha {
					t.Fatalf("alpha %d at (%d, %d), want %d", ha, x, y, wa)
				}
				if o == nil || !o.Lossless {
					continue
				}
				if isStraight(m) {
					if w, h := nrgba64(want), nrgba64(have); w != h {
						t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, h, w)
					}
				} else if fmt.Sprint(rgba(want)) != fmt.Sprint(rgba(have)) {
					t.Fatalf("pixel (%d, %d) is %v, want %v", x, y, have, want)
				}
			}
		}
	})
}

// FuzzEncodeAll checks that EncodeAll writes an animation of one to three
// frames, each of the image type that a byte of kinds selects for
// fuzzImage, of one size and bounds that differ, from samples of pix
// rotated for each frame, with any loop count and durations, losslessly
// or lossily, or returns the FormatError that it documents for a duration
// that rounds to 0 ms, and that DecodeAll returns the frames in the colour
// model that the frames choose together, with their durations rounded to
// the millisecond and the loop count: the pixels of a lossless file
// exactly, the colour divided by alpha when a frame has straight colour,
// and the alpha of a lossy one exactly.
func FuzzEncodeAll(f *testing.F) {
	f.Add([]byte{0}, uint8(7), uint16(1000), uint16(0), uint8(75), false, []byte{1, 2, 3})
	f.Add([]byte{2, 3}, uint8(5), uint16(40), uint16(3), uint8(90), true, bytes.Repeat([]byte{9, 200, 31, 0, 255, 77}, 20))
	f.Add([]byte{0, 1, 2}, uint8(9), uint16(1), uint16(1), uint8(30), true, bytes.Repeat([]byte{255, 3, 128, 64, 0, 251}, 20))
	f.Add([]byte{3, 0x82}, uint8(4), uint16(2000), uint16(65535), uint8(100), false, bytes.Repeat([]byte{255, 3, 128, 64, 0, 251}, 20))
	f.Add([]byte{6, 10, 11}, uint8(6), uint16(499), uint16(2), uint8(50), true, bytes.Repeat([]byte{1, 2, 3, 4, 5}, 30))
	f.Add([]byte{4, 5}, uint8(3), uint16(0), uint16(0), uint8(10), false, []byte{7, 7, 7, 7})
	f.Fuzz(func(t *testing.T, kinds []byte, width uint8, durationUS, loops uint16, quality uint8, lossless bool, pix []byte) {
		w := int(width)%24 + 1
		n := min(max(len(kinds), 1), 3)
		height := max(1, min(len(pix)/(8*w), 24))
		a := &Animation{LoopCount: int(loops)}
		straight, zero := false, false
		for i := range n {
			var kind uint8
			if i < len(kinds) {
				kind = kinds[i]
			}
			// Each frame takes as many samples as its type needs for the
			// common height.
			var p []byte
			if len(pix) != 0 {
				for len(p) < 8*w*height {
					p = append(p, pix[(len(p)+i)%len(pix)])
				}
				bpp := []int{1, 2, 4, 8, 4, 8, 1, 3, 4, 1, 2, 4}[(kind&0x7f)%fuzzKinds]
				p = p[:bpp*w*height]
			}
			m := fuzzImage(kind, w, i-1, 1-i, p)
			if m.Bounds().Dy() != height {
				t.Fatalf("frame %d of height %d, want %d", i, m.Bounds().Dy(), height)
			}
			d := time.Duration(durationUS) * time.Microsecond * time.Duration(i+1)
			zero = zero || d < time.Millisecond/2
			a.Frames = append(a.Frames, Frame{Image: m, Duration: d})
			straight = straight || isStraight(m)
		}
		var buf bytes.Buffer
		err := EncodeAll(&buf, a, &Options{Quality: int(quality), Lossless: lossless})
		if zero {
			if _, ok := err.(FormatError); !ok {
				t.Fatalf("EncodeAll returned %v for a duration that rounds to 0 ms", err)
			}
			return
		}
		if err != nil {
			t.Fatalf("EncodeAll: %v", err)
		}
		// The samples of each frame in 16 bits, as EncodeAll codes them,
		// and the colour form of the frames together.
		samples := func(c color.Color) [4]uint32 {
			if straight {
				n := nrgba64(c)
				return [4]uint32{uint32(n.R), uint32(n.G), uint32(n.B), uint32(n.A)}
			}
			return rgba(c)
		}
		gray, alpha, deep := true, false, false
		for _, fr := range a.Frames {
			b := fr.Image.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					s := samples(fr.Image.At(x, y))
					gray = gray && s[0] == s[1] && s[1] == s[2]
					alpha = alpha || s[3] != 0xffff
					for _, v := range s {
						deep = deep || v%0x101 != 0
					}
				}
			}
		}
		var model color.Model
		switch {
		case gray && !alpha && deep:
			model = color.Gray16Model
		case gray && !alpha:
			model = color.GrayModel
		case (!alpha || !straight) && deep:
			model = color.RGBA64Model
		case !alpha || !straight:
			model = color.RGBAModel
		case deep:
			model = color.NRGBA64Model
		default:
			model = color.NRGBAModel
		}
		got, err := DecodeAll(&buf)
		if err != nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		if got.LoopCount != a.LoopCount || len(got.Frames) != n || got.Config != (image.Config{ColorModel: model, Width: w, Height: height}) {
			t.Fatalf("%d frames of %+v played %d times, want %d of %v, %dx%d, played %d times", len(got.Frames), got.Config, got.LoopCount, n, model, w, height, a.LoopCount)
		}
		for i, fr := range got.Frames {
			if want := a.Frames[i].Duration.Round(time.Millisecond); fr.Duration != want {
				t.Errorf("frame %d of duration %v, want %v", i, fr.Duration, want)
			}
			m := a.Frames[i].Image
			b := m.Bounds()
			for y := b.Min.Y; y < b.Max.Y; y++ {
				for x := b.Min.X; x < b.Max.X; x++ {
					want, have := samples(m.At(x, y)), samples(fr.Image.At(x-b.Min.X, y-b.Min.Y))
					if !lossless {
						want, have = [4]uint32{3: want[3]}, [4]uint32{3: have[3]}
					}
					if want != have {
						t.Fatalf("frame %d: pixel (%d, %d) is %v, want %v", i, x, y, have, want)
					}
				}
			}
		}
	})
}

// FuzzEncodeGainMap checks that EncodeGainMap returns only a FormatError
// or an UnsupportedError, and writes nothing, when it rejects an input,
// and that a file it writes is one DecodeGainMap reads back: the gain
// map samples exactly, the metadata as the fractions of the bundle hold
// it, and, when the base image is lossless, its samples exactly.
func FuzzEncodeGainMap(f *testing.F) {
	pix := bytes.Repeat([]byte{20, 40, 60, 255, 30, 80, 10, 255}, 8)
	f.Add(uint8(2), uint8(8), int8(0), int8(0), uint8(1), pix)
	f.Add(uint8(2), uint8(4), int8(1), int8(-2), uint8(2), []byte{10, 20, 30, 200, 40, 50, 60, 255})
	f.Fuzz(func(t *testing.T, kind, width uint8, x0, y0 int8, flags uint8, pix []byte) {
		base := fuzzImage(kind, int(width)%16+1, int(x0), int(y0), pix)
		lossless := flags&1 != 0
		m := &GainMapImage{Base: base, Color: described(BT709, TransferFunctionSRGB)}
		switch {
		case flags&2 != 0:
			b := base.Bounds()
			gm := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
			m.GainMap = gm
			m.Metadata = metadataFrom(gainmap.Uniform(1), true)
			m.Metadata.HDRCapacityMax = m.Metadata.HDRCapacityMin
			m.Alternate = described(BT709, TransferFunctionPQ)
		case flags&4 == 0:
			s, err := hdrcolor.FromSRGB(base, hdrcolor.BT709)
			if err != nil {
				t.Fatalf("FromSRGB: %v", err)
			}
			o := DefaultGainMapOptions()
			o.Scale = int(flags)%3 + 1
			o.MultiChannel = flags&8 != 0
			g, err := GenerateGainMap(base, &LinearImage{Pix: s.Pix, Stride: s.Stride, Rect: s.Rect, Primaries: BT709}, &o)
			if err != nil {
				t.Fatalf("GenerateGainMap: %v", err)
			}
			m = g
		}
		var buf bytes.Buffer
		err := EncodeGainMap(&buf, m, &Options{Lossless: lossless})
		if err != nil {
			if buf.Len() != 0 {
				t.Fatalf("EncodeGainMap wrote %d bytes and returned %v", buf.Len(), err)
			}
			switch err.(type) {
			case FormatError, UnsupportedError:
				return
			default:
				t.Fatalf("EncodeGainMap: %T %v", err, err)
			}
		}
		g, err := DecodeGainMap(bytes.NewReader(buf.Bytes()))
		if err != nil || g.GainMapError != nil {
			t.Fatalf("DecodeGainMap: %v, gain map error %v", err, g.GainMapError)
		}
		if m.GainMap == nil {
			if g.GainMap != nil {
				t.Fatal("decoded a gain map that was not written")
			}
		} else if !samePixels(m.GainMap, g.GainMap) {
			t.Fatal("gain map samples")
		}
		if m.Metadata != nil {
			iso, err := gainmap.ToISO(m.Metadata.internal())
			if err != nil {
				t.Fatal(err)
			}
			if g.Metadata == nil || *g.Metadata.internal() != iso.Metadata() || g.Metadata.UseBaseColorSpace != m.Metadata.UseBaseColorSpace {
				t.Fatalf("metadata %+v", g.Metadata)
			}
		}
		if lossless && !samePixels(m.Base, g.Base) {
			t.Fatal("base image")
		}
	})
}

// rgba returns the RGBA of c.
func rgba(c color.Color) [4]uint32 {
	r, g, b, a := c.RGBA()
	return [4]uint32{r, g, b, a}
}
