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

import "errors"

// ReconstructColor reconstructs the colour channels of the VarDCT frame
// fr, whose LfGlobal and LF groups DecodeLF decoded to lf and whose
// HfGlobal and groups DecodeHF decoded to hf, for the image of headers h
// (Sneyers et al. 2025, Sections 4.2 and 6; FrameDecoder::FinalizeDC in
// libjxl's lib/jxl/dec_frame.cc, DecodeGroupImpl in lib/jxl/dec_group.cc
// and the render pipeline up to its colour stages). It smooths the LF
// image unless the frame header skips it, dequantises the HF
// coefficients of each varblock, adds the lowest frequencies that the LF
// image gives, inverts the transform of each varblock, applies the
// restoration filters that the frame header asks for (Section 7.2), with
// the sigma of the edge-preserving filter of each block from the
// quantisation of its varblock and its sharpness, and converts the
// channels to RGB. The colour channels are not upsampled.
//
// It returns the R, G and B of the frame at the size at which it codes
// its colour channels, Dimensions.Width × Dimensions.Height: linear
// sRGB for an XYB frame, or the linear RGB of the inverse XYB transform
// of the custom transform data, with 1 the white of the intensity target
// of the image; for a YCbCr frame, the RGB of the YCbCr of JPEG, with the
// subsampled channels upsampled; and the channels as coded otherwise.
// Lf is not changed.
//
// It returns an error for a Modular frame, and a FormatError for a
// quantisation table that the frame codes whose weights are not valid,
// which DecodeHF rejects first. What it allocates is bounded by the
// blocks of the frame: about 24 bytes for each pixel of the frame
// rounded up to whole blocks, 12 more while the restoration filters
// apply, the LF image twice, 4 bytes for each block for the sigma of
// the edge-preserving filter, and at most about 3 MB for the
// dequantisation matrices of the transform types it uses and the
// coefficients of its largest varblock.
func ReconstructColor(h *Headers, fr *Frame, lf *LF, hf *HF) ([3]Plane, error) {
	out, err := lf.reconstruct(h, fr, hf)
	if err != nil {
		return out, err
	}
	switch fr.Header.ColorTransform {
	case ColorTransformXYB:
		m := h.Transform.OpsinInverse
		if m == nil {
			m = &defaultOpsinInverse
		}
		xybToLinear(&out, m, h.Metadata.ToneMapping.IntensityTarget)
	case ColorTransformYCbCr:
		ycbcrToRGB(&out)
	}
	return out, nil
}

// reconstruct reconstructs the colour channels of the VarDCT frame fr as
// ReconstructColor does, up to the restoration filters, and returns them
// before the colour transform: X, Y and B, Cb, Y and Cr, or the channels
// as coded. The LF image of a frame that uses an LF frame, which that
// frame filtered, is not smoothed (FrameDecoder::FinalizeDC in libjxl's
// lib/jxl/dec_frame.cc).
func (lf *LF) reconstruct(h *Headers, fr *Frame, hf *HF) ([3]Plane, error) {
	var out [3]Plane
	f := &fr.Header
	if f.Encoding != VarDCT {
		return out, errors.New("jxl: ReconstructColor of a Modular frame")
	}
	d := &fr.Dimensions
	cs := f.ChromaSubsampling

	lfImage := lf.image(fr)
	if f.Flags&(FlagSkipAdaptiveLFSmoothing|FlagUseLFFrame) == 0 && cs.Is444() {
		smoothLF(&lfImage, lf.quant.lfSteps(&lf.lfFactors))
	}

	var px [3]Plane
	for c := range px {
		w, h := int(d.BlocksX>>cs.HShift(c))*8, int(d.BlocksY>>cs.VShift(c))*8
		px[c] = Plane{Width: w, Height: h, Pix: make([]float32, w*h)}
	}
	if err := lf.reconstructGroups(h, fr, hf, &lfImage, &px); err != nil {
		return out, err
	}

	width, height := int(d.Width), int(d.Height)
	for c := range px {
		hs, vs := cs.HShift(c), cs.VShift(c)
		p := crop(px[c], (width+1<<hs-1)>>hs, (height+1<<vs-1)>>vs)
		if hs != 0 {
			p = upsampleChroma(p, true, width)
		}
		if vs != 0 {
			p = upsampleChroma(p, false, height)
		}
		out[c] = p
	}
	var invSigma []float32
	if f.Filter.EPFIterations > 0 {
		invSigma = lf.epfInvSigma(fr)
	}
	restore(&out, &f.Filter, invSigma, int(d.BlocksX))
	return out, nil
}

