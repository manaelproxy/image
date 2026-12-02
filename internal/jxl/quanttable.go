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

import (
	"fmt"
	"math"
)

// A VarDCT frame has a quantisation table, or dequantisation matrix, for
// each of 17 kinds of transform, which give a weight to each coefficient
// of each of X, Y and B (Sneyers et al. 2025, Section 6.4.1). HfGlobal
// codes each table as the library's default, as parameters from which
// the weights are computed, or as the weights themselves.

// quantTableBlocks is the size of the varblocks of each quantisation
// table, in blocks (DequantMatrices::required_size_x and required_size_y
// in libjxl's lib/jxl/quant_weights.h). Its weights lie in a matrix of
// 8 times as many rows as the first and columns as the second.
var quantTableBlocks = [numQuantTables][2]uint8{
	{1, 1}, {1, 1}, {1, 1}, {1, 1}, {2, 2}, {4, 4}, {1, 2}, {1, 4}, {2, 4},
	{1, 1}, {1, 1}, {8, 8}, {4, 8}, {16, 16}, {8, 16}, {32, 32}, {16, 32},
}

// transformQuantTable is the quantisation table of each transform type
// (kAcStrategyToQuantTableMap in libjxl's lib/jxl/quant_weights.h): the
// DCTs of the same two sizes and the four AFV transforms share one.
var transformQuantTable = [numTransformTypes]uint8{
	0, 1, 2, 3, 4, 5, 6, 6, 7, 7, 8, 8, 9, 9,
	10, 10, 10, 10, 11, 12, 12, 13, 14, 14, 15, 16, 16,
}

// The modes of the encoding of a quantisation table
// (QuantEncodingInternal::Mode in libjxl's lib/jxl/quant_weights.h).
const (
	quantLibrary = iota
	quantIdentity
	quantDCT2
	quantDCT4
	quantDCT4x8
	quantAFV
	quantDCT
	quantRAW
)

// maxDistanceBands is the largest number of distance bands of a table
// (DctQuantWeightParams::kMaxDistanceBands in libjxl's
// lib/jxl/quant_weights.h).
const maxDistanceBands = 16

// distanceBands are the weights of a table of each of X, Y and B at n
// distances from its lowest frequency, from which the weights between
// them are interpolated (DctQuantWeightParams in libjxl's
// lib/jxl/quant_weights.h): the first, times 64, and then how each
// changes from the one before.
type distanceBands struct {
	n     int
	bands [3][maxDistanceBands]float32
}

// A quantEncoding is how HfGlobal codes a quantisation table
// (QuantEncoding in libjxl's lib/jxl/quant_weights.h), with the fields
// of its mode.
type quantEncoding struct {
	mode uint8
	// The weights of an identity transform, of a DCT2 and of the corner
	// of an AFV transform, times 64 but the last three of AFV, and the
	// multipliers of the lowest frequencies of a DCT4 and a DCT4x8.
	identity  [3][3]float32
	dct2      [3][6]float32
	afv       [3][9]float32
	dct4Mul   [3][2]float32
	dct4x8Mul [3]float32
	// The distance bands of a DCT, DCT4, DCT4x8 or AFV table, and those
	// of the DCT4 of an AFV table.
	bands, afvBands distanceBands
	// The denominator and the integer weights, which divide it, of a RAW
	// table, of X, Y and B in turn, row by row.
	rawDen float32
	raw    []int32
}

