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
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"reflect"
	"testing"
	"time"

	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// fuzzKinds is the number of kinds of image that fuzzImage makes.
const fuzzKinds = 14

// fuzzImage returns an image of the kind that kind selects, w pixels wide
// and with bounds starting at (x0, y0), whose pixels come from pix, or nil
// if pix is too short for one row. The kinds are every image type of the
// image package, so that each path of the conversion to Y′CbCr is taken,
// and, as kind 13, an image of none of them, which has only the
// image.Image methods of the image of the kind that the first byte of pix
// selects. RGBA and RGBA64 are made valid premultiplied colour, and the
// others take their samples and palette from pix as they are; the YCbCr
// and NYCbCrA of kinds 9 and 10 take their subsampling ratio from the
// first byte of pix.
func fuzzImage(kind uint8, w, x0, y0 int, pix []byte) image.Image {
	rect := func(h int) image.Rectangle { return image.Rect(x0, y0, x0+w, y0+h) }
	// rows is the number of rows of bpp bytes per pixel that pix
	// fills, up to 64.
	rows := func(bpp int) int { return min(len(pix)/(bpp*w), 64) }
	// ratio takes a subsampling ratio from the first byte of pix.
	ratio := func() image.YCbCrSubsampleRatio {
		r := []image.YCbCrSubsampleRatio{
			image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio444, image.YCbCrSubsampleRatio422,
			image.YCbCrSubsampleRatio440, image.YCbCrSubsampleRatio411, image.YCbCrSubsampleRatio410,
		}[pix[0]%6]
		pix = pix[1:]
		return r
	}
	switch kind % fuzzKinds {
	case 0:
		h := rows(4)
		if h == 0 {
			return nil
		}
		m := image.NewNRGBA(rect(h))
		copy(m.Pix, pix)
		return m
	case 1:
		h := rows(4)
		if h == 0 {
			return nil
		}
		m := image.NewRGBA(rect(h))
		copy(m.Pix, pix)
		for i := 0; i < len(m.Pix); i += 4 {
			a := m.Pix[i+3]
			m.Pix[i], m.Pix[i+1], m.Pix[i+2] = min(m.Pix[i], a), min(m.Pix[i+1], a), min(m.Pix[i+2], a)
		}
		return m
	case 2:
		h := rows(1)
		if h == 0 {
			return nil
		}
		m := image.NewGray(rect(h))
		copy(m.Pix, pix)
		return m
	case 3:
		// 4:2:0 takes 1.5 bytes per pixel on even sizes, and the chroma
		// planes round up.
		h := min(len(pix)*2/(3*w), 64)
		if h == 0 {
			return nil
		}
		// image.NewYCbCr halves coordinates by truncating division, which
		// makes the chroma planes too small for an odd negative origin.
		x0, y0 = max(x0, 0), max(y0, 0)
		m := image.NewYCbCr(rect(h), image.YCbCrSubsampleRatio420)
		n := copy(m.Y, pix)
		n += copy(m.Cb, pix[n:])
		copy(m.Cr, pix[n:])
		return m
	case 4:
		h := rows(8)
		if h == 0 {
			return nil
		}
		m := image.NewNRGBA64(rect(h))
		copy(m.Pix, pix)
		return m
	case 5:
		if len(pix) < 4 {
			return nil
		}
		// The first byte sets the palette size, up to 16 colours.
		var p color.Palette
		for i := 1; i+4 <= len(pix) && len(p) <= int(pix[0]%16); i += 4 {
			p = append(p, color.NRGBA{pix[i], pix[i+1], pix[i+2], pix[i+3]})
		}
		if len(p) == 0 {
			return nil
		}
		indices := pix[1+4*len(p):]
		h := min(len(indices)/w, 64)
		if h == 0 {
			return nil
		}
		m := image.NewPaletted(rect(h), p)
		for i := range m.Pix {
			m.Pix[i] = indices[i] % uint8(len(p))
		}
		return m
	case 6:
		h := rows(2)
		if h == 0 {
			return nil
		}
		m := image.NewGray16(rect(h))
		copy(m.Pix, pix)
		return m
	case 7:
		h := rows(8)
		if h == 0 {
			return nil
		}
		m := image.NewRGBA64(rect(h))
		copy(m.Pix, pix)
		for i := 0; i < len(m.Pix); i += 8 {
			s := m.Pix[i : i+8 : i+8]
			a := uint16(s[6])<<8 | uint16(s[7])
			for c := 0; c < 6; c += 2 {
				if v := uint16(s[c])<<8 | uint16(s[c+1]); v > a {
					s[c], s[c+1] = s[6], s[7]
				}
			}
		}
		return m
	case 8:
		h := rows(4)
		if h == 0 {
			return nil
		}
		m := image.NewCMYK(rect(h))
		copy(m.Pix, pix)
		return m
	case 9, 10:
		if len(pix) == 0 {
			return nil
		}
		r := ratio()
		// Three bytes per pixel cover the luma and chroma samples of any
		// ratio, and the alpha samples of any but 4:4:4, which pix may
		// then fill only in part.
		h := rows(3)
		if h == 0 {
			return nil
		}
		x0, y0 = max(x0, 0), max(y0, 0)
		fill := func(m *image.YCbCr) []byte {
			n := copy(m.Y, pix)
			n += copy(m.Cb, pix[n:])
			n += copy(m.Cr, pix[n:])
			return pix[n:]
		}
		if kind%fuzzKinds == 9 {
			m := image.NewYCbCr(rect(h), r)
			fill(m)
			return m
		}
		m := image.NewNYCbCrA(rect(h), r)
		copy(m.A, fill(&m.YCbCr))
		return m
	case 11:
		h := rows(1)
		if h == 0 {
			return nil
		}
		m := image.NewAlpha(rect(h))
		copy(m.Pix, pix)
		return m
	case 12:
		h := rows(2)
		if h == 0 {
			return nil
		}
		m := image.NewAlpha16(rect(h))
		copy(m.Pix, pix)
		return m
	default:
		if len(pix) < 2 {
			return nil
		}
		m := fuzzImage(pix[0]%(fuzzKinds-1), w, x0, y0, pix[1:])
		if m == nil {
			return nil
		}
		return atOnly{m}
	}
}

// atOnly hides every method of an image but those of image.Image, so
// that Encode reads its pixels with At, as it reads an image of a type it
// does not know.
type atOnly struct{ image.Image }

