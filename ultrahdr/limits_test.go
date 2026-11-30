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
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"runtime"
	"strconv"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// zeroJPEG returns a w × h JPEG image whose coefficients are all 0, of the
// kinds that image/jpeg does not write: one component for each of the
// sampling factors given, as h<<4 | v, an Adobe segment with the transform
// given unless it is negative, one quantisation table, and a DC and an AC
// Huffman table of one code each, so that a block takes two bits, its DC
// difference and its end of block, or one in the DC scan that is all a
// progressive image has here (ITU-T T.81, Annex G.1.2.1).
func zeroJPEG(w, h int, sampling []byte, adobe int, progressive bool) []byte {
	b := []byte{0xff, 0xd8}
	seg := func(m byte, p ...byte) {
		b = append(b, 0xff, m, byte((len(p)+2)>>8), byte(len(p)+2))
		b = append(b, p...)
	}
	if adobe >= 0 {
		seg(0xee, 'A', 'd', 'o', 'b', 'e', 0, 100, 0, 0, 0, 0, byte(adobe))
	}
	seg(0xdb, append([]byte{0}, bytes.Repeat([]byte{1}, 64)...)...)
	sof := []byte{8, byte(h >> 8), byte(h), byte(w >> 8), byte(w), byte(len(sampling))}
	maxH, maxV := 1, 1
	for i, hv := range sampling {
		sof = append(sof, byte(i+1), hv, 0)
		maxH, maxV = max(maxH, int(hv>>4)), max(maxV, int(hv&15))
	}
	sos := []byte{byte(len(sampling))}
	for i := range sampling {
		sos = append(sos, byte(i+1), 0)
	}
	marker, bits := byte(0xc0), 2
	sos = append(sos, 0, 63, 0)
	if progressive {
		marker, bits = 0xc2, 1
		sos[len(sos)-2] = 0 // Se: the DC coefficient only
	}
	seg(marker, sof...)
	one := append([]byte{1}, make([]byte, 15)...) // one code of length 1
	seg(0xc4, append(append([]byte{0x00}, one...), 0)...)
	seg(0xc4, append(append([]byte{0x10}, one...), 0)...)
	seg(0xda, sos...)
	// A single component is coded one block at a time, whatever its
	// sampling factors (Section A.2.2).
	blocks := ((w + 7) / 8) * ((h + 7) / 8)
	if len(sampling) > 1 {
		blocks = 0
		mcus := ((w + 8*maxH - 1) / (8 * maxH)) * ((h + 8*maxV - 1) / (8 * maxV))
		for _, hv := range sampling {
			blocks += mcus * int(hv>>4) * int(hv&15)
		}
	}
	b = append(b, make([]byte, (blocks*bits+7)/8)...)
	return append(b, 0xff, 0xd9)
}

// declare returns a copy of the JPEG image b whose frame header declares w
// × h pixels, with the scan data that b holds for its own size.
func declare(b []byte, w, h int) []byte {
	b = bytes.Clone(b)
	for i := 2; i+4 < len(b); {
		m, n := b[i+1], int(b[i+2])<<8|int(b[i+3])
		if m == 0xc0 || m == 0xc2 {
			b[i+5], b[i+6], b[i+7], b[i+8] = byte(h>>8), byte(h), byte(w>>8), byte(w)
			return b
		}
		i += 2 + n
	}
	panic("no frame header")
}

// ultraHDR returns an Ultra HDR file of the base and gain map images
// given, with the XMP and ISO 21496-1 metadata and the MPF segment of a
// file that libultrahdr writes.
func ultraHDR(t testing.TB, base, gainMap []byte) []byte {
	u := xmpFile(t, &testMetadata, true)
	u.Base, u.GainMap = base, gainMap
	u.PrimaryISO, u.GainMapISO = []byte{0, 0, 0, 0}, imagetest.ISO21496(fixture(&testMetadata), true)
	return u.Assemble()
}

