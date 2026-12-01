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

package av1

import "testing"

// TestQuantizerMatrixDerivation checks every matrix of Quantizer_Matrix
// that is not one of the three fundamental matrices, 32x32, 32x16 and
// 16x32, against the derivation process of Section 9.5.2, which
// subsamples it from them, so that a value copied wrongly from the
// specification into those matrices shows.
func TestQuantizerMatrixDerivation(t *testing.T) {
	for level := range quantizerMatrix {
		for planeType := range 2 {
			m := &quantizerMatrix[level][planeType]
			for txSz := range txSizes {
				w, h := int(txWidth[txSz]), int(txHeight[txSz])
				if w > 32 || h > 32 {
					continue
				}
				// The fundamental matrix of the same orientation.
				fW, fH := 32, 32
				switch {
				case w > h:
					fH = 16
				case w < h:
					fW = 16
				}
				fund := m[qmOffset[qmSize(t, fW, fH)]:]
				ratioW, ratioH := fW/w, fH/h
				phaseW, phaseH := (ratioW+1)/2-1, (ratioH+1)/2-1
				got := m[qmOffset[txSz]:]
				for i := range h {
					for j := range w {
						want := fund[(ratioH*i+phaseH)*fW+ratioW*j+phaseW]
						if got[i*w+j] != want {
							t.Errorf("level %d, plane type %d, %dx%d: [%d][%d] is %d, the derivation gives %d", level, planeType, w, h, i, j, got[i*w+j], want)
						}
					}
				}
			}
		}
	}
}