// gradient returns the pixels of an *image.NRGBA of w × h pixels whose
// red and green rise across and down it, of alpha a, as seeds for
// fuzzImage.
func gradient(w, h int, a uint8) []byte {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x * 255 / w), uint8(y * 255 / h), 0x80, a})
		}
	}
	return m.Pix
}

// fuzzNilOptions is the quality at which FuzzEncode passes nil options.
const fuzzNilOptions = 0xff

// FuzzEncode encodes images of each type, content, origin and quality,
// with an ICC profile, Exif and XMP, with Encode, and checks the
// properties that Encode documents: it succeeds for every image of a
// valid size with Exif that is empty or starts with a byte-order mark,
// and otherwise returns a FormatError before writing anything, and writes
// a file that internal/heif reads, whose items match the frames that
// encode returns, whose alpha is exact, whose colour image is monochrome
// exactly for a greyscale image, and whose colour description and
// metadata are those of the options, which DecodeAll returns byte for
// byte. Decode must return the reconstruction that
// av1.Encode returns for its frames, converted as checkFile converts it;
// internal/interop checks Decode against a decoder of its own. The
// quality is Options.Quality, clamped from 0 and from 101 up, and the
// options are nil at fuzzNilOptions. At a quality of 100, which is
// lossless, the Y′CbCr samples of the image that Decode returns must be
// those that ycbcr.FromImage converts the image to, which are the
// image's own for an *image.Gray, and for an *image.YCbCr and an
// *image.NYCbCrA of 4:2:0 at even coordinates; the frames of an
// *image.Gray16, *image.NRGBA64 or *image.RGBA64, which kinds 6, 4 and 7
// make and Encode codes at 10 bits, must hold the samples that
// ycbcr.ToPlanes converts it to.
func FuzzEncode(f *testing.F) {
	f.Add(uint8(0), uint8(16), int8(0), int8(0), uint8(75), gradient(17, 9, 0x80), []byte{}, []byte{}, []byte{})
	f.Add(uint8(1), uint8(8), int8(-3), int8(5), uint8(100), gradient(9, 9, 0x40), []byte{}, []byte{}, []byte{})
	f.Add(uint8(2), uint8(0), int8(1), int8(1), uint8(1), []byte{0x00}, []byte{}, []byte{}, []byte{})
	f.Add(uint8(3), uint8(4), int8(0), int8(-1), uint8(50), bytes.Repeat([]byte{0x10, 0x80, 0xf0}, 32), []byte{}, []byte{}, []byte{})
	f.Add(uint8(4), uint8(5), int8(2), int8(0), uint8(20), gradient(10, 6, 0xff), []byte{}, []byte{}, []byte{})
	f.Add(uint8(5), uint8(7), int8(2), int8(0), uint8(90), bytes.Repeat([]byte{0x03, 0xff, 0x00, 0x7f, 0x80}, 40), []byte{}, []byte{}, []byte{})
	f.Add(uint8(6), uint8(10), int8(-1), int8(3), uint8(100), gradient(10, 8, 0x30), []byte{}, []byte{}, []byte{})
	f.Add(uint8(7), uint8(5), int8(1), int8(-2), uint8(fuzzNilOptions), gradient(10, 6, 0x90), []byte{}, []byte{}, []byte{})
	f.Add(uint8(4), uint8(9), int8(-1), int8(1), uint8(100), gradient(9, 3, 0x70), []byte{}, []byte{}, []byte{})
	f.Add(uint8(7), uint8(7), int8(0), int8(1), uint8(100), gradient(7, 4, 0xd0), []byte{}, []byte{}, []byte{})
	f.Add(uint8(6), uint8(6), int8(0), int8(0), uint8(45), gradient(6, 6, 0x20), []byte("icc"), []byte{}, []byte{})
	f.Add(uint8(8), uint8(6), int8(0), int8(0), uint8(60), gradient(6, 7, 0x20), []byte{}, []byte{}, []byte{})
	f.Add(uint8(9), uint8(11), int8(2), int8(4), uint8(100), append([]byte{1}, gradient(11, 5, 0x70)...), []byte{}, []byte{}, []byte{})
	f.Add(uint8(10), uint8(12), int8(0), int8(2), uint8(100), append([]byte{0}, gradient(12, 6, 0x50)...), []byte{}, []byte{}, []byte{})
	f.Add(uint8(10), uint8(9), int8(3), int8(1), uint8(40), append([]byte{5}, gradient(9, 6, 0xc0)...), []byte{}, []byte{}, []byte{})
	f.Add(uint8(11), uint8(8), int8(0), int8(-4), uint8(30), gradient(8, 2, 0x10), []byte{}, []byte{}, []byte{})
	f.Add(uint8(12), uint8(7), int8(-2), int8(0), uint8(200), gradient(7, 3, 0x60), []byte{}, []byte{}, []byte{})
	f.Add(uint8(13), uint8(6), int8(1), int8(1), uint8(100), append([]byte{2}, gradient(6, 5, 0xa0)...), []byte{}, []byte{}, []byte{})
	f.Add(uint8(0), uint8(6), int8(0), int8(0), uint8(70), gradient(7, 5, 0x60), []byte("icc"), []byte("MM\x00*exif"), []byte("<x:xmpmeta/>"))
	f.Add(uint8(2), uint8(4), int8(0), int8(0), uint8(100), gradient(5, 3, 0xff), []byte("icc"), []byte{}, []byte{})
	f.Add(uint8(3), uint8(4), int8(0), int8(0), uint8(50), gradient(4, 4, 0xff), []byte{}, []byte("II*\x00"), []byte{})
	f.Add(uint8(0), uint8(4), int8(0), int8(0), uint8(50), gradient(4, 4, 0xff), []byte{}, []byte("Exif\x00\x00MM\x00*"), []byte{})
	f.Fuzz(func(t *testing.T, kind, width uint8, x0, y0 int8, quality uint8, pix, icc, exif, xmp []byte) {
		src := fuzzImage(kind, int(width)%64+1, int(x0), int(y0), pix)
		if src == nil {
			return
		}
		o, q := &Options{Quality: int(quality), ICCProfile: icc, Exif: exif, XMP: xmp}, min(max(int(quality), 1), 100)
		if quality == fuzzNilOptions {
			o, q = nil, DefaultQuality
		}
		var buf bytes.Buffer
		err := Encode(&buf, src, o)
		if o != nil && len(exif) != 0 && !bytes.HasPrefix(exif, []byte("II*\x00")) && !bytes.HasPrefix(exif, []byte("MM\x00*")) {
			var fe FormatError
			if !errors.As(err, &fe) || buf.Len() != 0 {
				t.Fatalf("Encode with Exif %q: %v, %d bytes written; want a FormatError and none", exif, err, buf.Len())
			}
			return
		}
		if err != nil {
			t.Fatalf("Encode of %T %v: %v", src, src.Bounds(), err)
		}
		e, err := encode(src, o)
		if err != nil {
			t.Fatal(err)
		}
		want := checkFile(t, buf.Bytes(), src, e)
		a, err := DecodeAll(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatalf("DecodeAll: %v", err)
		}
		if o != nil && (!bytes.Equal(a.ICCProfile, icc) || !bytes.Equal(a.Exif, exif) || !bytes.Equal(a.XMP, xmp)) ||
			o == nil && (a.ICCProfile != nil || a.Exif != nil || a.XMP != nil) {
			t.Fatalf("DecodeAll returned the ICC profile %q, Exif %q and XMP %q, for options %+v", a.ICCProfile, a.Exif, a.XMP, o)
		}
		got, err := Decode(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatalf("Decode: %v", err)
		}
		if err := sameImage(got, want); err != nil {
			t.Fatalf("Decode against the reconstruction: %v", err)
		}
		if q < 100 {
			return
		}
		if bitDepth(src) == 10 {
			// Decode returns no samples of a 10-bit frame, but the
			// reconstruction, which it matches, holds them.
			planes, alpha := convertedPlanes(t, src)
			if !samePixels(framePlanes(e.color), planes) || alpha != nil && !samePixels(framePlanes(e.alpha), alpha) {
				t.Fatalf("lossless encoding of %T %v: samples differ from those of ycbcr.ToPlanes", src, src.Bounds())
			}
			return
		}
		converted, _, err := ycbcr.FromImage(src, sampleFormat)
		if err != nil {
			t.Fatal(err)
		}
		if n, ok := got.(*image.NYCbCrA); ok {
			got = &n.YCbCr
		}
		if !samePixels(planesOf(got), planesOf(converted)) {
			t.Fatalf("lossless Decode of %T %v: samples differ from those of ycbcr.FromImage", src, src.Bounds())
		}
	})
}

