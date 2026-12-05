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

import "testing"

// toc writes a table of contents without a permutation for sections of
// the given sizes, with its padding.
func (w *bitWriter) toc(sizes ...uint32) {
	w.bool(false)
	w.pad()
	for _, s := range sizes {
		w.u32(tocDist, s)
	}
	w.pad()
}

// encodeFrame returns the frame header f of an image with headers h,
// followed by a table of contents and sections of the given sizes, each
// filled with its index.
func encodeFrame(f *FrameHeader, h *Headers, preview bool, sizes ...uint32) []byte {
	image := h.Size
	if preview {
		image = *h.Metadata.Preview
	}
	var w bitWriter
	w.frameHeader(f, &h.Metadata, image)
	w.toc(sizes...)
	for i, s := range sizes {
		for range s {
			w.u(8, uint64(i&0xff))
		}
	}
	return w.b
}

// A testLayer is a Modular frame of a codestream that layers writes: its
// header, and the samples of each of its channels, one after another,
// coded with predictor 0 so that each residual is a sample.
type testLayer struct {
	f     FrameHeader
	chans [][]int32
}

// layers returns a codestream of the headers h and the frames of ls, each
// of a single section, and the headers that ParseHeaders reads of it.
func layers(tb testing.TB, h *Headers, ls ...testLayer) ([]byte, *Headers) {
	tb.Helper()
	return patchedLayers(tb, h, nil, ls...)
}

// patchedLayers returns what layers returns, but with the values of a
// patch dictionary, which patchStream writes, at the start of LfGlobal of
// each frame i for which patches[i] is not nil.
func patchedLayers(tb testing.TB, h *Headers, patches [][]uint32, ls ...testLayer) ([]byte, *Headers) {
	tb.Helper()
	in := encodeHeaders(h)
	parsed, err := ParseHeaders(in, 5)
	if err != nil {
		tb.Fatal(err)
	}
	for i, l := range ls {
		var res []residual
		for _, c := range l.chans {
			res = append(res, residuals(0, c...)...)
		}
		// LZ77 distances count rows of the widest channel, that of the
		// frame.
		var sec bitWriter
		if i < len(patches) && patches[i] != nil {
			sec.patchStream(patches[i])
		}
		sec.bool(true)  // default LF dequantisation factors
		sec.bool(false) // no global tree
		sec.modularStream(tb, nil, []testNode{leaf(predictorZero)}, res, l.f.Width)
		sec.pad()
		var w bitWriter
		w.frameHeader(&l.f, &parsed.Metadata, parsed.Size)
		w.toc(uint32(len(sec.b)))
		in = append(append(in, w.b...), sec.b...)
	}
	return in, parsed
}

// ycbcrFrame returns a codestream of the headers h and of a Modular frame
// in YCbCr of chroma subsampling cs, of one section, whose stream has the
// transforms ts and codes the samples of chans, those of each channel
// after the transforms one after another, coded with predictor 0 so that
// each residual is a sample, and the headers that ParseHeaders reads of
// it.
func ycbcrFrame(tb testing.TB, h *Headers, cs ChromaSubsampling, ts []transform, chans [][]int32) ([]byte, *Headers) {
	tb.Helper()
	in := encodeHeaders(h)
	parsed, err := ParseHeaders(in, 5)
	if err != nil {
		tb.Fatal(err)
	}
	f := plainFrame(parsed)
	f.ColorTransform, f.ChromaSubsampling = ColorTransformYCbCr, cs
	var res []residual
	for _, c := range chans {
		res = append(res, residuals(0, c...)...)
	}
	var sec bitWriter
	sec.bool(true)  // default LF dequantisation factors
	sec.bool(false) // no global tree
	sec.transformedStream(tb, nil, ts, []testNode{leaf(predictorZero)}, res, f.Width)
	sec.pad()
	var w bitWriter
	w.frameHeader(&f, &parsed.Metadata, parsed.Size)
	w.toc(uint32(len(sec.b)))
	return append(append(in, w.b...), sec.b...), parsed
}
