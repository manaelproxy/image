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

package gainmap

import (
	"encoding/binary"
	"errors"
	"image"
	"math"
	"testing"

	"manael.org/x/image/internal/hdrcolor"
)

// fuzzMaxSide bounds the images the fuzz target builds, so that each input
// runs quickly.
const fuzzMaxSide = 64

// FuzzApply feeds Apply arbitrary metadata, dimensions, display boosts and
// pixels, the values that the Ultra HDR decoder takes from an untrusted
// file. It checks that Apply returns one of its documented errors or a
// result of the base image's size whose samples are all finite, and that a
// weight of 0 leaves the base image as it is but for the offsets.
func FuzzApply(f *testing.F) {
	seed := func(md Metadata, w, h, mw, mh uint8, channels uint8, boost float64, pix []byte) {
		var b []byte
		for c := range 3 {
			for _, v := range []float64{md.GainMapMin[c], md.GainMapMax[c], md.Gamma[c], md.OffsetSDR[c], md.OffsetHDR[c]} {
				b = binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
			}
		}
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(md.HDRCapacityMin))
		b = binary.LittleEndian.AppendUint64(b, math.Float64bits(md.HDRCapacityMax))
		f.Add(b, md.BaseRenditionIsHDR, w, h, mw, mh, channels, boost, pix)
	}
	pix := make([]byte, 256)
	for i := range pix {
		pix[i] = byte(i * 37)
	}
	seed(specExample(), 16, 12, 4, 3, 1, 8, pix)
	seed(specExample(), 17, 13, 5, 4, 3, math.Inf(1), pix)
	seed(Uniform(2), 8, 8, 8, 8, 1, 1, pix)
	hdr := Uniform(3)
	hdr.BaseRenditionIsHDR = true
	seed(hdr, 5, 9, 2, 3, 3, 2, pix)
	seed(Uniform(1000), 4, 4, 1, 1, 1, math.Inf(1), pix)
	bad := Uniform(2)
	bad.Gamma[1] = 0
	seed(bad, 4, 4, 4, 4, 1, 2, pix)
	seed(Uniform(2), 4, 4, 9, 9, 1, 2, pix)
	seed(Uniform(2), 40, 10, 10, 10, 1, 2, pix)

	f.Fuzz(func(t *testing.T, mdBytes []byte, baseHDR bool, w8, h8, mw8, mh8, channels uint8, boost float64, pix []byte) {
		var md Metadata
		next := func() float64 {
			if len(mdBytes) < 8 {
				return 1
			}
			v := math.Float64frombits(binary.LittleEndian.Uint64(mdBytes))
			mdBytes = mdBytes[8:]
			return v
		}
		for c := range 3 {
			md.GainMapMin[c], md.GainMapMax[c], md.Gamma[c], md.OffsetSDR[c], md.OffsetHDR[c] = next(), next(), next(), next(), next()
		}
		md.HDRCapacityMin, md.HDRCapacityMax = next(), next()
		md.BaseRenditionIsHDR = baseHDR

		w, h := int(w8)%fuzzMaxSide+1, int(h8)%fuzzMaxSide+1
		mw, mh := int(mw8)%fuzzMaxSide+1, int(mh8)%fuzzMaxSide+1
		byteAt := func(i int) byte {
			if len(pix) == 0 {
				return 0
			}
			return pix[i%len(pix)]
		}
		base := hdrcolor.NewImage(image.Rect(3, -2, 3+w, h-2), hdrcolor.BT709)
		for i := range base.Pix {
			// Linear samples from 0 to about 4, so that the base is
			// sometimes brighter than SDR white, as an HDR base is.
			base.Pix[i] = float32(byteAt(i)) / 64
		}
		var gm image.Image
		if channels%2 == 0 {
			g := image.NewGray(image.Rect(0, 0, mw, mh))
			for i := range g.Pix {
				g.Pix[i] = byteAt(i + 7)
			}
			gm = g
		} else {
			g := image.NewNRGBA(image.Rect(-1, 5, mw-1, mh+5))
			for i := range g.Pix {
				g.Pix[i] = byteAt(i + 11)
			}
			gm = g
		}

		got, err := Apply(base, gm, &md, boost)
		if err != nil {
			var fe FormatError
			var ue UnsupportedError
			// The other error Apply returns is for a max display boost
			// below 1 or NaN.
			if !errors.As(err, &fe) && !errors.As(err, &ue) && boost >= 1 {
				t.Fatalf("Apply: undocumented error %v", err)
			}
			return
		}
		if got.Rect != base.Rect || len(got.Pix) != len(base.Pix) {
			t.Fatalf("result bounds %v with %d samples, want %v", got.Rect, len(got.Pix), base.Rect)
		}
		for i, v := range got.Pix {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("sample %d is %g", i, v)
			}
		}
		weight, err := md.Weight(boost)
		if err != nil {
			t.Fatalf("Apply succeeded but Weight failed: %v", err)
		}
		if weight == 0 {
			for i, v := range got.Pix {
				c := i % 3
				if want := float32(float64(base.Pix[i]) + md.OffsetSDR[c] - md.OffsetHDR[c]); v != want {
					t.Fatalf("weight 0: sample %d = %g, want %g", i, v, want)
				}
			}
		}
	})
}