// FuzzEncodeHDR encodes images of each type, content, origin and quality
// with EncodeHDR, in colour descriptions of any code points, with HDR
// metadata of any values and an ICC profile, Exif and XMP, and checks
// what EncodeHDR documents: it returns a FormatError for Exif without a
// byte-order mark, an UnsupportedError for colour primaries and transfer
// characteristics that Color.Space does not convert, and a FormatError
// for a mastering display whose maximum and minimum luminance are both
// 50 000, before writing anything, and otherwise writes a file that
// checkFileColor accepts, with 10-bit frames and the 'nclx' property of
// the primaries and transfer characteristics given and of its own matrix
// coefficients and range. DecodeHDR must return the reconstruction of
// its frames, the colour description and HDR metadata given, but for the
// matrix coefficients and range, and the metadata, byte for byte. At a
// quality of 100 the frames must hold the samples that ycbcr.ToPlanes
// converts the image to at 10 bits.
func FuzzEncodeHDR(f *testing.F) {
	f.Add(uint8(4), uint8(5), int8(1), int8(-1), uint8(100), uint16(9), uint16(16), uint16(0), false, uint8(3), uint32(10000000), uint32(50), uint16(1000), gradient(5, 8, 0x30), []byte{}, []byte{}, []byte{})
	f.Add(uint8(7), uint8(6), int8(0), int8(0), uint8(60), uint16(9), uint16(18), uint16(9), true, uint8(0), uint32(0), uint32(0), uint16(0), gradient(6, 8, 0x80), []byte{}, []byte("II*\x00"), []byte("<x:xmpmeta/>"))
	f.Add(uint8(6), uint8(7), int8(-3), int8(2), uint8(75), uint16(1), uint16(16), uint16(1), false, uint8(2), uint32(0), uint32(0), uint16(400), gradient(7, 2, 0x10), []byte{}, []byte{}, []byte{})
	f.Add(uint8(0), uint8(4), int8(0), int8(0), uint8(100), uint16(12), uint16(13), uint16(6), true, uint8(1), uint32(50000), uint32(0), uint16(0), gradient(4, 4, 0xc0), []byte("icc"), []byte{}, []byte{})
	f.Add(uint8(2), uint8(4), int8(0), int8(0), uint8(fuzzNilOptions), uint16(12), uint16(18), uint16(6), true, uint8(0), uint32(0), uint32(0), uint16(0), gradient(4, 4, 0xff), []byte{}, []byte{}, []byte{})
	f.Add(uint8(4), uint8(4), int8(0), int8(0), uint8(50), uint16(2), uint16(16), uint16(9), true, uint8(0), uint32(0), uint32(0), uint16(0), gradient(4, 8, 0x40), []byte{}, []byte{}, []byte{})
	f.Add(uint8(4), uint8(4), int8(0), int8(0), uint8(50), uint16(9), uint16(16), uint16(9), true, uint8(1), uint32(50000), uint32(50000), uint16(0), gradient(4, 8, 0x40), []byte{}, []byte{}, []byte{})
	f.Fuzz(func(t *testing.T, kind, width uint8, x0, y0 int8, quality uint8, cp, tc, mc uint16, full bool, hdr uint8, maxLum, minLum uint32, maxCLL uint16, pix, icc, exif, xmp []byte) {
		px := fuzzImage(kind, int(width)%64+1, int(x0), int(y0), pix)
		if px == nil {
			return
		}
		src := &HDRImage{Pixels: px, Color: Color{CICP: CICP{cp, tc, mc, full}, ICCProfile: icc}, Exif: exif, XMP: xmp}
		if hdr&1 != 0 {
			src.Color.MasteringDisplay = &MasteringDisplay{
				Primaries:  [3][2]uint16{{uint16(maxLum), uint16(minLum)}, {maxCLL, 1}, {2, 3}},
				WhitePoint: [2]uint16{uint16(maxLum >> 16), uint16(minLum >> 16)}, MaxLuminance: maxLum, MinLuminance: minLum,
			}
		}
		if hdr&2 != 0 {
			src.Color.ContentLightLevel = &ContentLightLevel{MaxCLL: maxCLL, MaxFALL: maxCLL / 2}
		}
		o := &Options{Quality: int(quality)}
		if quality == fuzzNilOptions {
			o = nil
		}
		var buf bytes.Buffer
		err := EncodeHDR(&buf, src, o)
		// EncodeHDR checks the metadata, then the code points, then the
		// mastering display.
		_, _, spaceErr := src.Color.CICP.space()
		var wantErr error
		switch {
		case len(exif) != 0 && !bytes.HasPrefix(exif, []byte("II*\x00")) && !bytes.HasPrefix(exif, []byte("MM\x00*")):
			wantErr = FormatError("")
		case spaceErr != nil:
			wantErr = UnsupportedError("")
		case hdr&1 != 0 && maxLum == 50000 && minLum == 50000:
			wantErr = FormatError("")
		}
		if wantErr != nil {
			if reflect.TypeOf(err) != reflect.TypeOf(wantErr) || buf.Len() != 0 {
				t.Fatalf("EncodeHDR of %+v with Exif %q and mastering display %+v: %v, %d bytes written; want a %T and none",
					src.Color.CICP, exif, src.Color.MasteringDisplay, err, buf.Len(), wantErr)
			}
			return
		}
		if err != nil {
			t.Fatalf("EncodeHDR of %T %v in %+v: %v", px, px.Bounds(), src.Color.CICP, err)
		}
		e, err := encodeHDR(src, o)
		if err != nil {
			t.Fatal(err)
		}
		matrix := uint16(ycbcr.BT601)
		if cp == cicpBT2020 {
			matrix = ycbcr.BT2020NCL
		}
		want := checkFileColor(t, buf.Bytes(), px, e, 10, heif.NCLX{ColourPrimaries: cp, TransferCharacteristics: tc, MatrixCoefficients: matrix, FullRange: true})
		got, err := DecodeHDR(bytes.NewReader(buf.Bytes()))
		if err != nil {
			t.Fatalf("DecodeHDR: %v", err)
		}
		if err := sameImage(got.Pixels, want); err != nil {
			t.Fatalf("DecodeHDR against the reconstruction: %v", err)
		}
		wantColor := src.Color
		wantColor.CICP.MatrixCoefficients, wantColor.CICP.FullRange = matrix, true
		if len(icc) == 0 {
			wantColor.ICCProfile = nil
		}
		nilIfEmpty := func(b []byte) []byte {
			if len(b) == 0 {
				return nil
			}
			return b
		}
		if !reflect.DeepEqual(got.Color, wantColor) || !bytes.Equal(got.Exif, nilIfEmpty(exif)) || !bytes.Equal(got.XMP, nilIfEmpty(xmp)) {
			t.Fatalf("DecodeHDR returned %s, Exif %q and XMP %q; want %s, %q and %q",
				describeColor(got.Color), got.Exif, got.XMP, describeColor(wantColor), exif, xmp)
		}
		if quality != 100 {
			return
		}
		planes, alpha, err := ycbcr.ToPlanes(px, ycbcr.Format{MatrixCoefficients: uint8(matrix), FullRange: true}, 10)
		if err != nil {
			t.Fatal(err)
		}
		if !samePixels(framePlanes(e.color), planes) || alpha != nil && !samePixels(framePlanes(e.alpha), alpha) {
			t.Fatalf("lossless encoding of %T %v: samples differ from those of ycbcr.ToPlanes", px, px.Bounds())
		}
	})
}

