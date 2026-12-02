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

package jxl

import (
	"fmt"
	"image"
	"io"
	"math/bits"

	"manael.org/x/image/internal/jxlcontainer"
)

// ModularOptions are the options of EncodeModular.
type ModularOptions struct {
	// GroupDim is the size of the groups of the frame, 128, 256, 512 or
	// 1024, or 0 for the size that the encoder chooses: a single group of
	// 128 for an image that it holds, and groups of 256 otherwise.
	GroupDim int
}

// EncodeModular returns a codestream of the headers h and a single
// lossless Modular frame of the samples chans, with the options opts,
// which may be nil for the defaults, and the level, 5 or 10, that the
// codestream needs. The channels are those that DecodeModular
// returns for the frame: the colour channels, one for a greyscale image
// and three otherwise, and then each extra channel, of the size of the
// image divided by 2^DimShift, rounded up. Their shifts are ignored.
//
// The headers are written as h gives them, except Modular16BitBuffers,
// which the encoder sets: to true when every channel has 12 bits or
// fewer, which level 5 needs, and to false otherwise. It returns an
// UnsupportedError for headers that it does not write, XYB, floating-point
// samples or more than 16 bits, a preview, an animation or extensions,
// and for an image beyond the size that level 5 allows, and another
// error for headers that do not survive coding, as a field that is out
// of the range of its coding or not the default that a field which is
// not coded takes, and for channels that do not match the headers or
// samples outside the range of the bit depth or options that it does not
// take.
func EncodeModular(h *Headers, chans []Channel, opts *ModularOptions) ([]byte, int, error) {
	o := encodeOptions{groupShift: -1}
	if opts != nil && opts.GroupDim != 0 {
		switch opts.GroupDim {
		case 128, 256, 512, 1024:
			o.groupShift = bits.Len(uint(opts.GroupDim)) - 8
		default:
			return nil, 0, fmt.Errorf("jxl: groups of %d", opts.GroupDim)
		}
	}
	return encodeModular(h, chans, o)
}

// EncodeImage writes m to w as a JPEG XL file of a single lossless
// Modular frame, which EncodeModular encodes with the options opts, which
// may be nil for the defaults: the bare codestream when it needs no more
// than level 5, and otherwise the codestream in a container with a 'jxll'
// box of level 10, as cjxl writes a file of that level (Sneyers et al.
// 2025, Section 2.4.6). The image is coded in sRGB, the colour space
// that image/color assumes, with its bounds moved to the origin.
//
// m is coded as greyscale when the red, green and blue of every pixel
// are equal, and in RGB otherwise; with an alpha channel only when a
// pixel is not opaque; and in 8 bits when every sample, read in 16 bits,
// is an 8-bit value multiplied by 257, and in 16 bits otherwise, as an
// *image.YCbCr mostly is, whose colours the standard library converts to
// 16 bits. The samples are those of m's pixels, so that a decoder returns
// them as they were:
//
//   - An *image.NRGBA, *image.NRGBA64 or *image.NYCbCrA, or an image of a
//     color.Palette, whose colours are not multiplied by alpha, is coded
//     with an alpha channel that is not associated with the colour
//     channels. The colour of each pixel is coded as the image holds it,
//     that of a fully transparent pixel included; a colour of the palette
//     that is multiplied by alpha is divided by it as
//     color.NRGBA64Model divides it.
//   - Any other image, such as an *image.RGBA or *image.RGBA64, is coded
//     with the colour multiplied by alpha that the RGBA method of its
//     colours returns, and an alpha channel that is associated with the
//     colour channels (Section 4.3.1), so that a fully transparent pixel
//     has the colour 0.
//
// It returns errEmptyImage for an image of no pixels, an UnsupportedError
// for an image beyond the size that level 5 allows or of more samples
// than an int counts the bytes of, which only a 32-bit platform reaches
// within that size, and the errors of EncodeModular and of w.
func EncodeImage(w io.Writer, m image.Image, opts *ModularOptions) error {
	if m == nil {
		return errEmptyImage
	}
	h, chans, err := fromImage(m)
	if err != nil {
		return err
	}
	codestream, level, err := EncodeModular(h, chans, opts)
	if err != nil {
		return err
	}
	if level == 5 {
		_, err = w.Write(codestream)
		return err
	}
	return jxlcontainer.Write(w, codestream, &jxlcontainer.WriteOptions{Level: level})
}