// readQuantTables reads the quantisation tables of HfGlobal
// (DequantMatrices::Decode and Decode in libjxl's
// lib/jxl/quant_weights.cc): an all_default bit, or the encoding of each
// table, its mode in 3 bits and then its fields. The tables of 8 × 8
// varblocks may have any mode; the others are the library's, a DCT or
// RAW. The weights of a RAW table are a Modular stream of 3 channels,
// which s decodes with the global tree of the frame, if any; the index
// of its stream follows those of the LF groups.
func readQuantTables(r *bitReader, s *sectionDecoder) *[numQuantTables]quantEncoding {
	q := new([numQuantTables]quantEncoding)
	if r.bool() {
		return q
	}
	d := &s.fr.Dimensions
	for i := range q {
		e := &q[i]
		e.mode = uint8(r.u(3))
		small := quantTableBlocks[i] == [2]uint8{1, 1}
		switch e.mode {
		case quantLibrary:
			// The library has one table of each kind, which takes no bits.
		case quantIdentity:
			readQuantWeights(r, small, 64, e.identity[0][:], e.identity[1][:], e.identity[2][:])
		case quantDCT2:
			readQuantWeights(r, small, 64, e.dct2[0][:], e.dct2[1][:], e.dct2[2][:])
		case quantDCT4:
			readQuantWeights(r, small, 1, e.dct4Mul[0][:], e.dct4Mul[1][:], e.dct4Mul[2][:])
			readDistanceBands(r, &e.bands)
		case quantDCT4x8:
			if !small {
				r.invalid("quantisation table %d of mode %d", i, e.mode)
				return nil
			}
			for c := range e.dct4x8Mul {
				e.dct4x8Mul[c] = r.f16()
				if r.err == nil && abs32(e.dct4x8Mul[c]) < almostZero {
					r.invalid("DCT4x8 multiplier %g", e.dct4x8Mul[c])
				}
			}
			readDistanceBands(r, &e.bands)
		case quantAFV:
			if !small {
				r.invalid("quantisation table %d of mode %d", i, e.mode)
				return nil
			}
			// The weights of the corner are not checked as they are read.
			for c := range e.afv {
				for j := range e.afv[c] {
					e.afv[c][j] = r.f16()
					if j < 6 {
						e.afv[c][j] *= 64
					}
				}
			}
			readDistanceBands(r, &e.bands)
			readDistanceBands(r, &e.afvBands)
		case quantDCT:
			readDistanceBands(r, &e.bands)
		case quantRAW:
			// ModularFrameDecoder::DecodeQuantTable in
			// lib/jxl/dec_modular.cc: the denominator, and a Modular
			// stream of 3 channels, each a positive weight, which libjxl
			// decodes as an image of 8 bits, as wide as the matrix has
			// rows, and copies sample by sample into the matrix.
			e.rawDen = r.f16()
			if r.err == nil && e.rawDen < almostZero {
				r.invalid("RAW quantisation table denominator %g", e.rawDen)
			}
			if r.err != nil {
				return nil
			}
			rows, cols := 8*int(quantTableBlocks[i][0]), 8*int(quantTableBlocks[i][1])
			chans := []Channel{{Width: rows, Height: cols}, {Width: rows, Height: cols}, {Width: rows, Height: cols}}
			m, err := decodeSectionStream(r, chans, 8, d.quantTableStream(i), s.tree, s.code)
			if err != nil {
				r.fail(err)
				return nil
			}
			e.raw = make([]int32, 0, 3*rows*cols)
			for _, ch := range m {
				for _, v := range ch.Pix {
					if v <= 0 {
						r.invalid("RAW quantisation table %d with weight %d", i, v)
						return nil
					}
					e.raw = append(e.raw, v)
				}
			}
		}
		if r.err != nil {
			return nil
		}
	}
	return q
}

// readQuantWeights reads the weights of each channel, w, of a table of
// 8 × 8 varblocks, small, as F16, each at least 10^-8 in magnitude, and
// scales them by scale.
func readQuantWeights(r *bitReader, small bool, scale float32, w ...[]float32) {
	if !small {
		r.invalid("quantisation table of a larger varblock with weights for 8 × 8")
		return
	}
	for _, wc := range w {
		for j := range wc {
			v := r.f16()
			if r.err == nil && abs32(v) < almostZero {
				r.invalid("quantisation weight %g", v)
				return
			}
			wc[j] = v * scale
		}
	}
}

// readDistanceBands reads distance bands (DecodeDctParams in libjxl's
// lib/jxl/quant_weights.cc): their number, 1 to 16, in 4 bits, and the
// bands of each channel as F16, of which the first must be at least
// 10^-8 and is scaled by 64.
func readDistanceBands(r *bitReader, b *distanceBands) {
	b.n = int(r.u(4)) + 1
	for c := range b.bands {
		for j := range b.n {
			b.bands[c][j] = r.f16()
		}
		if r.err == nil && b.bands[c][0] < almostZero {
			r.invalid("first distance band %g", b.bands[c][0])
			return
		}
		b.bands[c][0] *= 64
	}
}

// quantTableStream returns the index of the Modular stream of the RAW
// quantisation table i.
func (d *FrameDimensions) quantTableStream(i int) uint64 {
	return 1 + 3*d.NumLFGroups() + uint64(i)
}