// FuzzEncodeAll encodes animations of up to four frames of the kinds of
// image that fuzzImage makes, mixed, cropped to the height of the
// shortest, with durations in steps of 0.1 ms, each loop count from 0 to
// 3, each quality and an ICC profile, with EncodeAll, and checks that it
// returns a FormatError before writing anything for frames of two sizes
// or a duration that rounds to 0 ms, and otherwise writes the file that
// checkEncodeAll checks: the frames that encode8 or encode10 code, in the
// colour form and at the bit depth that EncodeAll documents, which
// DecodeAll returns with their durations, the loop count and the
// profile.
func FuzzEncodeAll(f *testing.F) {
	f.Add([]byte{0, 1}, uint8(16), int8(0), int8(0), uint8(75), uint8(1), bytes.Repeat([]byte{0x10, 0x80, 0xf0, 0x40, 0xc0}, 80), []byte{100, 41}, []byte{})
	f.Add([]byte{2, 2, 6}, uint8(9), int8(-3), int8(5), uint8(100), uint8(0), bytes.Repeat([]byte{0x03, 0xff, 0x00, 0x7f}, 60), []byte{5, 255, 30}, []byte("icc"))
	f.Add([]byte{3, 9, 1, 7}, uint8(10), int8(2), int8(1), uint8(fuzzNilOptions), uint8(3), bytes.Repeat([]byte{0x20, 0x90, 0x55}, 90), []byte{10, 20, 30, 40}, []byte{})
	f.Add([]byte{4, 0}, uint8(7), int8(0), int8(-1), uint8(30), uint8(2), bytes.Repeat([]byte{0x01, 0xfe, 0x80}, 50), []byte{4, 50}, []byte{})
	f.Fuzz(func(t *testing.T, kinds []byte, width uint8, x0, y0 int8, quality, loop uint8, pix, durations, icc []byte) {
		if len(kinds) == 0 || len(pix) == 0 {
			return
		}
		w := int(width)%32 + 1
		a := &Animation{LoopCount: int(loop % 4), ICCProfile: icc}
		h := 64
		for i, k := range kinds[:min(len(kinds), 4)] {
			r := i * 7 % len(pix)
			m := fuzzImage(k, w, int(x0)+i, int(y0)-i, append(pix[r:len(pix):len(pix)], pix[:r]...))
			if m == nil {
				return
			}
			h = min(h, m.Bounds().Dy())
			var d time.Duration
			if i < len(durations) {
				d = time.Duration(durations[i]) * 100 * time.Microsecond
			}
			a.Frames = append(a.Frames, Frame{Image: m, Duration: d})
		}
		var invalid bool
		for i, fr := range a.Frames {
			b := fr.Image.Bounds()
			if s, ok := fr.Image.(interface {
				SubImage(image.Rectangle) image.Image
			}); ok {
				a.Frames[i].Image = s.SubImage(image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+h))
			}
			invalid = invalid || a.Frames[i].Image.Bounds().Size() != image.Pt(w, h) || fr.Duration < 500*time.Microsecond
		}
		o := &Options{Quality: int(quality)}
		if quality == fuzzNilOptions {
			o = nil
		}
		var buf bytes.Buffer
		err := EncodeAll(&buf, a, o)
		if invalid {
			var fe FormatError
			if !errors.As(err, &fe) || buf.Len() != 0 {
				t.Fatalf("EncodeAll of frames of two sizes or a duration of 0: %v, %d bytes written; want a FormatError and none", err, buf.Len())
			}
			return
		}
		if err != nil {
			t.Fatalf("EncodeAll: %v", err)
		}
		checkEncodeAll(t, buf.Bytes(), a, o)
	})
}

