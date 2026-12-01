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

import (
	"fmt"
	"image"
	"math/rand/v2"
	"testing"

	"manael.org/x/image/internal/imagetest"
)

// qmSize returns the transform size of w by h samples of 32 or fewer on
// a side.
func qmSize(t *testing.T, w, h int) txSize {
	t.Helper()
	for txSz := range txSizes {
		if int(txWidth[txSz]) == w && int(txHeight[txSz]) == h {
			return txSz
		}
	}
	t.Fatalf("no transform size of %d by %d", w, h)
	return 0
}

// TestQMOffset checks that Qm_Offset lays the matrices of the transform
// sizes up to 32 samples on a side end to end, in QM_TOTAL_SIZE values,
// and gives a size larger than 32 on a side the matrix of the size that
// Min( 32, w ) by Min( 32, h ) are.
func TestQMOffset(t *testing.T) {
	end := 0
	for txSz := range txSizes {
		w, h := int(txWidth[txSz]), int(txHeight[txSz])
		if w > 32 || h > 32 {
			if got, want := qmOffset[txSz], qmOffset[qmSize(t, min(w, 32), min(h, 32))]; got != want {
				t.Errorf("Qm_Offset of %dx%d is %d, want that of %dx%d, %d", w, h, got, min(w, 32), min(h, 32), want)
			}
			continue
		}
		// Every other size begins where one ends, or at 0.
		start := int(qmOffset[txSz])
		found := start == 0
		for other := range txSizes {
			ow, oh := int(txWidth[other]), int(txHeight[other])
			if ow <= 32 && oh <= 32 && int(qmOffset[other])+ow*oh == start {
				found = true
			}
		}
		if !found {
			t.Errorf("Qm_Offset of %dx%d, %d, is not where another size ends", w, h, start)
		}
		end = max(end, start+w*h)
	}
	if end != qmTotalSize {
		t.Errorf("the matrices end at %d, want QM_TOTAL_SIZE, %d", end, qmTotalSize)
	}
}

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

// TestQMatrix checks when qmatrix gives a matrix, and that it gives the
// values that step 1 of the reconstruct process of Section 7.12.3 reads
// from Quantizer_Matrix for the level of the plane and the segment.
func TestQMatrix(t *testing.T) {
	h := &FrameHeader{}
	h.Quantization.UsingQMatrix = true
	h.SegQMLevel = [3][maxSegments]uint8{{0, 3, 15}, {7, 15, 1}, {14, 2, 15}}
	for _, tc := range []struct {
		name          string
		using         bool
		plane, seg    int
		txSz          txSize
		typ           txType
		level         int
		planeType     int
		noMatrixWants bool
	}{
		{name: "luma", using: true, plane: 0, seg: 0, txSz: tx8x16, typ: dctDCT, level: 0, planeType: 0},
		{name: "luma-segment", using: true, plane: 0, seg: 1, txSz: tx4x4, typ: flipADSTADST, level: 3, planeType: 0},
		{name: "u", using: true, plane: 1, seg: 0, txSz: tx32x8, typ: adstADST, level: 7, planeType: 1},
		{name: "v", using: true, plane: 2, seg: 0, txSz: tx16x16, typ: dctADST, level: 14, planeType: 1},
		{name: "v-segment", using: true, plane: 2, seg: 1, txSz: tx64x64, typ: dctDCT, level: 2, planeType: 1},
		{name: "64x16", using: true, plane: 1, seg: 2, txSz: tx64x16, typ: dctDCT, level: 1, planeType: 1},
		{name: "level-15", using: true, plane: 0, seg: 2, txSz: tx8x8, typ: dctDCT, noMatrixWants: true},
		{name: "idtx", using: true, plane: 0, seg: 0, txSz: tx8x8, typ: idtx, noMatrixWants: true},
		{name: "v-dct", using: true, plane: 0, seg: 0, txSz: tx8x8, typ: vDCT, noMatrixWants: true},
		{name: "h-flipadst", using: true, plane: 1, seg: 0, txSz: tx16x4, typ: hFlipADST, noMatrixWants: true},
		{name: "not-using", using: false, plane: 0, seg: 0, txSz: tx8x8, typ: dctDCT, noMatrixWants: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.Quantization.UsingQMatrix = tc.using
			got := qmatrix(h, tc.plane, tc.seg, tc.txSz, tc.typ)
			if tc.noMatrixWants {
				if got != nil {
					t.Fatalf("a matrix of %d values, want none", len(got))
				}
				return
			}
			tw, th := min(int(txWidth[tc.txSz]), 32), min(int(txHeight[tc.txSz]), 32)
			if len(got) != tw*th {
				t.Fatalf("%d values, want %d", len(got), tw*th)
			}
			for i := range th {
				for j := range tw {
					if want := quantizerMatrix[tc.level][tc.planeType][int(qmOffset[tc.txSz])+i*tw+j]; got[i*tw+j] != want {
						t.Fatalf("[%d][%d] is %d, want %d", i, j, got[i*tw+j], want)
					}
				}
			}
		})
	}
}