// abs32 returns the magnitude of v.
func abs32(v float32) float32 { return math.Float32frombits(math.Float32bits(v) &^ (1 << 31)) }

// checkWeights returns a FormatError unless every weight that the coded
// encoding e of quantisation table i gives is positive and finite, as
// libjxl's decoder requires of a table that a varblock of the frame uses
// (DequantMatrices::EnsureComputed and ComputeQuantTable in
// lib/jxl/quant_weights.cc): at least 10^-8 and less than 10^8. libjxl's
// decoder also takes a weight that is not a number, which a band that
// overflows a float32 gives; it is malformed here. A table of the
// library is valid, as TestLibraryQuantTables checks.
func (e *quantEncoding) checkWeights(i int) error {
	if e.mode == quantLibrary {
		return nil
	}
	w, err := e.weights(i)
	if err != nil {
		return err
	}
	for _, v := range w {
		if !(v >= almostZero && v < 1/almostZero) {
			return FormatError(fmt.Sprintf("quantisation table %d with weight %g", i, v))
		}
	}
	return nil
}

// weights returns the weights that the encoding e of quantisation table
// i gives each coefficient of X, Y and B in turn, row by row in the
// matrix of the table, those of the library's table i for a table of the
// library (ComputeQuantTable in libjxl's lib/jxl/quant_weights.cc), in
// float32 as libjxl computes them, but for a power, which libjxl
// approximates. It returns a FormatError for distance bands that fall
// below 10^-8.
func (e *quantEncoding) weights(i int) ([]float32, error) {
	if e.mode == quantLibrary {
		e = &libraryQuantTables[i]
	}
	rows, cols := 8*int(quantTableBlocks[i][0]), 8*int(quantTableBlocks[i][1])
	w := make([]float32, 3*rows*cols)
	switch e.mode {
	case quantIdentity:
		for c, id := range e.identity {
			p := w[c*64 : (c+1)*64]
			for j := range p {
				p[j] = id[0]
			}
			p[1], p[8], p[9] = id[1], id[1], id[2]
		}
	case quantDCT2:
		// The weight of each of the 6 bands of a DCT2: the coefficients
		// of 2 × 2 transforms, of 4 × 4 ones and of the 8 × 8 one, one
		// band of each for those that differ in one direction and one
		// for those that differ in both.
		for c, b := range e.dct2 {
			p := w[c*64 : (c+1)*64]
			p[0] = 0xbad
			for y := range 8 {
				for x := range 8 {
					if x == 0 && y == 0 {
						continue
					}
					// The band of the transforms of 2^(l+1) × 2^(l+1), whose
					// coefficients are those whose larger coordinate has l + 1
					// bits, and of those, the second when both coordinates
					// have.
					level := bitLen(max(x, y)) - 1
					band := 2 * level
					if min(x, y) >= 1<<level {
						band++
					}
					p[y*8+x] = b[band]
				}
			}
		}
	case quantDCT4:
		var w4 [3 * 16]float32
		if err := bandWeights(w4[:], 4, 4, &e.bands); err != nil {
			return nil, err
		}
		for c := range 3 {
			p := w[c*64 : (c+1)*64]
			for y := range 8 {
				for x := range 8 {
					p[y*8+x] = w4[c*16+y/2*4+x/2]
				}
			}
			p[1] /= e.dct4Mul[c][0]
			p[8] /= e.dct4Mul[c][0]
			p[9] /= e.dct4Mul[c][1]
		}
	case quantDCT4x8:
		var w48 [3 * 32]float32
		if err := bandWeights(w48[:], 4, 8, &e.bands); err != nil {
			return nil, err
		}
		for c := range 3 {
			p := w[c*64 : (c+1)*64]
			for y := range 8 {
				for x := range 8 {
					p[y*8+x] = w48[c*32+y/2*8+x]
				}
			}
			p[8] /= e.dct4x8Mul[c]
		}
	case quantAFV:
		if err := e.afvWeights(w); err != nil {
			return nil, err
		}
	case quantDCT:
		if err := bandWeights(w, rows, cols, &e.bands); err != nil {
			return nil, err
		}
	case quantRAW:
		for j, v := range e.raw {
			w[j] = 1 / (e.rawDen * float32(v))
		}
	}
	return w, nil
}

// bitLen returns the number of bits of v.
func bitLen(v int) int {
	n := 0
	for ; v > 0; v >>= 1 {
		n++
	}
	return n
}