// maxFuzzPixels is the most pixels of a frame that FuzzDecode decodes,
// as a caller with a budget checks what DecodeFrameConfig reports before
// it calls Decode, so that a small input cannot make an iteration take
// seconds.
const maxFuzzPixels = 1 << 16

// FuzzDecode decodes arbitrary bytes, starting from the fixtures and the
// files that Encode writes, and checks that DecodeConfig,
// DecodeFrameConfig and Decode return without a panic, only a
// FormatError, an UnsupportedError or io.ErrUnexpectedEOF, the same
// error for what DecodeConfig reads, and for an image that all accept,
// its colour model and size, with bounds at the origin, from a frame of
// at least as many pixels. FuzzDecodeAll checks DecodeAll.
func FuzzDecode(f *testing.F) {
	addDecodeSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		c, cfgErr := DecodeConfig(bytes.NewReader(data))
		checkDecodeError(t, "DecodeConfig", cfgErr)
		fc, frameErr := DecodeFrameConfig(bytes.NewReader(data))
		if fmt.Sprint(frameErr) != fmt.Sprint(cfgErr) {
			t.Fatalf("DecodeFrameConfig: %v, but DecodeConfig: %v", frameErr, cfgErr)
		}
		if cfgErr == nil && (fc.ColorModel != c.ColorModel || fc.Width*fc.Height < c.Width*c.Height) {
			t.Fatalf("DecodeFrameConfig %d × %d with %v, for an image of %d × %d with %v", fc.Width, fc.Height, fc.ColorModel, c.Width, c.Height, c.ColorModel)
		}
		if cfgErr == nil && fc.Width*fc.Height > maxFuzzPixels {
			return
		}
		m, err := Decode(bytes.NewReader(data))
		checkDecodeError(t, "Decode", err)
		if cfgErr != nil {
			// Decode reads what DecodeConfig reads, and checks it the
			// same way, before it decodes a tile.
			if err == nil || err.Error() != cfgErr.Error() {
				t.Fatalf("Decode: %v, but DecodeConfig: %v", err, cfgErr)
			}
			return
		}
		if err != nil {
			return
		}
		if b := m.Bounds(); b.Min != (image.Point{}) || b.Dx() != c.Width || b.Dy() != c.Height || m.ColorModel() != c.ColorModel {
			t.Fatalf("%T of bounds %v, but DecodeConfig %d × %d with %v", m, b, c.Width, c.Height, c.ColorModel)
		}
	})
}

// maxFuzzSequencePixels is the most pixels of all the frames of a file of
// more than one frame together that FuzzDecodeAll decodes, so that a small
// input of many samples cannot make an iteration take seconds.
const maxFuzzSequencePixels = 1 << 18

// FuzzDecodeAll decodes arbitrary bytes, starting from the fixtures, the
// image sequences under testdata and the files that Encode writes, and
// checks that DecodeAll and DecodeAllConfig return without a panic, only a
// FormatError, an UnsupportedError or io.ErrUnexpectedEOF, and DecodeAll
// metadata that is nil or of 1 byte to 16 MiB. DecodeAllConfig must return
// the error that DecodeAll returns, or describe what it returns, and only
// files within a pixel budget, which DecodeAllConfig reports, are decoded,
// as a caller with a budget checks it. For a still file that Decode reads,
// it must return the image that Decode returns as one frame, played once,
// or fail on the metadata alone; where Decode fails other than with an
// UnsupportedError, as it does for every image sequence, DecodeAll must
// fail too. Each frame of a sequence must be of the size and colour model
// of the Animation's Config, with bounds at the origin.
func FuzzDecodeAll(f *testing.F) {
	addDecodeSeeds(f)
	for _, fx := range sequenceFixtures {
		f.Add(readFixture(f, fx.name))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		// A caller with a budget checks the frames that DecodeAllConfig
		// reports before it decodes them.
		c, cerr := DecodeAllConfig(bytes.NewReader(data))
		checkDecodeError(t, "DecodeAllConfig", cerr)
		limit := maxFuzzSequencePixels
		if c.Frames == 1 {
			limit = maxFuzzPixels
		}
		if cerr == nil && c.FramePixels > limit {
			return
		}
		a, allErr := DecodeAll(bytes.NewReader(data))
		checkDecodeError(t, "DecodeAll", allErr)
		if cerr != nil && allErr != cerr {
			t.Fatalf("DecodeAllConfig: %v, but DecodeAll: %v", cerr, allErr)
		}
		m, err := Decode(bytes.NewReader(data))
		checkDecodeError(t, "Decode", err)
		var ue UnsupportedError
		if allErr == nil && err != nil && !errors.As(err, &ue) {
			t.Fatalf("DecodeAll succeeded, but Decode: %v", err)
		}
		if allErr != nil {
			return
		}
		if want := allConfigOf(data, a); c != want {
			t.Fatalf("DecodeAllConfig = %+v, but DecodeAll returned %+v", c, want)
		}
		for _, md := range [][]byte{a.ICCProfile, a.Exif, a.XMP} {
			if md != nil && (len(md) == 0 || len(md) > 1<<24) {
				t.Fatalf("DecodeAll returned metadata of %d bytes", len(md))
			}
		}
		if err == nil {
			c, _ := DecodeConfig(bytes.NewReader(data))
			if a.Config != c || len(a.Frames) != 1 || a.LoopCount != 1 || a.Frames[0].Duration != 0 {
				t.Fatalf("DecodeAll returned %+v with %d frames and loop count %d, but DecodeConfig %+v", a.Config, len(a.Frames), a.LoopCount, c)
			}
			if err := sameImage(a.Frames[0].Image, m); err != nil {
				t.Fatalf("DecodeAll: %v", err)
			}
			return
		}
		if n := len(a.Frames); n == 0 || n > 1<<16 || a.LoopCount < 0 {
			t.Fatalf("DecodeAll returned %d frames and loop count %d", n, a.LoopCount)
		}
		for i, fr := range a.Frames {
			if fr.Image.Bounds() != image.Rect(0, 0, a.Config.Width, a.Config.Height) || fr.Image.ColorModel() != a.Config.ColorModel || fr.Duration < 0 {
				t.Fatalf("frame %d of bounds %v with %v and duration %v, for the Config %+v", i, fr.Image.Bounds(), fr.Image.ColorModel(), fr.Duration, a.Config)
			}
		}
	})
}

