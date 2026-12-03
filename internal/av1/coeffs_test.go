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
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

// forEachCDF calls f with every CDF in v, an array or struct of arrays
// whose innermost arrays of uint16 are CDFs, and the path to it.
func forEachCDF(v reflect.Value, path string, f func(path string, cdf []uint16)) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			forEachCDF(v.Field(i), path+"."+v.Type().Field(i).Name, f)
		}
	case reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint16 {
			cdf := make([]uint16, v.Len())
			for i := range cdf {
				cdf[i] = uint16(v.Index(i).Uint())
			}
			f(path, cdf)
			return
		}
		for i := range v.Len() {
			forEachCDF(v.Index(i), path+"["+string(rune('0'+i%10))+"]", f)
		}
	}
}

// TestDefaultCDFsWellFormed checks that every default CDF copied from
// Section 9.4 rises to 32768 and ends with a count of 0, which a
// mistake in copying the tables is likely to break.
func TestDefaultCDFsWellFormed(t *testing.T) {
	check := func(path string, cdf []uint16) {
		n := len(cdf)
		if n < 3 || cdf[n-1] != 0 || cdf[n-2] != 1<<15 || !slices.IsSorted(cdf[:n-1]) {
			t.Errorf("%s = %v is not a CDF", path, cdf)
		}
	}
	// The coefficient CDFs of defaultCDFs are set from defaultCoeffCDFs
	// for each tile.
	c := defaultCDFs
	c.coeff = defaultCoeffCDFs[0]
	forEachCDF(reflect.ValueOf(c), "defaultCDFs", check)
	forEachCDF(reflect.ValueOf(defaultCoeffCDFs), "defaultCoeffCDFs", check)
}

// TestScans checks the scans of Section 9.2: each visits every position
// once, the row scans in raster order and the column scans down each
// column in turn, and get_scan() returns one for every transform size
// and every type an intra block can code it with, with as many
// positions as the transform codes coefficients.
func TestScans(t *testing.T) {
	for txSz := range txSizes {
		adj := adjustedTxSize[txSz]
		w, h := int(txWidth[adj]), int(txHeight[adj])
		types := []txType{dctDCT}
		if txSizeSqrUp[txSz] <= tx32x32 {
			types = append(lumaTxTypes[getTxSet(txSz, false, false)], lumaTxTypes[getTxSet(txSz, true, false)]...)
		}
		for _, typ := range types {
			scan := getScan(txSz, typ)
			sorted := slices.Sorted(slices.Values(scan))
			for i, p := range sorted {
				if int(p) != i || len(scan) != w*h {
					t.Fatalf("scan of size %d, type %d is not a permutation of %d positions", txSz, typ, w*h)
				}
			}
			if txSizeSqrUp[txSz] > tx16x16 {
				continue
			}
			for c, pos := range scan {
				switch getTxClass(typ) {
				case txClassVert:
					if int(pos) != c {
						t.Fatalf("row scan of size %d visits %d at %d", txSz, pos, c)
					}
				case txClassHoriz:
					if want := c%h*w + c/h; int(pos) != want {
						t.Fatalf("column scan of size %d visits %d at %d, want %d", txSz, pos, c, want)
					}
				}
			}
		}
	}
}

// TestEOBCoding checks that eobPtOf gives the eobPt from which the
// syntax of Section 5.11.39 derives every eob a transform block can have,
// and that the CDF of its size codes it.
func TestEOBCoding(t *testing.T) {
	for txSz := range txSizes {
		segEob := min(1024, int(txWidth[txSz])*int(txHeight[txSz]))
		if txSz == tx16x64 || txSz == tx64x16 {
			segEob = 512
		}
		eobMultisize := min(int(txWidthLog2[txSz]), 5) + min(int(txHeightLog2[txSz]), 5) - 4
		// eob_pt_16 to eob_pt_1024 code 5 to 11 values.
		symbols := 5 + eobMultisize
		for eob := 1; eob <= segEob; eob++ {
			pt := eobPtOf(eob)
			lo := pt
			if pt >= 2 {
				lo = 1<<(pt-2) + 1
			}
			hi := lo
			if pt >= 3 {
				hi = lo + 1<<(pt-2) - 1
			}
			if eob < lo || eob > hi || pt-1 >= symbols {
				t.Fatalf("size %d: eob %d has eobPt %d, which codes %d to %d of %d values", txSz, eob, pt, lo, hi, symbols)
			}
		}
	}
}

// TestTxTypeSets checks the encoder's transform types against the sets
// of Section 5.11.47: lumaTxTypes holds every type of each set that
// intra_tx_type can code, and only those.
func TestTxTypeSets(t *testing.T) {
	for set := txSetIntra1; set <= txSetIntra2; set++ {
		var inSet []txType
		for typ := range txTypes {
			if txTypeInSetIntra[set][typ] {
				inSet = append(inSet, typ)
			}
		}
		got := slices.Sorted(slices.Values(lumaTxTypes[set]))
		inv := slices.Sorted(slices.Values(txTypeIntraInv[set]))
		if !slices.Equal(got, inSet) || !slices.Equal(inv, inSet) {
			t.Errorf("set %d: encoder types %v, coded types %v, want %v", set, got, inv, inSet)
		}
	}
	if !slices.Equal(lumaTxTypes[txSetDCTOnly], []txType{dctDCT}) {
		t.Errorf("TX_SET_DCTONLY: %v", lumaTxTypes[txSetDCTOnly])
	}
}

// TestQuantize checks that each level quantize chooses has the Dequant
// nearest its coefficient, for every transform size and quantizer, at 8
// and 10 bits, without a quantizer matrix and with two, and that
// Dequant stays within the range of Section 7.12.3.
func TestQuantize(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	var coeffs, quant, dequant [1024]int32
	for _, bitDepth := range []int{8, 10} {
		for _, level := range []int{-1, 0, 8} {
			for txSz := range txSizes {
				n := min(int(txWidth[txSz]), 32) * min(int(txHeight[txSz]), 32)
				var qm []uint8
				if level >= 0 {
					off := int(qmOffset[txSz])
					qm = quantizerMatrix[level][0][off : off+n]
				}
				for _, qindex := range []int{0, 1, 50, 128, 255} {
					dc, ac := planeQuantizers(&QuantizationParams{}, qindex, bitDepth)
					step := func(i int) int32 {
						q := ac[0]
						if i == 0 {
							q = dc[0]
						}
						if qm != nil {
							q = (q*int32(qm[i]) + 16) >> 5
						}
						return q
					}
					lim := int32(1) << (7 + bitDepth)
					for i := range n {
						// Coefficients that Dequant can come within a
						// step of.
						l := lim - 2*step(i)
						coeffs[i] = r.Int32N(2*l+1) - l
					}
					quantize(quant[:], coeffs[:], txSz, dc[0], ac[0], qm, bitDepth)
					dequantize(dequant[:], quant[:], txSz, dc[0], ac[0], qm, bitDepth)
					for i := range n {
						if dequant[i] < -lim || dequant[i] >= lim {
							t.Fatalf("%d bits, level %d, size %d, qindex %d: Dequant %d out of range", bitDepth, level, txSz, qindex, dequant[i])
						}
						// The step between Dequant values is q / dqDenom.
						if d := abs32i(dequant[i] - coeffs[i]); 2*d > int(step(i))/int(dqDenom(txSz))+2 {
							t.Fatalf("%d bits, level %d, size %d, qindex %d: coefficient %d quantizes to %d, Dequant %d",
								bitDepth, level, txSz, qindex, coeffs[i], quant[i], dequant[i])
						}
					}
				}
			}
		}
	}
}