// bandMult returns how a distance band changes the one before it
// (Mult in libjxl's lib/jxl/quant_weights.cc): by 1 + v for a positive
// v, and by 1 / (1 − v) otherwise.
func bandMult(v float32) float32 {
	if v > 0 {
		return 1 + v
	}
	return 1 / (1 - v)
}

// of returns the distance bands of channel c of b, each from the one
// before it, or a FormatError for one below 10^-8.
func (b *distanceBands) of(c int) ([maxDistanceBands]float32, error) {
	var out [maxDistanceBands]float32
	out[0] = b.bands[c][0]
	for j := 1; j < b.n; j++ {
		out[j] = out[j-1] * bandMult(b.bands[c][j])
		if !(out[j] >= almostZero) {
			return out, FormatError(fmt.Sprintf("distance band %g", out[j]))
		}
	}
	return out, nil
}

// interpolateBands returns the weight at pos, from 0 to n − 1, between
// the bands around it, geometrically.
func interpolateBands(bands []float32, pos float32) float32 {
	j := min(int(pos), len(bands)-2)
	a, b := bands[j], bands[j+1]
	return a * float32(math.Pow(float64(b/a), float64(pos-float32(j))))
}

// sqrt2 is √2 in float32, as libjxl's decoder computes with it.
var sqrt2 = float32(math.Sqrt2)

// bandWeights computes into w the weights of a matrix of rows × cols
// coefficients of each of X, Y and B from the distance bands b
// (GetQuantWeights in libjxl's lib/jxl/quant_weights.cc): the bands lie
// at equal steps of the distance of a coefficient from the lowest
// frequency, scaled so that the highest frequency is just before the
// last band, and the weight of a coefficient is interpolated between
// those of the bands around it.
func bandWeights(w []float32, rows, cols int, b *distanceBands) error {
	for c := range 3 {
		bands, err := b.of(c)
		if err != nil {
			return err
		}
		scale := float32(b.n-1) / (sqrt2 + 1e-6)
		rcpCol, rcpRow := scale/float32(cols-1), scale/float32(rows-1)
		for y := range rows {
			dy := float32(y) * rcpRow
			for x := range cols {
				v := bands[0]
				if b.n > 1 {
					dx := float32(x) * rcpCol
					dist := float32(math.Sqrt(float64(dx*dx + dy*dy)))
					v = interpolateBands(bands[:b.n], dist)
				}
				w[c*rows*cols+y*cols+x] = v
			}
		}
	}
	return nil
}

// afvFrequencies are the frequencies of the coefficients of the 4 × 4
// corner of an AFV transform, at even rows and columns, of which the
// lowest four are not used (kFreqs in libjxl's
// lib/jxl/quant_weights.cc).
var afvFrequencies = [16]float32{
	0, 0, 0.8517778890324296, 5.37778436506804,
	0, 0, 4.734747904497923, 5.449245381693219,
	1.6598270267479331, 4, 7.275749096817861, 10.423227632456525,
	2.662932286148962, 7.630657783650829, 8.962388608184032, 12.97166202570235,
}

// afvWeights computes into w the weights of an AFV table (the AFV case
// of ComputeQuantTable in libjxl's lib/jxl/quant_weights.cc): the odd
// rows take those of a DCT4x8 of the distance bands, the odd columns of
// the even rows those of a DCT4 of the second distance bands, and the
// even rows and columns, which the corner codes, the first five weights
// of the encoding at the lowest frequencies and otherwise a geometric
// interpolation by frequency between four bands that the last four give.
func (e *quantEncoding) afvWeights(w []float32) error {
	var w48 [3 * 32]float32
	if err := bandWeights(w48[:], 4, 8, &e.bands); err != nil {
		return err
	}
	var w4 [3 * 16]float32
	if err := bandWeights(w4[:], 4, 4, &e.afvBands); err != nil {
		return err
	}
	const lo = float32(0.8517778890324296)
	hi := float32(12.97166202570235) - lo + 1e-6
	for c, a := range e.afv {
		var bands [4]float32
		bands[0] = a[5]
		if !(bands[0] >= almostZero) {
			return FormatError(fmt.Sprintf("AFV band %g", bands[0]))
		}
		for j := 1; j < 4; j++ {
			bands[j] = bands[j-1] * bandMult(a[j+5])
			if !(bands[j] >= almostZero) {
				return FormatError(fmt.Sprintf("AFV band %g", bands[j]))
			}
		}
		p := w[c*64 : (c+1)*64]
		p[0] = 1
		p[8], p[1], p[16], p[2], p[18] = a[0], a[1], a[2], a[3], a[4]
		for y := range 4 {
			for x := range 4 {
				if x < 2 && y < 2 {
					continue
				}
				pos := (afvFrequencies[y*4+x] - lo) * 3 / hi
				p[2*y*8+2*x] = interpolateBands(bands[:], pos)
			}
		}
		for y := range 4 {
			for x := range 8 {
				if x == 0 && y == 0 {
					continue
				}
				p[(2*y+1)*8+x] = w48[c*32+y*8+x]
			}
		}
		for y := range 4 {
			for x := range 4 {
				if x == 0 && y == 0 {
					continue
				}
				p[2*y*8+2*x+1] = w4[c*16+y*4+x]
			}
		}
	}
	return nil
}