// TestDecodeConfigLargestImage checks the check that the package
// documentation asks a program to make before DecodeAll: an Ultra HDR file
// whose two images declare the largest size that a JPEG frame header
// holds, which DecodeAll would take up to 120 GiB to decode, reports that
// size through jpeg.DecodeConfig without allocating for it, after reading
// past the XMP, ISO 21496-1 and MPF segments of the primary image.
func TestDecodeConfigLargestImage(t *testing.T) {
	const side = maxJPEGSide
	for name, tc := range map[string]struct {
		base, gainMap []byte
		model         color.Model
	}{
		"progressive YCbCr": {
			zeroJPEG(8, 8, []byte{0x11, 0x11, 0x11}, -1, true),
			zeroJPEG(8, 8, []byte{0x11, 0x11, 0x11}, -1, true),
			color.YCbCrModel,
		},
		"progressive CMYK": {
			zeroJPEG(8, 8, []byte{0x11, 0x11, 0x11, 0x11}, 0, true),
			zeroJPEG(8, 8, []byte{0x11}, -1, false),
			color.CMYKModel,
		},
	} {
		t.Run(name, func(t *testing.T) {
			data := ultraHDR(t, declare(tc.base, side, side), declare(tc.gainMap, side, side))
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			c, err := jpeg.DecodeConfig(bytes.NewReader(data))
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatalf("DecodeConfig of %d bytes: %v", len(data), err)
			}
			if c.Width != side || c.Height != side || c.ColorModel != tc.model {
				t.Errorf("DecodeConfig = %dx%d %v, want %dx%d %v", c.Width, c.Height, c.ColorModel, side, side, tc.model)
			}
			if n := after.TotalAlloc - before.TotalAlloc; n > 1<<16 {
				t.Errorf("DecodeConfig allocated %d bytes for a %d-byte file", n, len(data))
			}
			t.Logf("%d-byte file, %d bytes allocated", len(data), after.TotalAlloc-before.TotalAlloc)
		})
	}
}

// TestDecodeAllMemory checks the bytes per pixel of the primary image that
// the package documentation gives for DecodeAll and HDR, on the files that
// take the most: a progressive primary image of four components, which
// image/jpeg decodes with 24 bytes per pixel and whose gain map DecodeAll
// then does not decode, and a progressive YCbCr 4:4:4 primary image with a
// gain map of the same size and encoding, which take 15 bytes per pixel
// each, the gain map then taking 12 bytes per pixel in HDR.
func TestDecodeAllMemory(t *testing.T) {
	const w, h = 512, 384
	ycbcr := zeroJPEG(w, h, []byte{0x11, 0x11, 0x11}, -1, true)
	for name, tc := range map[string]struct {
		data    []byte
		gainMap bool
	}{
		"progressive CMYK":  {ultraHDR(t, zeroJPEG(w, h, []byte{0x11, 0x11, 0x11, 0x11}, 0, true), ycbcr), false},
		"progressive YCbCr": {ultraHDR(t, ycbcr, ycbcr), true},
	} {
		t.Run(name, func(t *testing.T) {
			// The slack covers what does not grow with the pixels: the
			// file, the segments read from it, and tables of a row and of
			// a column.
			const slack = 1 << 17
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			m, err := DecodeAll(bytes.NewReader(tc.data))
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.GainMap != nil; got != tc.gainMap {
				t.Fatalf("gain map decoded: %v, want %v (GainMapError %v)", got, tc.gainMap, m.GainMapError)
			}
			n := after.TotalAlloc - before.TotalAlloc
			t.Logf("DecodeAll: %.2f bytes per pixel", float64(n)/(w*h))
			if limit := uint64(30*w*h + slack); n > limit {
				t.Errorf("DecodeAll allocated %d bytes, more than the %d of 30 per pixel", n, limit)
			}
			if !tc.gainMap {
				return
			}
			runtime.ReadMemStats(&before)
			hdr, err := m.HDR(4)
			runtime.ReadMemStats(&after)
			if err != nil {
				t.Fatal(err)
			}
			if hdr.Rect != image.Rect(0, 0, w, h) {
				t.Fatalf("HDR rendition of %v", hdr.Rect)
			}
			n = after.TotalAlloc - before.TotalAlloc
			t.Logf("HDR: %.2f bytes per pixel", float64(n)/(w*h))
			if limit := uint64(36*w*h + slack); n > limit {
				t.Errorf("HDR allocated %d bytes, more than the %d of 36 per pixel", n, limit)
			}
		})
	}
}

// bufferKinds are JPEG images of each kind whose buffers image/jpeg sizes
// differently, as zeroJPEG takes them: the sampling factors of each
// component, the transform of an Adobe segment or -1 for none, and
// whether the image is progressive. flex marks sampling factors that are
// none of the subsampling ratios of image.YCbCr, which image/jpeg decodes
// from Go 1.27 and rejects before then.
var bufferKinds = map[string]struct {
	sampling    []byte
	adobe       int
	progressive bool
	flex        bool
}{
	"grayscale":             {[]byte{0x11}, -1, false, false},
	"grayscale 2x2":         {[]byte{0x22}, -1, false, false},
	"YCbCr 4:2:0":           {[]byte{0x22, 0x11, 0x11}, -1, false, false},
	"YCbCr 4:2:2":           {[]byte{0x21, 0x11, 0x11}, -1, false, false},
	"YCbCr 4:1:1":           {[]byte{0x41, 0x11, 0x11}, -1, false, false},
	"YCbCr 4:4:4":           {[]byte{0x11, 0x11, 0x11}, -1, false, false},
	"YCbCr flex":            {[]byte{0x21, 0x12, 0x12}, -1, false, true},
	"progressive grayscale": {[]byte{0x11}, -1, true, false},
	"progressive YCbCr":     {[]byte{0x22, 0x11, 0x11}, -1, true, false},
	"Adobe RGB":             {[]byte{0x11, 0x11, 0x11}, 0, false, false},
	"CMYK":                  {[]byte{0x11, 0x11, 0x11, 0x11}, 0, false, false},
	"YCbCrK":                {[]byte{0x22, 0x11, 0x11, 0x22}, 2, false, false},
	"progressive CMYK":      {[]byte{0x11, 0x11, 0x11, 0x11}, 0, true, false},
}

