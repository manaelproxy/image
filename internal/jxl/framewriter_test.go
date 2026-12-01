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
