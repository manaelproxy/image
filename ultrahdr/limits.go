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
	"fmt"
	"math"
)

// maxBuffer is the largest buffer, in bytes, that DecodeAll has image/jpeg
// allocate to decode an image, and that EncodeAll joins a file into: the
// largest that an int counts, 2 GiB - 1 where an int is 32 bits. image/jpeg
// sizes its buffers from the frame header with int arithmetic and panics
// on one that overflows, so DecodeAll checks them before calling
// jpeg.Decode. Where an int is 64 bits, no frame header asks for a buffer
// that large.
const maxBuffer = math.MaxInt

// checkBuffers returns an UnsupportedError for a JPEG image that image/jpeg
// would decode into a buffer of more than limit bytes.
func checkBuffers(img *jpegImage, limit uint64) error {
	for _, n := range jpegBuffers(img) {
		if n > limit {
			w, h := frameSize(img.sof)
			return UnsupportedError(fmt.Sprintf(
				"JPEG image of %dx%d, which image/jpeg decodes into a buffer of %d bytes, more than %d",
				w, h, n, limit))
		}
	}
	return nil
}

// frameSize returns the number of samples per line and of lines, X and Y
// in ITU-T T.81, Table B.2, of the frame header sof.
func frameSize(sof []byte) (w, h int) {
	return int(sof[3])<<8 | int(sof[4]), int(sof[1])<<8 | int(sof[2])
}

// jpegBuffers returns the size in bytes of each buffer that image/jpeg
// allocates from the frame header of img to decode it, as the Go 1.26 and
// 1.27 sources of image/jpeg allocate them, or nil for an image that
// image/jpeg rejects before it allocates any (processSOF in reader.go).
// The buffers are:
//
//   - the image, image.Gray or image.YCbCr, whose sides are rounded up to
//     whole MCUs, with its chroma at 4:4:4 for sampling factors that are
//     none of the subsampling ratios of image.YCbCr, which Go 1.27 decodes
//     and Go 1.26 rejects before allocating (makeImg in scan.go);
//   - for four components, the fourth one, of as many samples as the
//     first (makeImg);
//   - for a progressive image, the coefficients of each component, 64
//     int32 per block, which image/jpeg keeps until the last scan
//     (processSOS in scan.go);
//   - the image.RGBA or image.CMYK, of 4 bytes per pixel, into which it
//     converts an image of four components with an Adobe segment, and one
//     of three components that is RGB rather than YCbCr (applyBlack and
//     convertToRGB in reader.go).
//
// The sizes are computed in uint64, which holds them for any frame header.
func jpegBuffers(img *jpegImage) []uint64 {
	// The frame header, ITU-T T.81, B.2.2: P, Y, X and Nf, followed by
	// Ci, Hi<<4 | Vi and Tqi for each of the Nf components.
	p := img.sof
	if !img.framed || len(p) < 6 || p[0] != 8 {
		return nil
	}
	nComp := int(p[5])
	if (nComp != 1 && nComp != 3 && nComp != 4) || len(p) != 6+3*nComp {
		return nil
	}
	var hs, vs [4]uint64
	maxH, maxV := uint64(1), uint64(1)
	for i := range nComp {
		hv := p[7+3*i]
		h, v := uint64(hv>>4), uint64(hv&15)
		if h < 1 || h > 4 || v < 1 || v > 4 {
			return nil
		}
		if nComp == 1 {
			// image/jpeg codes a single component one block at a time,
			// whatever its sampling factors (Section A.2.2).
			h, v = 1, 1
		}
		hs[i], vs[i] = h, v
		maxH, maxV = max(maxH, h), max(maxV, v)
	}
	w, h := frameSize(p)
	// The number of MCUs across and down, and the sides of the image that
	// image/jpeg allocates, rounded up to them.
	mxx := (uint64(w) + 8*maxH - 1) / (8 * maxH)
	myy := (uint64(h) + 8*maxV - 1) / (8 * maxV)
	pw, ph := 8*maxH*mxx, 8*maxV*myy
	pixels := 4 * uint64(w) * uint64(h)

	var bufs []uint64
	if nComp == 1 {
		bufs = append(bufs, pw*ph)
	} else {
		// image.NewYCbCr allocates the three planes as one buffer.
		chroma := pw * ph
		hr, vr := maxH/hs[1], maxV/vs[1]
		if hs[1] == hs[2] && vs[1] == vs[2] && hs[0] == maxH && vs[0] == maxV {
			switch hr<<4 | vr {
			case 0x12, 0x21, 0x22, 0x41, 0x42:
				chroma = pw / hr * (ph / vr)
			}
		}
		bufs = append(bufs, pw*ph+2*chroma)
	}
	switch {
	case nComp == 4:
		bufs = append(bufs, 8*hs[3]*mxx*8*vs[3]*myy)
		if img.adobe {
			bufs = append(bufs, pixels)
		}
	case nComp == 3 && img.isRGB(p):
		bufs = append(bufs, pixels)
	}
	if img.progressive {
		for i := range nComp {
			bufs = append(bufs, mxx*myy*hs[i]*vs[i]*64*4)
		}
	}
	return bufs
}

// isRGB reports whether image/jpeg takes an image of three components
// whose frame header is sof for RGB rather than YCbCr (isRGB in
// reader.go).
func (img *jpegImage) isRGB(sof []byte) bool {
	switch {
	case img.jfif:
		return false
	case img.adobe && img.adobeTransform == 0:
		return true
	}
	return sof[6] == 'R' && sof[9] == 'G' && sof[12] == 'B'
}