// FuzzGenerate feeds Generate arbitrary renditions and options, NaN,
// infinite, negative and huge samples among them. It checks that Generate
// rejects exactly the inputs that its documentation rules out, and that
// otherwise it returns a gain map of the documented size and type, with
// metadata that is valid, within the documented limits, and that Apply
// accepts.
func FuzzGenerate(f *testing.F) {
	pix := make([]byte, 512)
	for i := range pix {
		pix[i] = byte(i * 53)
	}
	f.Add(uint8(16), uint8(12), uint8(1), false, false, 1.0, 1.0/64, 1.0/64, pix, pix)
	f.Add(uint8(17), uint8(13), uint8(4), true, false, 2.2, 0.0, 0.0, pix, pix)
	f.Add(uint8(5), uint8(9), uint8(3), true, true, 0.5, 0.1, 1.0/256, pix, pix)
	f.Add(uint8(1), uint8(64), uint8(200), false, false, 1.0, 1.0/64, 1.0/64, pix, []byte{0xff, 0xff, 0x7f, 0x7f})
	f.Add(uint8(8), uint8(8), uint8(0), false, false, 1.0, 1.0/64, 1.0/64, pix, pix)
	f.Add(uint8(8), uint8(8), uint8(2), false, false, math.NaN(), -1.0, math.Inf(1), pix, pix)

	f.Fuzz(func(t *testing.T, w8, h8, scale uint8, multi, rawSDR bool, gamma, offSDR, offHDR float64, sdrBytes, hdrBytes []byte) {
		w, h := int(w8)%fuzzMaxSide+1, int(h8)%fuzzMaxSide+1
		word := func(b []byte, i int) uint32 {
			if len(b) == 0 {
				return 0
			}
			var v uint32
			for k := range 4 {
				v = v<<8 | uint32(b[(4*i+k)%len(b)])
			}
			return v
		}
		sdr := hdrcolor.NewImage(image.Rect(-2, 5, w-2, h+5), hdrcolor.BT709)
		valid := true
		for i := range sdr.Pix {
			if rawSDR {
				sdr.Pix[i] = math.Float32frombits(word(sdrBytes, i))
			} else if len(sdrBytes) > 0 {
				sdr.Pix[i] = float32(sdrBytes[i%len(sdrBytes)]) / 255
			}
			if v := sdr.Pix[i]; !(v >= 0 && v <= 1) {
				valid = false
			}
		}
		hdr := hdrcolor.NewImage(image.Rect(0, 0, w, h), hdrcolor.BT709)
		for i := range hdr.Pix {
			hdr.Pix[i] = math.Float32frombits(word(hdrBytes, i))
			if v := float64(hdr.Pix[i]); math.IsNaN(v) || math.IsInf(v, 0) {
				valid = false
			}
		}
		o := Options{Scale: int(scale), MultiChannel: multi, Gamma: gamma, OffsetSDR: offSDR, OffsetHDR: offHDR}
		if o.Scale < 1 || !(gamma > 0) || math.IsInf(gamma, 0) ||
			!(offSDR >= 0) || math.IsInf(offSDR, 0) || !(offHDR >= 0) || math.IsInf(offHDR, 0) {
			valid = false
		}

		gm, md, err := Generate(sdr, hdr, &o)
		if err != nil {
			if valid {
				t.Fatalf("Generate rejected valid input: %v", err)
			}
			return
		}
		if !valid {
			t.Fatal("Generate accepted invalid input")
		}
		mw, mh := (w-1)/o.Scale+1, (h-1)/o.Scale+1
		if b := gm.Bounds(); b != image.Rect(0, 0, mw, mh) {
			t.Fatalf("gain map bounds %v, want %dx%d", b, mw, mh)
		}
		switch g := gm.(type) {
		case *image.Gray:
			if multi {
				t.Fatal("single-channel gain map for MultiChannel")
			}
		case *image.NRGBA:
			if !multi {
				t.Fatal("multi-channel gain map without MultiChannel")
			}
			for i := 3; i < len(g.Pix); i += 4 {
				if g.Pix[i] != 0xff {
					t.Fatalf("alpha %d at %d", g.Pix[i], i)
				}
			}
		default:
			t.Fatalf("gain map of type %T", gm)
		}
		if err := CheckDimensions(w, h, mw, mh); err != nil {
			t.Fatalf("gain map size: %v", err)
		}
		if err := md.Validate(); err != nil {
			t.Fatalf("metadata: %v", err)
		}
		for c := range 3 {
			if !(md.GainMapMin[c] <= 0 && md.GainMapMin[c] >= -log2GainLimit &&
				md.GainMapMax[c] >= 0 && md.GainMapMax[c] <= log2GainLimit) {
				t.Fatalf("channel %d: range [%g, %g]", c, md.GainMapMin[c], md.GainMapMax[c])
			}
		}
		if md.HDRCapacityMin != 0 || md.HDRCapacityMax < minHDRCapacity || md.BaseRenditionIsHDR {
			t.Fatalf("HDR capacity [%g, %g], BaseRenditionIsHDR %v", md.HDRCapacityMin, md.HDRCapacityMax, md.BaseRenditionIsHDR)
		}
		got, err := Apply(sdr, gm, md, math.Inf(1))
		if err != nil {
			// Offsets near the float64 limit overflow float32.
			var ue UnsupportedError
			if !errors.As(err, &ue) || max(offSDR, offHDR) < 1e30 {
				t.Fatalf("Apply: %v", err)
			}
			return
		}
		for i, v := range got.Pix {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				t.Fatalf("applied sample %d is %g", i, v)
			}
		}
	})
}