// FuzzDecodeHDR decodes arbitrary bytes, starting from the fixtures, the
// files that Encode writes, and one with an HDR colour description and
// metadata, and checks that DecodeHDRConfig and DecodeHDR return without
// a panic, only a FormatError, an UnsupportedError or
// io.ErrUnexpectedEOF, the same error for what DecodeHDRConfig reads,
// and for an image that both accept, its colour model, size and colour
// description, with bounds at the origin, from a frame of at least as
// many pixels, and metadata that is nil or of 1 byte to 16 MiB. Where
// Decode returns an image, DecodeHDR must return the same one or fail on
// the metadata alone. Linear must convert any image whose colour space
// Color.Space returns.
func FuzzDecodeHDR(f *testing.F) {
	addDecodeSeeds(f)
	h, err := heif.Read(bytes.NewReader(encodeBytes(f, image.NewNRGBA64(image.Rect(0, 0, 6, 4)), &Options{Quality: 60})), heif.WithData)
	if err != nil {
		f.Fatal(err)
	}
	h.Primary.Color = &heif.NCLX{ColourPrimaries: 9, TransferCharacteristics: 16, MatrixCoefficients: 9, FullRange: true}
	h.Primary.MasteringDisplay = &heif.MasteringDisplay{Primaries: [3][2]uint16{{1, 2}, {3, 4}, {5, 6}}, WhitePoint: [2]uint16{7, 8}, MaxLuminance: 9, MinLuminance: 10}
	h.Primary.ContentLightLevel = &heif.ContentLightLevel{MaxCLL: 11, MaxFALL: 12}
	var buf bytes.Buffer
	if err := heif.Write(&buf, h); err != nil {
		f.Fatal(err)
	}
	f.Add(buf.Bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		c, cfgErr := DecodeHDRConfig(bytes.NewReader(data))
		checkDecodeError(t, "DecodeHDRConfig", cfgErr)
		if cfgErr == nil && c.FrameWidth*c.FrameHeight < c.Width*c.Height {
			t.Fatalf("frame of %d × %d for an image of %d × %d", c.FrameWidth, c.FrameHeight, c.Width, c.Height)
		}
		if cfgErr == nil && c.FrameWidth*c.FrameHeight > maxFuzzPixels {
			return
		}
		m, err := DecodeHDR(bytes.NewReader(data))
		checkDecodeError(t, "DecodeHDR", err)
		if cfgErr != nil {
			if err == nil || err.Error() != cfgErr.Error() {
				t.Fatalf("DecodeHDR: %v, but DecodeHDRConfig: %v", err, cfgErr)
			}
			return
		}
		sdr, sdrErr := Decode(bytes.NewReader(data))
		if err != nil {
			var ue UnsupportedError
			if sdrErr == nil && !errors.As(err, &ue) {
				t.Fatalf("Decode succeeded, but DecodeHDR: %v", err)
			}
			return
		}
		if b := m.Pixels.Bounds(); b.Min != (image.Point{}) || b.Dx() != c.Width || b.Dy() != c.Height || m.Pixels.ColorModel() != c.ColorModel {
			t.Fatalf("%T of bounds %v, but DecodeHDRConfig %d × %d with %v", m.Pixels, b, c.Width, c.Height, c.ColorModel)
		}
		if !reflect.DeepEqual(m.Color, c.Color) {
			t.Fatalf("DecodeHDR returned the colour %+v, but DecodeHDRConfig %+v", m.Color, c.Color)
		}
		for _, md := range [][]byte{m.Color.ICCProfile, m.Exif, m.XMP} {
			if md != nil && (len(md) == 0 || len(md) > 1<<24) {
				t.Fatalf("DecodeHDR returned metadata of %d bytes", len(md))
			}
		}
		if sdrErr == nil {
			if err := sameImage(m.Pixels, sdr); err != nil {
				t.Fatalf("DecodeHDR: %v", err)
			}
		}
		if _, _, err := m.Color.Space(); err == nil {
			if _, err := m.Linear(ReferenceWhite, DefaultHLGPeak); err != nil {
				t.Fatalf("Linear: %v", err)
			}
		}
	})
}

