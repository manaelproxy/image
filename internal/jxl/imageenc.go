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
	"errors"
	"image"
	"image/color"
	"io"
	"math"

	"manael.org/x/image/internal/jxlcontainer"
)

// errEmptyImage is returned for an image of no pixels.
var errEmptyImage = errors.New("jxl: empty image")

// maxImageSamples bounds the samples of an image that EncodeImage
// converts, four for each pixel, so that their bytes, 4 for each, can be
// counted in an int. Only a 32-bit platform reaches it within the limits
// of level 5.
const maxImageSamples = math.MaxInt / 4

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

// fromImage returns the headers and the channels of m that
// EncodeImage encodes.
func fromImage(m image.Image) (*Headers, []Channel, error) {
	b := m.Bounds()
	if b.Empty() {
		return nil, nil, errEmptyImage
	}
	width, height := b.Dx(), b.Dy()
	if w, h := uint64(width), uint64(height); w > level5.maxDimension || h > level5.maxDimension || w*h > level5.maxPixels {
		return nil, nil, errBeyondLevel5
	}
	if 4*uint64(width)*uint64(height) > maxImageSamples {
		return nil, nil, UnsupportedError("image too large for the address space")
	}
	s := readSamples(m)
	n := width * height
	opaque, gray, deep := true, true, false
	for i := range n {
		r, g, bl, a := s.pix[0][i], s.pix[1][i], s.pix[2][i], s.pix[3][i]
		opaque = opaque && a == 0xffff
		gray = gray && r == g && g == bl
		deep = deep || r%0x101 != 0 || g%0x101 != 0 || bl%0x101 != 0 || a%0x101 != 0
	}

	h := &Headers{
		Size: Dimensions{Width: uint32(width), Height: uint32(height)},
		Metadata: ImageMetadata{
			Orientation: 1,
			BitDepth:    BitDepth{BitsPerSample: 8},
			Color:       defaultColorEncoding,
			ToneMapping: defaultToneMapping,
		},
	}
	md := &h.Metadata
	if deep {
		md.BitDepth.BitsPerSample = 16
	}
	pix := [][]int32{s.pix[0], s.pix[1], s.pix[2]}
	if gray {
		md.Color.ColorSpace = Gray
		pix = pix[:1]
	}
	if !opaque {
		e := defaultExtraChannelInfo
		e.BitDepth = md.BitDepth
		e.AlphaAssociated = !s.straight
		md.ExtraChannels = []ExtraChannelInfo{e}
		pix = append(pix, s.pix[3])
	}
	chans := make([]Channel, len(pix))
	for i, p := range pix {
		if !deep {
			for j, v := range p {
				p[j] = v / 0x101
			}
		}
		chans[i] = Channel{Width: width, Height: height, Pix: p}
	}
	return h, chans, nil
}

// samples are the red, green, blue and alpha of the pixels of an image,
// in 16 bits, row by row from its top left corner.
type samples struct {
	pix [4][]int32
	// straight reports whether the colour is not multiplied by alpha.
	straight bool
}

