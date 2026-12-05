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

package jxl

import (
	"fmt"
	"io"
	"reflect"
	"slices"

	"manael.org/x/image/internal/jpegdata"
)

// EncodeVarDCT returns a bare codestream of an 8-bit sRGB image whose
// linear R, G and B, with 1 the white of an intensity target of 255, are
// rgb, of the same size each, coded as one XYB VarDCT frame by the VarDCT
// encoder with the global scale, the LF quantisation and the quantisation
// of every varblock given, so that internal/interop can check the frame
// against the reference decoder before an entry point of the package
// writes it. It is built only with the interop build tag.
func EncodeVarDCT(rgb *[3]Plane, globalScale, quantLF uint32, quant int32) ([]byte, error) {
	var lin [3]Plane
	for c := range lin {
		lin[c] = Plane{Width: rgb[c].Width, Height: rgb[c].Height, Pix: slices.Clone(rgb[c].Pix)}
	}
	h := &Headers{
		Size: Dimensions{Width: uint32(rgb[0].Width), Height: uint32(rgb[0].Height)},
		Metadata: ImageMetadata{
			Orientation:         1,
			BitDepth:            BitDepth{BitsPerSample: 8},
			Modular16BitBuffers: true,
			XYBEncoded:          true,
			Color:               defaultColorEncoding,
			ToneMapping:         defaultToneMapping,
		},
	}
	return encodeXYBImage(h, &lin, nil, quantizer{globalScale: globalScale, quantLF: quantLF}, quant)
}

// RecompressJPEGDefaultCorrelation writes to w what RecompressJPEG writes
// of j, but with the default colour correlation in LfGlobal in place of
// the one written out, so that internal/interop can check against the
// reference decoder a VarDCT frame without XYB that predicts B from Y by
// default. It is built only with the interop build tag.
func RecompressJPEGDefaultCorrelation(w io.Writer, j *jpegdata.JPEG) error {
	return recompressJPEG(w, j, true)
}

// A Layer is a frame of a codestream that EncodeLayers writes: its header
// and its channels, as DecodeModular returns them, the colour channels
// and then each extra channel, of the size of the frame divided by
// 2^DimShift, rounded up. The colour channels of a frame in YCbCr are
// Cb, Y and Cr, three of them in a greyscale image too, each of the size
// of the frame divided by its chroma subsampling, rounded up.
type Layer struct {
	Header   FrameHeader
	Channels []Channel
}

// EncodeLayers returns a codestream of the headers h and of a lossless
// Modular frame for each of layers, of its header and channels, coded as
// EncodeModular codes the channels of its frame, so that internal/interop
// can check how the reference decoder composites frames before an entry
// point of the package writes them. The headers may describe an
// animation, whose frames have the durations of their headers, and the
// frames may be in YCbCr, at any chroma subsampling, whose subsampled
// channels are coded without an RCT, which needs channels of the same
// size. It returns the errors of EncodeModular for the other headers,
// and an error for a frame header that does not survive coding, for an
// XYB or upsampled frame, for channels that do not match the frame or
// have samples outside the range of their bit depth, and for a frame of
// several groups whose first channel, Cb subsampled, fits in a group,
// which a decoder would take from LfGlobal. It is built only with the
// interop build tag.
func EncodeLayers(h *Headers, layers []Layer) ([]byte, int, error) {
	out, parsed, level, err := encodeModularHeaders(h, true)
	if err != nil {
		return nil, 0, err
	}
	m := &parsed.Metadata
	for i := range layers {
		f := &layers[i].Header
		chans := layers[i].Channels
		if f.Encoding != Modular || f.ColorTransform == ColorTransformXYB || f.Upsampling != 1 || f.Flags != 0 {
			return nil, 0, fmt.Errorf("jxl: frame %d is not a plain Modular frame", i)
		}
		numColor := numColorChannels(m)
		if f.ColorTransform == ColorTransformYCbCr {
			numColor = 3
		}
		if len(chans) != numColor+len(m.ExtraChannels) {
			return nil, 0, fmt.Errorf("jxl: %d channels for frame %d of an image of %d", len(chans), i, numColor+len(m.ExtraChannels))
		}
		d := f.dimensions()
		shapes := make([]Channel, len(chans))
		for c, ch := range chans {
			bd, hs, vs := m.BitDepth, uint32(0), uint32(0)
			if c >= numColor {
				e := &m.ExtraChannels[c-numColor]
				bd, hs, vs = e.BitDepth, e.DimShift, e.DimShift
				if f.ExtraChannelUpsampling[c-numColor] != 1<<hs {
					return nil, 0, fmt.Errorf("jxl: frame %d upsamples extra channel %d", i, c-numColor)
				}
			} else if f.ColorTransform == ColorTransformYCbCr {
				hs, vs = uint32(f.ChromaSubsampling.HShift(c)), uint32(f.ChromaSubsampling.VShift(c))
			}
			w := int(divCeil(uint64(d.Width), 1<<hs))
			ht := int(divCeil(uint64(d.Height), 1<<vs))
			if ch.Width != w || ch.Height != ht || len(ch.Pix) != w*ht {
				return nil, 0, fmt.Errorf("jxl: channel %d of frame %d of %d×%d, want %d×%d", c, i, ch.Width, ch.Height, w, ht)
			}
			top := int32(1)<<bd.BitsPerSample - 1
			if slices.ContainsFunc(ch.Pix, func(v int32) bool { return v < 0 || v > top }) {
				return nil, 0, fmt.Errorf("jxl: channel %d of frame %d outside the %d-bit range", c, i, bd.BitsPerSample)
			}
			shapes[c] = Channel{Width: w, Height: ht, HShift: int(hs), VShift: int(vs), Pix: ch.Pix}
		}
		// The encoder codes every channel of a frame of several groups in
		// the groups, which a decoder takes from the first channel larger
		// than a group, and the others in LfGlobal.
		if gd := int(d.GroupDim); d.NumGroups() > 1 && shapes[0].Width <= gd && shapes[0].Height <= gd {
			return nil, 0, fmt.Errorf("jxl: frame %d of several groups whose first channel fits in a group", i)
		}
		start := len(out)
		opts := encodeOptions{groupShift: -1, noRCT: !f.ChromaSubsampling.Is444()}
		if out, err = appendModularFrame(out, parsed, f, shapes, opts); err != nil {
			return nil, 0, err
		}
		back, err := ParseFrame(out, start, parsed, level)
		if err != nil {
			return nil, 0, fmt.Errorf("jxl: frame %d that cannot be encoded: %w", i, err)
		}
		if !reflect.DeepEqual(back.Header, *f) {
			return nil, 0, fmt.Errorf("jxl: frame %d whose header does not survive coding", i)
		}
	}
	return out, level, nil
}

// LayerHeader returns the header of the frame that EncodeModular writes
// of an image of headers h, which EncodeLayers writes as given: a
// RegularFrame that replaces the canvas and is the last, without
// filters. It is built only with the interop build tag.
func LayerHeader(h *Headers) FrameHeader {
	f := losslessFrameHeader(&h.Metadata, h.Size, chooseGroupShift(h.Size))
	// The frame does not code the adjustments of quantisation of an XYB
	// VarDCT frame, which take their defaults.
	f.XQMScale, f.BQMScale = 2, 2
	return f
}