// FuzzDecodeGainMap decodes arbitrary data with DecodeGainMap, seeded with
// the fixtures, which include files with gain maps, and files that Encode
// writes, and checks that it returns without a panic, and only a
// FormatError, an UnsupportedError or io.ErrUnexpectedEOF, for a file
// whose frame DecodeFrameConfig bounds. Where it returns, Decode must
// return its base image, or, where it fails, Decode or DecodeAll must fail
// too. GainMapError must be one of those errors too, and a gain map must
// come with metadata, no larger than the base image in either direction,
// and HDR must apply it, or return an UnsupportedError for a colour space
// that it does not convert.
func FuzzDecodeGainMap(f *testing.F) {
	addDecodeSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := DecodeFrameConfig(bytes.NewReader(data))
		if err != nil || c.Width*c.Height > maxFuzzPixels {
			return
		}
		g, err := DecodeGainMap(bytes.NewReader(data))
		checkDecodeError(t, "DecodeGainMap", err)
		m, decErr := Decode(bytes.NewReader(data))
		if err != nil {
			if _, allErr := DecodeAll(bytes.NewReader(data)); decErr == nil && allErr == nil {
				t.Fatalf("Decode and DecodeAll succeeded, but DecodeGainMap: %v", err)
			}
			return
		}
		if decErr != nil {
			t.Fatalf("DecodeGainMap succeeded, but Decode: %v", decErr)
		}
		if err := sameImage(g.Base, m); err != nil {
			t.Fatalf("base image: %v", err)
		}
		var fe FormatError
		var ue UnsupportedError
		if g.GainMapError != nil && g.GainMapError != io.ErrUnexpectedEOF && !errors.As(g.GainMapError, &fe) && !errors.As(g.GainMapError, &ue) {
			t.Fatalf("GainMapError: unexpected error %v (%T)", g.GainMapError, g.GainMapError)
		}
		if g.GainMap == nil {
			if g.Metadata != nil {
				t.Fatal("metadata without a gain map")
			}
			return
		}
		if g.GainMapError != nil || g.Metadata == nil {
			t.Fatalf("gain map with metadata %v and GainMapError %v", g.Metadata, g.GainMapError)
		}
		if gb, b := g.GainMap.Bounds(), g.Base.Bounds(); gb.Dx() > b.Dx() || gb.Dy() > b.Dy() {
			t.Fatalf("gain map of %v for a base image of %v", gb, b)
		}
		for _, boost := range []float64{1, 4, math.Inf(1)} {
			if _, err := g.HDR(boost); err != nil && !errors.As(err, &ue) {
				t.Fatalf("HDR(%g): %v", boost, err)
			}
		}
	})
}

// fuzzGainMap returns a gain map of w × h pixels whose samples repeat
// pix: an *image.Gray, an *image.Gray16 or, for a multi-channel gain map,
// an *image.NRGBA, whose alpha comes from pix too, as kind selects.
func fuzzGainMap(kind uint8, w, h int, pix []byte) image.Image {
	if len(pix) == 0 {
		pix = []byte{0x80}
	}
	r := image.Rect(0, 0, w, h)
	var m image.Image
	var dst []byte
	switch kind % 3 {
	case 0:
		g := image.NewGray(r)
		m, dst = g, g.Pix
	case 1:
		g := image.NewGray16(r)
		m, dst = g, g.Pix
	default:
		g := image.NewNRGBA(r)
		m, dst = g, g.Pix
	}
	for i := range dst {
		dst[i] = pix[i%len(pix)]
	}
	return m
}

// FuzzEncodeGainMap encodes base images of each type, content and origin
// with gain maps of each kind and of sizes from the base image's to a
// quarter of it, at each pair of qualities, with metadata and colour
// descriptions of any values, and checks the properties that
// EncodeGainMap documents: it fails, with a FormatError or an
// UnsupportedError and without writing anything, exactly for the inputs
// that it documents as errors, the colour primaries of the base image,
// the dimensions of the gain map, its metadata, as Ultra HDR v1.1 and the
// fractions of ISO 21496-1 constrain it, and a gain map whose alpha does
// not round to 255; and otherwise writes a file that DecodeGainMap reads
// with a gain map, of the sizes and colour descriptions of the input,
// whose metadata is the input's rounded to fractions, and whose gain map
// is returned as an *image.Gray when it is single-channel and an
// *image.YCbCr otherwise.
func FuzzEncodeGainMap(f *testing.F) {
	f.Add(uint8(0), uint8(15), int8(0), int8(0), uint8(0), uint8(3), uint8(80), uint8(60), uint8(1), uint16(1), uint16(9), uint16(16),
		-0.5, 2.0, 1.0, 1.0/64, 1.0/64, 0.0, 2.0, gradient(16, 9, 0xff), []byte{0x20, 0x90, 0xf0})
	f.Add(uint8(4), uint8(8), int8(-3), int8(5), uint8(2), uint8(0), uint8(fuzzNilOptions), uint8(100), uint8(0), uint16(12), uint16(2), uint16(2),
		0.25, 3.5, 2.0, 0.0, 0.5, 0.5, 3.0, gradient(9, 4, 0x40), []byte{0x10, 0x20, 0x30, 0xff})
	f.Add(uint8(8), uint8(5), int8(1), int8(1), uint8(1), uint8(1), uint8(100), uint8(1), uint8(4), uint16(9), uint16(1), uint16(18),
		0.0, 1.0, 0.5, 1.0, 1.0, 1.0, 1.0000001, gradient(6, 7, 0xff), []byte{0x00, 0x01, 0x02})
	f.Add(uint8(2), uint8(7), int8(0), int8(0), uint8(2), uint8(1), uint8(50), uint8(50), uint8(2), uint16(1), uint16(1), uint16(16),
		-1.0, 1.0, 1.0, 0.1, 0.1, 0.0, 1.0, gradient(8, 8, 0xff), []byte{0x80, 0x80, 0x80, 0xfe})
	f.Fuzz(func(t *testing.T, kind, width uint8, x0, y0 int8, gmKind, scale, quality, gmQuality, flags uint8, cp, altCP, altTC uint16,
		gmMin, gmMax, gamma, offSDR, offHDR, capMin, capMax float64, pix, gpix []byte) {
		base := fuzzImage(kind, int(width)%64+1, int(x0), int(y0), pix)
		if base == nil {
			return
		}
		b := base.Bounds()
		s := int(scale)%4 + 1
		gw, gh := (b.Dx()-1)/s+1, (b.Dy()-1)/s+1
		if flags&4 != 0 {
			// A gain map one pixel wider, whose aspect ratio may differ.
			gw++
		}
		gm := fuzzGainMap(gmKind, gw, gh, gpix)
		md := &GainMapMetadata{HDRCapacityMin: capMin, HDRCapacityMax: capMax, UseBaseColorSpace: flags&1 != 0}
		for c := range 3 {
			md.GainMapMin[c], md.GainMapMax[c], md.Gamma[c], md.OffsetSDR[c], md.OffsetHDR[c] = gmMin, gmMax, gamma, offSDR, offHDR
		}
		if flags&2 != 0 {
			// Metadata of three channels.
			md.GainMapMax[1] = gmMax * 2
		}
		m := &GainMapImage{
			Base: base, Color: Color{CICP: CICP{ColorPrimaries: cp, TransferCharacteristics: cicpSRGB}},
			GainMap: gm, Metadata: md,
			Alternate: Color{CICP: CICP{ColorPrimaries: altCP, TransferCharacteristics: altTC, MatrixCoefficients: 9, FullRange: true}},
		}
		o := &Options{Quality: int(quality), GainMapQuality: int(gmQuality)}
		if quality == fuzzNilOptions {
			o = nil
		}
		var buf bytes.Buffer
		err := EncodeGainMap(&buf, m, o)

		// EncodeGainMap checks the colour description of the base
		// image, then the dimensions of the gain map, then its metadata
		// and then its alpha.
		in := md.internal()
		iso, isoErr := gainmap.ToISO(&in)
		rounded := iso.Metadata()
		_, alpha, _ := ycbcr.FromImage(gm, ycbcr.Format{MatrixCoefficients: ycbcr.BT601, FullRange: true})
		_, _, spaceErr := m.Color.CICP.space()
		dimErr := gainmap.CheckDimensions(b.Dx(), b.Dy(), gw, gh)
		var wantErr error
		switch {
		case spaceErr != nil:
			wantErr = UnsupportedError("")
		case dimErr != nil:
			wantErr = convertError(dimErr)
		case in.Validate() != nil || isoErr != nil || rounded.Validate() != nil:
			wantErr = FormatError("")
		case alpha != nil:
			wantErr = UnsupportedError("")
		}
		if wantErr != nil {
			if reflect.TypeOf(err) != reflect.TypeOf(wantErr) || buf.Len() != 0 {
				t.Fatalf("EncodeGainMap of %v with a %T gain map of %dx%d, metadata %+v and primaries %d: %v, %d bytes written; want a %T and none",
					b, gm, gw, gh, md, cp, err, buf.Len(), wantErr)
			}
			return
		}
		if err != nil {
			t.Fatalf("EncodeGainMap of %v with a %T gain map of %dx%d and metadata %+v: %v", b, gm, gw, gh, md, err)
		}
		d, err := DecodeGainMap(bytes.NewReader(buf.Bytes()))
		if err != nil || d.GainMapError != nil || d.GainMap == nil {
			t.Fatalf("DecodeGainMap: %v, gain map %T, %v", err, d.GainMap, d.GainMapError)
		}
		p, _, _ := m.Color.CICP.space()
		_, matrix := codePoints(p)
		wantColor := Color{CICP: CICP{ColorPrimaries: cp, TransferCharacteristics: cicpSRGB, MatrixCoefficients: matrix, FullRange: true}}
		wantMD := &GainMapMetadata{
			GainMapMin: rounded.GainMapMin, GainMapMax: rounded.GainMapMax, Gamma: rounded.Gamma,
			OffsetSDR: rounded.OffsetSDR, OffsetHDR: rounded.OffsetHDR,
			HDRCapacityMin: rounded.HDRCapacityMin, HDRCapacityMax: rounded.HDRCapacityMax,
			UseBaseColorSpace: md.UseBaseColorSpace,
		}
		if !reflect.DeepEqual(d.Color, wantColor) || !reflect.DeepEqual(d.Alternate, m.Alternate) || !reflect.DeepEqual(d.Metadata, wantMD) {
			t.Fatalf("DecodeGainMap returned %s, %s and %+v; want %s, %s and %+v",
				describeColor(d.Color), describeColor(d.Alternate), d.Metadata, describeColor(wantColor), describeColor(m.Alternate), wantMD)
		}
		if d.Base.Bounds().Size() != b.Size() || d.GainMap.Bounds().Size() != image.Pt(gw, gh) {
			t.Fatalf("DecodeGainMap returned a base image of %v and a gain map of %v; want %v and %dx%d", d.Base.Bounds(), d.GainMap.Bounds(), b, gw, gh)
		}
		_, gray := d.GainMap.(*image.Gray)
		_, ycc := d.GainMap.(*image.YCbCr)
		if grayModel(gm) != gray || !gray && !ycc {
			t.Fatalf("gain map %T returned as %T", gm, d.GainMap)
		}
	})
}