// TestJPEGBuffers checks the buffers that jpegBuffers counts against what
// jpeg.Decode allocates, on images whose sides are and are not whole MCUs,
// so that the check DecodeAll makes follows image/jpeg.
func TestJPEGBuffers(t *testing.T) {
	for name, tc := range bufferKinds {
		for _, size := range []image.Point{{512, 384}, {509, 383}} {
			t.Run(fmt.Sprintf("%s %dx%d", name, size.X, size.Y), func(t *testing.T) {
				data := zeroJPEG(size.X, size.Y, tc.sampling, tc.adobe, tc.progressive)
				img, err := scanJPEG(data)
				if err != nil {
					t.Fatal(err)
				}
				var want uint64
				for _, n := range jpegBuffers(img) {
					want += n
				}
				// The slack covers what does not grow with the pixels:
				// the decoder and its tables, and the rounding of each
				// buffer up to whole pages.
				const slack = 1 << 16
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				_, err = jpeg.Decode(bytes.NewReader(data))
				runtime.ReadMemStats(&after)
				var ue jpeg.UnsupportedError
				if tc.flex && errors.As(err, &ue) {
					// image/jpeg before Go 1.27 rejects the sampling
					// factors in the frame header, before allocating
					// anything, and DecodeAll then rejects the image
					// too.
					t.Skipf("jpeg.Decode: %v", err)
				}
				if err != nil {
					t.Fatal(err)
				}
				if n := after.TotalAlloc - before.TotalAlloc; n < want || n > want+slack {
					t.Errorf("jpeg.Decode allocated %d bytes, want %d to %d", n, want, want+slack)
				}
			})
		}
	}
}

// TestDecodeAllBufferLimit checks that DecodeAll returns an
// UnsupportedError rather than panicking for an image whose buffers an
// int cannot count in bytes, which image/jpeg would size with int
// arithmetic that overflows. The largest image that a frame header
// declares has such buffers where an int is 32 bits, which the 386 job in
// CI runs, and none where it is 64 bits, where the check is made against
// the limit of 32 bits instead and DecodeAll is not called, since the
// image takes gigabytes.
func TestDecodeAllBufferLimit(t *testing.T) {
	const side = maxJPEGSide
	for name, tc := range bufferKinds {
		t.Run(name, func(t *testing.T) {
			data := declare(zeroJPEG(8, 8, tc.sampling, tc.adobe, tc.progressive), side, side)
			img, err := scanJPEG(data)
			if err != nil {
				t.Fatal(err)
			}
			var ue UnsupportedError
			if err := checkBuffers(img, math.MaxInt32); !errors.As(err, &ue) {
				t.Errorf("checkBuffers with a limit of 32 bits: %v, want an UnsupportedError", err)
			}
			if err := checkBuffers(img, math.MaxInt64); err != nil {
				t.Errorf("checkBuffers with a limit of 64 bits: %v", err)
			}
			if strconv.IntSize != 32 {
				return
			}
			for _, file := range [][]byte{data, ultraHDR(t, data, zeroJPEG(8, 8, []byte{0x11}, -1, false))} {
				m, err := DecodeAll(bytes.NewReader(file))
				if !errors.As(err, &ue) {
					t.Errorf("DecodeAll of %d bytes = %v, %v, want an UnsupportedError", len(file), m, err)
				}
			}
		})
	}
}

// TestDecodeAllGainMapBufferLimit checks the gain map against the same
// limit: a progressive gain map takes 4 bytes per pixel for its
// coefficients, more than a baseline primary image of the same size takes
// at 1, so it can overflow where the primary image does not.
func TestDecodeAllGainMapBufferLimit(t *testing.T) {
	const side = 46000 // 46000² bytes fit in an int32, 4 × 46000² do not
	base := declare(zeroJPEG(8, 8, []byte{0x11}, -1, false), side, side)
	gainMap := declare(zeroJPEG(8, 8, []byte{0x11}, -1, true), side, side)
	for _, tc := range []struct {
		data []byte
		ok   bool
	}{{base, true}, {gainMap, false}} {
		img, err := scanJPEG(tc.data)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkBuffers(img, math.MaxInt32); (err == nil) != tc.ok {
			t.Errorf("checkBuffers of a %s image: %v", map[bool]string{true: "baseline", false: "progressive"}[tc.ok], err)
		}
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