// FuzzParseISO checks that ParseISO returns a FormatError or an
// UnsupportedError for arbitrary bytes, or valid metadata, read from no
// more bytes than it was given, which ToISO holds exactly, since the
// nearest fraction to each value is the one it was read from, and which
// AppendISO writes, with its use base colour space flag, as metadata that
// is read as the same, so that a gain map read from ISO 21496-1 metadata
// is written again with the metadata it had.
func FuzzParseISO(f *testing.F) {
	f.Add([]byte{0, 0, 0, 0})
	f.Add(commonDenominatorISO)
	f.Add(append(append([]byte{}, commonDenominatorISO[:4]...), append([]byte{ISOCommonDenominator | ISOBackwardDirection}, commonDenominatorISO[5:]...)...))
	fr, err := ToISO(&isoTestMetadata)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(AppendISO(nil, &fr, true))
	f.Fuzz(func(t *testing.T, b []byte) {
		m, n, err := ParseISO(b)
		if err != nil {
			var fe FormatError
			var ue UnsupportedError
			if !errors.As(err, &fe) && !errors.As(err, &ue) {
				t.Fatalf("undocumented error %v (%T)", err, err)
			}
			return
		}
		if n < 5 || n > len(b) {
			t.Fatalf("read %d of %d bytes", n, len(b))
		}
		if err := m.Metadata.Validate(); err != nil {
			t.Fatalf("metadata %+v: %v", m.Metadata, err)
		}
		fr, err := ToISO(&m.Metadata)
		if err != nil {
			t.Fatalf("ToISO(%+v): %v", m.Metadata, err)
		}
		if got := fr.Metadata(); got != m.Metadata {
			t.Fatalf("metadata %+v rounded to fractions as %+v", m.Metadata, got)
		}
		w := AppendISO(nil, &fr, m.UseBaseColorSpace)
		again, n, err := ParseISO(w)
		if err != nil || n != len(w) || again != m {
			t.Fatalf("metadata %+v written by AppendISO is read as %+v from %d of %d bytes (%v)", m.Metadata, again, n, len(w), err)
		}
	})
}