// dequantMatrix returns the dequantisation matrix of quantisation table
// i of encoding e: the reciprocal of each of its weights, which
// multiplies a quantised coefficient (ComputeQuantTable in libjxl's
// lib/jxl/quant_weights.cc).
func (e *quantEncoding) dequantMatrix(i int) ([]float32, error) {
	w, err := e.weights(i)
	if err != nil {
		return nil, err
	}
	for j, v := range w {
		w[j] = 1 / v
	}
	return w, nil
}

// libraryBands returns the distance bands of X, Y and B, each a first
// band and how each next one changes from it, which have the same number
// of bands.
func libraryBands(x, y, b []float32) distanceBands {
	d := distanceBands{n: len(x)}
	copy(d.bands[0][:], x)
	copy(d.bands[1][:], y)
	copy(d.bands[2][:], b)
	return d
}

// libraryLargeBands returns the distance bands of the library's tables of
// the DCTs of 64 to 256, which share how each band changes and scale the
// first bands of X, Y and B, those of the square tables if square is
// true and of the rectangular ones otherwise, by scale.
func libraryLargeBands(square bool, scale float64) distanceBands {
	first := [3]float64{23629.073922049845, 8611.3238710010046, 4492.2486445538634}
	if square {
		first = [3]float64{26629.073922049845, 9311.3238710010046, 4992.2486445538634}
	}
	return libraryBands(
		[]float32{float32(scale * first[0]), -1.025, -0.78, -0.65012, -0.19041574084286472, -0.20819395464, -0.421064, -0.32733845535848671},
		[]float32{float32(scale * first[1]), -0.3041958212306401, -0.3633036457487539, -0.35660379990111464, -0.3443074455424403, -0.33699592683512467, -0.30180866526242109, -0.27321683125358037},
		[]float32{float32(scale * first[2]), -1.2, -1.2, -0.8, -0.7, -0.7, -0.4, -0.5},
	)
}

// The distance bands of the library's tables of DCT4 and DCT4x8, which
// its AFV table takes too.
var (
	libraryDCT4Bands   = libraryBands([]float32{2200, 0, 0, 0}, []float32{392, 0, 0, 0}, []float32{112, -0.25, -0.25, -0.5})
	libraryDCT4x8Bands = libraryBands(
		[]float32{2198.050556016380522, -0.96269623020744692, -0.76194253026666783, -0.6551140670773547},
		[]float32{764.3655248643528689, -0.92630200888366945, -0.9675229603596517, -0.27845290869168118},
		[]float32{527.107573587542228, -1.4594385811273854, -1.450082094097871593, -1.5843722511996204},
	)
)