// readSamples returns the samples of m, whose bounds are not empty, as
// EncodeImage codes them.
func readSamples(m image.Image) *samples {
	b := m.Bounds()
	width, n := b.Dx(), b.Dx()*b.Dy()
	all := make([]int32, 4*n)
	s := &samples{straight: straightAlpha(m.ColorModel())}
	for i := range s.pix {
		s.pix[i] = all[i*n : (i+1)*n : (i+1)*n]
	}
	r, g, bl, a := s.pix[0], s.pix[1], s.pix[2], s.pix[3]
	switch m := m.(type) {
	case *image.Gray:
		for y := range b.Dy() {
			row := m.Pix[m.PixOffset(b.Min.X, b.Min.Y+y):][:width]
			for x, v := range row {
				i := y*width + x
				r[i], g[i], bl[i], a[i] = int32(v)*0x101, int32(v)*0x101, int32(v)*0x101, 0xffff
			}
		}
	case *image.Gray16:
		for y := range b.Dy() {
			row := m.Pix[m.PixOffset(b.Min.X, b.Min.Y+y):][:2*width]
			for x := range width {
				i, v := y*width+x, int32(row[2*x])<<8|int32(row[2*x+1])
				r[i], g[i], bl[i], a[i] = v, v, v, 0xffff
			}
		}
	case *image.NRGBA:
		eightBitRows(s, m.Pix, m.Stride, m.PixOffset(b.Min.X, b.Min.Y), width)
	case *image.RGBA:
		eightBitRows(s, m.Pix, m.Stride, m.PixOffset(b.Min.X, b.Min.Y), width)
	case *image.NRGBA64:
		sixteenBitRows(s, m.Pix, m.Stride, m.PixOffset(b.Min.X, b.Min.Y), width)
	case *image.RGBA64:
		sixteenBitRows(s, m.Pix, m.Stride, m.PixOffset(b.Min.X, b.Min.Y), width)
	default:
		i := 0
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				var cr, cg, cb, ca uint32
				if s.straight {
					cr, cg, cb, ca = straightRGBA(m.At(x, y))
				} else {
					cr, cg, cb, ca = m.At(x, y).RGBA()
				}
				r[i], g[i], bl[i], a[i] = int32(cr), int32(cg), int32(cb), int32(ca)
				i++
			}
		}
	}
	return s
}

// eightBitRows reads into s the rows of 8-bit red, green, blue and alpha
// of pix, of the given stride, from offset on, each of width pixels.
func eightBitRows(s *samples, pix []uint8, stride, offset, width int) {
	r, g, b, a := s.pix[0], s.pix[1], s.pix[2], s.pix[3]
	for i := 0; i < len(r); i += width {
		row := pix[offset:][:4*width]
		for x := range width {
			p := row[4*x : 4*x+4 : 4*x+4]
			r[i+x], g[i+x], b[i+x], a[i+x] = int32(p[0])*0x101, int32(p[1])*0x101, int32(p[2])*0x101, int32(p[3])*0x101
		}
		offset += stride
	}
}

// sixteenBitRows reads into s the rows of 16-bit big-endian red, green,
// blue and alpha of pix, of the given stride, from offset on, each of
// width pixels.
func sixteenBitRows(s *samples, pix []uint8, stride, offset, width int) {
	r, g, b, a := s.pix[0], s.pix[1], s.pix[2], s.pix[3]
	for i := 0; i < len(r); i += width {
		row := pix[offset:][:8*width]
		for x := range width {
			p := row[8*x : 8*x+8 : 8*x+8]
			r[i+x] = int32(p[0])<<8 | int32(p[1])
			g[i+x] = int32(p[2])<<8 | int32(p[3])
			b[i+x] = int32(p[4])<<8 | int32(p[5])
			a[i+x] = int32(p[6])<<8 | int32(p[7])
		}
		offset += stride
	}
}

// straightAlpha reports whether the colours of an image of colour model
// cm are not multiplied by alpha: those of the models of image.NRGBA,
// image.NRGBA64 and image.NYCbCrA, and of a palette, whose colours are
// read one by one by straightRGBA.
func straightAlpha(cm color.Model) bool {
	switch cm {
	case color.NRGBAModel, color.NRGBA64Model, color.NYCbCrAModel:
		return true
	}
	_, ok := cm.(color.Palette)
	return ok
}

// straightRGBA returns the red, green, blue and alpha of c, in 16 bits,
// with the colour not multiplied by alpha: as c holds them if it is a
// color.NRGBA, color.NRGBA64 or color.NYCbCrA, and as color.NRGBA64Model
// converts it otherwise.
func straightRGBA(c color.Color) (r, g, b, a uint32) {
	switch c := c.(type) {
	case color.NRGBA:
		return uint32(c.R) * 0x101, uint32(c.G) * 0x101, uint32(c.B) * 0x101, uint32(c.A) * 0x101
	case color.NRGBA64:
		return uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
	case color.NYCbCrA:
		r, g, b, _ = c.YCbCr.RGBA()
		return r, g, b, uint32(c.A) * 0x101
	}
	n := color.NRGBA64Model.Convert(c).(color.NRGBA64)
	return uint32(n.R), uint32(n.G), uint32(n.B), uint32(n.A)
}