// TestDequantizeQMatrix checks dequantize with a quantizer matrix
// against the steps of Section 7.12.3 written out for each coefficient,
// for every transform size, at the edges of the range that Dequant clips
// to and of the 24 bits that it keeps of the product, and that a matrix
// of 32, which Round2( q * 32, 5 ) leaves q with, gives what no matrix
// gives.
func TestDequantizeQMatrix(t *testing.T) {
	r := rand.New(rand.NewPCG(18, 9))
	var quant, got, flat [1024]int32
	var qm, ones [1024]uint8
	for i := range ones {
		ones[i] = 32
	}
	for txSz := range txSizes {
		tw, th := min(int(txWidth[txSz]), 32), min(int(txHeight[txSz]), 32)
		n := tw * th
		for _, bitDepth := range []int{8, 10, 12} {
			for _, qindex := range []int{1, 60, 255} {
				dc, ac := planeQuantizers(&QuantizationParams{}, qindex, bitDepth)
				for i := range n {
					quant[i] = r.Int32N(1<<21) - 1<<20
					if i%7 == 0 {
						quant[i] = r.Int32N(9) - 4
					}
					qm[i] = uint8(r.IntN(256))
				}
				dequantize(got[:], quant[:], txSz, dc[0], ac[0], qm[:n], bitDepth)
				for i := range th {
					for j := range tw {
						q := int64(ac[0])
						if i == 0 && j == 0 {
							q = int64(dc[0])
						}
						q2 := (q*int64(qm[i*tw+j]) + 1<<4) >> 5
						dq := int64(quant[i*tw+j]) * q2
						sign := int64(1)
						if dq < 0 {
							sign = -1
						}
						dq2 := sign * (sign * dq & 0xFFFFFF) / dqDenom(txSz)
						lim := int64(1) << (7 + bitDepth)
						want := min(max(dq2, -lim), lim-1)
						if int64(got[i*tw+j]) != want {
							t.Fatalf("size %d, BitDepth %d, qindex %d: Dequant[%d][%d] of %d with %d is %d, want %d",
								txSz, bitDepth, qindex, i, j, quant[i*tw+j], qm[i*tw+j], got[i*tw+j], want)
						}
					}
				}
				dequantize(got[:], quant[:], txSz, dc[0], ac[0], ones[:n], bitDepth)
				dequantize(flat[:], quant[:], txSz, dc[0], ac[0], nil, bitDepth)
				if got != flat {
					t.Fatalf("size %d, BitDepth %d, qindex %d: a matrix of 32 changes Dequant", txSz, bitDepth, qindex)
				}
			}
		}
	}
}

// TestQMatrixUse checks that frames with using_qmatrix, at each level
// for luma and another for chroma, decode to the encoder's
// reconstruction and dequantize transform blocks with the matrices, and
// that a lossless segment, whose level is 15, takes none.
func TestQMatrixUse(t *testing.T) {
	src := toYCbCr420(imagetest.Corpus()[1].Image).SubImage(image.Rect(0, 0, 128, 96))
	type qmCase struct {
		name     string
		y, uv    uint8
		lossless bool
	}
	var cases []qmCase
	for level := range uint8(16) {
		cases = append(cases, qmCase{name: fmt.Sprintf("level%d", level), y: level, uv: 15 - level})
	}
	cases = append(cases, qmCase{name: "lossless-segment", y: 4, uv: 9, lossless: true})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := encodeParams{baseQIdx: testBaseQIdx, header: func(h *FrameHeader) {
				if tc.lossless {
					segmentHeader(segmentsLossless, false, 0, false, 0, false)(h)
				}
				q := &h.Quantization
				q.UsingQMatrix, q.QMY, q.QMU, q.QMV = true, tc.y, tc.uv, tc.uv
			}}
			p.choose = func(*source) blockChooser { return &randomChooser{r: rand.New(rand.NewPCG(4, 2))} }
			e := checkRoundTrip(t, src, p)
			tu, err := ParseTemporalUnit(e.Data, nil)
			if err != nil {
				t.Fatal(err)
			}
			fr := tu.Frames[0]
			if q := fr.Header.Quantization; !q.UsingQMatrix || q.QMY != tc.y || q.QMU != tc.uv || q.QMV != tc.uv {
				t.Fatalf("using_qmatrix %v, qm_y %d, qm_u %d, qm_v %d", q.UsingQMatrix, q.QMY, q.QMU, q.QMV)
			}
			var u intraToolUse
			if _, err := decodeTilesWith(tu.Sequence, fr.Header, fr.Tiles, func(t *tileCoder) { t.uses = &u }); err != nil {
				t.Fatal(err)
			}
			t.Logf("%d transform blocks dequantized with a matrix", u.qmatrix)
			if u.qmatrix == 0 {
				t.Error("no transform block dequantized with a matrix")
			}
			if tc.lossless {
				want := [3][maxSegments]uint8{{4, 4, 15, 4, 4, 4, 4, 4}, {9, 9, 15, 9, 9, 9, 9, 9}, {9, 9, 15, 9, 9, 9, 9, 9}}
				if fr.Header.SegQMLevel != want {
					t.Errorf("SegQMLevel %v, want %v, with 15 in the lossless segment 2", fr.Header.SegQMLevel, want)
				}
			}
		})
	}
}