// libraryQuantTables are the quantisation tables of the library, which a
// table coded as the library's takes, as every table does when HfGlobal
// codes all_default (DequantMatricesLibraryDef and
// DequantMatrices::LibraryInit in libjxl's lib/jxl/quant_weights.cc):
// distance bands for each DCT, and weights for the other transforms of
// 8 × 8 blocks, in the units that a coded encoding has once it is read.
// The DCTs of 128 and 256 scale the first bands of those of 64.
var libraryQuantTables = [numQuantTables]quantEncoding{
	{mode: quantDCT, bands: libraryBands(
		[]float32{3150, 0, -0.4, -0.4, -0.4, -2},
		[]float32{560, 0, -0.3, -0.3, -0.3, -0.3},
		[]float32{512, -2, -1, 0, -1, -2},
	)},
	{mode: quantIdentity, identity: [3][3]float32{{280, 3160, 3160}, {60, 864, 864}, {18, 200, 200}}},
	{mode: quantDCT2, dct2: [3][6]float32{
		{3840, 2560, 1280, 640, 480, 300},
		{960, 640, 320, 180, 140, 120},
		{640, 320, 128, 64, 32, 16},
	}},
	{mode: quantDCT4, bands: libraryDCT4Bands, dct4Mul: [3][2]float32{{1, 1}, {1, 1}, {1, 1}}},
	{mode: quantDCT, bands: libraryBands(
		[]float32{8996.8725711814115328, -1.3000777393353804, -0.49424529824571225, -0.439093774457103443, -0.6350101832695744, -0.90177264050827612, -1.6162099239887414},
		[]float32{3191.48366296844234752, -0.67424582104194355, -0.80745813428471001, -0.44925837484843441, -0.35865440981033403, -0.31322389111877305, -0.37615025315725483},
		[]float32{1157.50408145487200256, -2.0531423165804414, -1.4, -0.50687130033378396, -0.42708730624733904, -1.4856834539296244, -4.9209142884401604},
	)},
	{mode: quantDCT, bands: libraryBands(
		[]float32{15718.40830982518931456, -1.025, -0.98, -0.9012, -0.4, -0.48819395464, -0.421064, -0.27},
		[]float32{7305.7636810695983104, -0.8041958212306401, -0.7633036457487539, -0.55660379990111464, -0.49785304658857626, -0.43699592683512467, -0.40180866526242109, -0.27321683125358037},
		[]float32{3803.53173721215041536, -3.060733579805728, -2.0413270132490346, -2.0235650159727417, -0.5495389509954993, -0.4, -0.4, -0.3},
	)},
	{mode: quantDCT, bands: libraryBands(
		[]float32{7240.7734393502, -0.7, -0.7, -0.2, -0.2, -0.2, -0.5},
		[]float32{1448.15468787004, -0.5, -0.5, -0.5, -0.2, -0.2, -0.2},
		[]float32{506.854140754517, -1.4, -0.2, -0.5, -0.5, -1.5, -3.6},
	)},
	{mode: quantDCT, bands: libraryBands(
		[]float32{16283.2494710648897, -1.7812845336559429, -1.6309059012653515, -1.0382179034313539, -0.85, -0.7, -0.9, -1.2360638576849587},
		[]float32{5089.15750884921511936, -0.320049391452786891, -0.35362849922161446, -0.30340000000000003, -0.61, -0.5, -0.5, -0.6},
		[]float32{3397.77603275308720128, -0.321327362693153371, -0.34507619223117997, -0.70340000000000003, -0.9, -1.0, -1.0, -1.1754605576265209},
	)},
	{mode: quantDCT, bands: libraryBands(
		[]float32{13844.97076442300573, -0.97113799999999995, -0.658, -0.42026, -0.22712, -0.2206, -0.226, -0.6},
		[]float32{4798.964084220744293, -0.61125308982767057, -0.83770786552491361, -0.79014862079498627, -0.2692727459704829, -0.38272769465388551, -0.22924222653091453, -0.20719098826199578},
		[]float32{1807.236946760964614, -1.2, -1.2, -0.7, -0.7, -0.7, -0.4, -0.5},
	)},
	{mode: quantDCT4x8, bands: libraryDCT4x8Bands, dct4x8Mul: [3]float32{1, 1, 1}},
	{mode: quantAFV, bands: libraryDCT4x8Bands, afvBands: libraryDCT4Bands, afv: [3][9]float32{
		{3072, 3072, 256, 256, 256, 414, 0, 0, 0},
		{1024, 1024, 50, 50, 50, 58, 0, 0, 0},
		{384, 384, 12, 12, 12, 22, -0.25, -0.25, -0.25},
	}},
	{mode: quantDCT, bands: libraryLargeBands(true, 0.9)},
	{mode: quantDCT, bands: libraryLargeBands(false, 0.65)},
	{mode: quantDCT, bands: libraryLargeBands(true, 1.8)},
	{mode: quantDCT, bands: libraryLargeBands(false, 1.3)},
	{mode: quantDCT, bands: libraryLargeBands(true, 3.6)},
	{mode: quantDCT, bands: libraryLargeBands(false, 2.6)},
}
