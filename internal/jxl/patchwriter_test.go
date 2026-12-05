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

// A testPatch is a rectangle of a reference slot that patchValues writes,
// drawn at each position of at, the first absolute and the others coded
// as offsets from the one before, each blended onto every channel as
// blendings says, colour first.
type testPatch struct {
	slot, x0, y0, w, h uint32
	at                 [][2]int32
	blendings          []patchBlending
}

// patchValues returns the values of the patch dictionary of patches ps,
// of an image of numExtra extra channels, in the order in which
// readPatches reads them.
func patchValues(numExtra int, ps ...testPatch) []uint32 {
	v := []uint32{uint32(len(ps))}
	for _, p := range ps {
		v = append(v, p.slot, p.x0, p.y0, p.w-1, p.h-1, uint32(len(p.at)-1))
		for i, at := range p.at {
			if i == 0 {
				v = append(v, uint32(at[0]), uint32(at[1]))
			} else {
				v = append(v, packSigned(at[0]-p.at[i-1][0]), packSigned(at[1]-p.at[i-1][1]))
			}
			for _, b := range p.blendings {
				v = append(v, uint32(b.mode))
				if b.mode.usesAlpha() && numExtra > 1 {
					v = append(v, b.alpha)
				}
				if b.mode.usesClamp() {
					c := uint32(0)
					if b.clamp {
						c = 1
					}
					v = append(v, c)
				}
			}
		}
	}
	return v
}

// patchStream writes values as the stream of a patch dictionary, in a
// prefix code of one cluster whose configuration codes values from 16 in
// raw bits, so that a value of 32 bits takes a token below 256.
func (w *bitWriter) patchStream(values []uint32) {
	c := &testCode{
		contextMap: make([]uint8, numPatchContexts),
		prefix:     true,
		configs:    []hybridUint{{splitExponent: 4}},
	}
	w.entropyCode(c)
	syms := make([]testSymbol, len(values))
	for i, v := range values {
		syms[i].value = v
	}
	w.symbols(c, syms)
}
