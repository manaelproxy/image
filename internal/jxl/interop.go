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
//
// A frame with patches, of the flag FlagPatches and of a single group,
// draws Patches, which LfGlobal codes first. A frame with splines, of
// the flag FlagSplines and of a single group, draws Splines, which
// LfGlobal codes after the patches, with the quantisation adjustment
// SplineQuant.
type Layer struct {
	Header      FrameHeader
	Channels    []Channel
	Patches     []Patch
	Splines     []Spline
	SplineQuant int32
}

// A Spline is a curve that a Layer draws onto the colour channels
// (Sneyers et al. 2025, Section 7.1.1). Points are its control points,
// the first the starting point, in pixels of the frame at the size at
// which it is coded. Color and Sigma are the quantised DCT-32
// coefficients of its colour, X, Y and B, and of its thickness. It is
// built only with the interop build tag, and the encoder of images does
// not detect curves to write one.
type Spline struct {
	Points [][2]int32
	Color  [3][32]int32
	Sigma  [32]int32
}

// A Patch is a rectangle of a reference slot that a Layer copies at each
// of Positions: the slot, and the corner, width and height of the
// rectangle in the frame that the slot holds. It is built only with the
// interop build tag.
type Patch struct {
	Slot                  uint32
	X0, Y0, Width, Height uint32
	Positions             []PatchPosition
}

// A PatchPosition is the top left corner of a patch in the frame, and
// how it is blended onto the colour channels and onto each extra
// channel, in that order. It is built only with the interop build tag.
type PatchPosition struct {
	X, Y      uint32
	Blendings []PatchBlending
}

// A PatchBlending is how a patch is blended onto a channel: Mode, one of
// the values of libjxl's PatchBlendMode, from 0 for none to 7 for an
// alpha-weighted add below, the extra channel that is its alpha, and
// whether the alpha, or the factor of a product, is clamped. It is built
// only with the interop build tag.
type PatchBlending struct {
	Mode         uint8
	AlphaChannel uint32
	Clamp        bool
}

// writePatches writes ps as the patch dictionary of a frame of an image
// of numExtra extra channels, as readPatches reads it. The alpha channel
// of a mode that uses one is written only for several extra channels,
// and the clamp only for a mode that uses it.
func writePatches(ps []Patch, numExtra int) (*bitWriter, error) {
	d := &patchDictionary{stride: numExtra + 1}
	for _, p := range ps {
		if len(p.Positions) == 0 || p.Width == 0 || p.Height == 0 {
			return nil, fmt.Errorf("jxl: empty patch")
		}
		src := len(d.sources)
		d.sources = append(d.sources, patchSource{slot: p.Slot, x0: p.X0, y0: p.Y0, width: p.Width, height: p.Height})
		for _, pos := range p.Positions {
			if len(pos.Blendings) != numExtra+1 {
				return nil, fmt.Errorf("jxl: %d blendings of a patch of an image of %d extra channels", len(pos.Blendings), numExtra)
			}
			d.positions = append(d.positions, patchPosition{x: pos.X, y: pos.Y, source: src})
			for _, b := range pos.Blendings {
				d.blendings = append(d.blendings, patchBlending{mode: patchMode(b.Mode), alpha: b.AlphaChannel, clamp: b.Clamp})
			}
		}
	}
	return writePatchDictionary(d, numExtra)
}

// writeSplines writes ss as the splines of a frame, with the quantisation
// adjustment quant, as readSplines reads them. The first control point of
// the first curve is unsigned. The control points after a starting point
// are the double deltas of the rounded points.
func writeSplines(ss []Spline, quant int32) (*bitWriter, error) {
	if len(ss) == 0 {
		return nil, fmt.Errorf("jxl: no splines")
	}
	var syms []entropySymbol
	add := func(ctx int, v uint32) {
		syms = append(syms, entropySymbol{ctx: uint32(ctx), value: v})
	}
	add(splineCountContext, uint32(len(ss)-1))
	var lastX, lastY int32
	for i, s := range ss {
		if len(s.Points) == 0 {
			return nil, fmt.Errorf("jxl: spline with no control point")
		}
		x, y := s.Points[0][0], s.Points[0][1]
		if i == 0 {
			if x < 0 || y < 0 {
				return nil, fmt.Errorf("jxl: negative starting point of the first spline")
			}
			add(splineStartContext, uint32(x))
			add(splineStartContext, uint32(y))
		} else {
			add(splineStartContext, packSigned(x-lastX))
			add(splineStartContext, packSigned(y-lastY))
		}
		lastX, lastY = x, y
	}
	add(splineQuantContext, packSigned(quant))
	for _, s := range ss {
		add(splinePointsContext, uint32(len(s.Points)-1))
		px, py := s.Points[0][0], s.Points[0][1]
		var pdx, pdy int32
		for _, p := range s.Points[1:] {
			ndx, ndy := p[0]-px, p[1]-py
			add(splineDeltaContext, packSigned(ndx-pdx))
			add(splineDeltaContext, packSigned(ndy-pdy))
			pdx, pdy = ndx, ndy
			px, py = p[0], p[1]
		}
		for c := range s.Color {
			for i := range s.Color[c] {
				add(splineDCTContext, packSigned(s.Color[c][i]))
			}
		}
		for i := range s.Sigma {
			add(splineDCTContext, packSigned(s.Sigma[i]))
		}
	}
	var w bitWriter
	if err := writeEntropyStream(&w, numSplineContexts, syms, entropyOptions{}); err != nil {
		return nil, err
	}
	return &w, nil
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
// have samples outside the range of their bit depth, for a frame of
// several groups whose first channel, Cb subsampled, fits in a group,
// which a decoder would take from LfGlobal, and for patches in a frame of
// several groups or that have no position, and for splines in a frame of
// several groups or that have no control point. It is built only with the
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
		patches := layers[i].Patches
		curves := layers[i].Splines
		flags := uint64(0)
		if patches != nil {
			flags |= FlagPatches
		}
		if curves != nil {
			flags |= FlagSplines
		}
		if f.Encoding != Modular || f.ColorTransform == ColorTransformXYB || f.Upsampling != 1 || f.Flags != flags {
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
		if patches != nil {
			// A frame of several groups codes its dictionary in the same
			// place, and the still-image encoder does. EncodeLayers keeps
			// the streams it was written to produce, which have none.
			if d.NumGroups() != 1 {
				return nil, 0, fmt.Errorf("jxl: patches in a frame of several groups")
			}
			if opts.patches, err = writePatches(patches, len(m.ExtraChannels)); err != nil {
				return nil, 0, err
			}
		}
		if curves != nil {
			if d.NumGroups() != 1 {
				return nil, 0, fmt.Errorf("jxl: splines in a frame of several groups")
			}
			if opts.splines, err = writeSplines(curves, layers[i].SplineQuant); err != nil {
				return nil, 0, err
			}
		}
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