// addDecodeSeeds adds the fixtures and files that Encode and EncodeAll
// write to the corpus of a decoding fuzz target.
func addDecodeSeeds(f *testing.F) {
	for _, fx := range fixtures {
		f.Add(readFixture(f, fx.name))
	}
	for _, e := range []struct {
		m image.Image
		o *Options
	}{
		{fuzzImage(0, 9, 0, 0, bytes.Repeat([]byte{0x10, 0x80, 0xf0, 0x40}, 9*5)), &Options{Quality: 60}},
		{fuzzImage(2, 7, 0, 0, bytes.Repeat([]byte{0x33, 0xcc}, 21)), &Options{Quality: 60}},
		{fuzzImage(0, 5, 0, 0, bytes.Repeat([]byte{0x10, 0x80, 0xf0, 0x40}, 5*3)), &Options{Quality: 60, ICCProfile: []byte("icc"), Exif: []byte("MM\x00*exif"), XMP: []byte("<x:xmpmeta/>")}},
	} {
		var buf bytes.Buffer
		if err := Encode(&buf, e.m, e.o); err != nil {
			f.Fatal(err)
		}
		f.Add(buf.Bytes())
	}
	// A sequence that EncodeAll writes, with alpha and repeated.
	a := &Animation{LoopCount: 2, Frames: []Frame{
		{Image: fuzzImage(0, 6, 0, 0, bytes.Repeat([]byte{0x10, 0x80, 0xf0, 0x40}, 6*4)), Duration: 40 * time.Millisecond},
		{Image: fuzzImage(1, 6, 0, 0, bytes.Repeat([]byte{0x30, 0x20, 0x10, 0x40}, 6*4)), Duration: 60 * time.Millisecond},
	}}
	var buf bytes.Buffer
	if err := EncodeAll(&buf, a, &Options{Quality: 60}); err != nil {
		f.Fatal(err)
	}
	f.Add(buf.Bytes())
}

// checkDecodeError fails t when err is not nil and not one of the errors
// that Decode and DecodeConfig document for a malformed, truncated or
// unsupported file.
func checkDecodeError(t *testing.T, what string, err error) {
	t.Helper()
	var fe FormatError
	var ue UnsupportedError
	if err != nil && err != io.ErrUnexpectedEOF && !errors.As(err, &fe) && !errors.As(err, &ue) {
		t.Fatalf("%s: unexpected error %v (%T)", what, err, err)
	}
}
