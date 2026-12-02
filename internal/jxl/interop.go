//go:build interop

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

import "slices"

// EncodeVarDCT returns a bare codestream of an 8-bit sRGB image whose
// linear R, G and B, with 1 the white of an intensity target of 255, are
// rgb, of the same size each, coded as one XYB VarDCT frame by the VarDCT
// encoder with the global scale, the LF quantisation and the quantisation
// of every varblock given, so that internal/interop can check the frame
// against the reference decoder before an entry point of the package
// writes it. It is built only with the interop build tag.
func EncodeVarDCT(rgb *[3]Plane, globalScale, quantLF uint32, quant int32) ([]byte, error) {
	var xyb [3]Plane
	for c := range xyb {
		xyb[c] = Plane{Width: rgb[c].Width, Height: rgb[c].Height, Pix: slices.Clone(rgb[c].Pix)}
	}
	linearToXYB(&xyb, 255)
	m := ImageMetadata{
		Orientation:         1,
		BitDepth:            BitDepth{BitsPerSample: 8},
		Modular16BitBuffers: true,
		XYBEncoded:          true,
		Color:               defaultColorEncoding,
		ToneMapping:         defaultToneMapping,
	}
	size := Dimensions{Width: uint32(rgb[0].Width), Height: uint32(rgb[0].Height)}
	var w bitWriter
	w.u(8, uint64(signature[0]))
	w.u(8, uint64(signature[1]))
	w.size(size)
	w.metadata(m)
	w.transform(CustomTransformData{}, true)
	w.pad()
	q := quantizer{globalScale: globalScale, quantLF: quantLF}
	if err := writeVarDCTFrame(&w, &m, size, &xyb, q, quant); err != nil {
		return nil, err
	}
	return w.b, nil
}