// crop returns the top left w × h samples of p.
func crop(p Plane, w, h int) Plane {
	out := Plane{Width: w, Height: h, Pix: make([]float32, w*h)}
	for y := range h {
		copy(out.Pix[y*w:(y+1)*w], p.Pix[y*p.Width:y*p.Width+w])
	}
	return out
}

// image returns the LF image of X, Y and B of frame fr, of one sample
// for each block at the chroma subsampling of each, from the LF groups
// of lf.
func (lf *LF) image(fr *Frame) [3]Plane {
	d := &fr.Dimensions
	cs := fr.Header.ChromaSubsampling
	var img [3]Plane
	for c := range img {
		w, h := int(d.BlocksX>>cs.HShift(c)), int(d.BlocksY>>cs.VShift(c))
		img[c] = Plane{Width: w, Height: h, Pix: make([]float32, w*h)}
		for i := range lf.Groups {
			g := &lf.Groups[i]
			src := &g.LF[c]
			x0, y0 := g.X0>>cs.HShift(c), g.Y0>>cs.VShift(c)
			for y := range src.Height {
				copy(img[c].Pix[(y0+y)*w+x0:], src.Pix[y*src.Width:(y+1)*src.Width])
			}
		}
	}
	return img
}

// reconstructGroups writes to px, the colour channels of frame fr at
// their chroma subsampling, rounded up to whole blocks, the pixels of
// each varblock of each group of hf, from its coefficients and the LF
// image lfImage (DecodeGroupImpl in libjxl's lib/jxl/dec_group.cc).
func (lf *LF) reconstructGroups(h *Headers, fr *Frame, hf *HF, lfImage, px *[3]Plane) error {
	d := &fr.Dimensions
	cs := fr.Header.ChromaSubsampling
	gd := int(d.GroupDim)

	// The coefficients and the scratch of the largest varblock.
	largest, need := 1, idctScratch(8, 8)
	for i := range hf.Groups {
		for _, v := range hf.Groups[i].Varblocks {
			bw, bh := v.Type.Blocks()
			largest = max(largest, bw*bh)
			need = max(need, idctScratch(8*bh, 8*bw))
		}
	}
	var coeffs [3][]float32
	for c := range coeffs {
		coeffs[c] = make([]float32, 64*largest)
	}
	scratch := make([]float32, need)

	dq := newDequantizer(h, fr, lf, hf)
	for i := range hf.Groups {
		g := &hf.Groups[i]
		var offsets [3]int
		for _, v := range g.Varblocks {
			bw, bh := v.Type.Blocks()
			size := 64 * bw * bh
			var q [3][]int32
			for c := range q {
				if codes(cs, c, v) {
					q[c] = g.Coeffs[c][offsets[c] : offsets[c]+size]
					offsets[c] += size
				}
			}
			lg := &lf.Groups[v.Y/gd*int(d.LFGroupsX)+v.X/gd]
			tile := (v.Y-lg.Y0)/colorTileBlocks*lg.TilesX + (v.X-lg.X0)/colorTileBlocks
			xRatio, bRatio := lf.cfl.ratios(int32(lg.YToX[tile]), int32(lg.YToB[tile]))
			if err := dq.dequantize(v, q, xRatio, bRatio, &coeffs); err != nil {
				return err
			}
			for c := range q {
				if q[c] == nil {
					continue
				}
				x, y := v.X>>cs.HShift(c), v.Y>>cs.VShift(c)
				l := &lfImage[c]
				lowestFrequencies(v.Type, l.Pix[y*l.Width+x:], l.Width, coeffs[c])
				p := &px[c]
				transformToPixels(v.Type, coeffs[c], p.Pix[8*y*p.Width+8*x:], p.Width, scratch)
			}
		}
	}
	return nil
}
