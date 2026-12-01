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

const (
	numBaseLevels  = 2  // NUM_BASE_LEVELS
	coeffBaseRange = 12 // COEFF_BASE_RANGE
	brCDFSize      = 4  // BR_CDF_SIZE
	// maxGolombLength is the largest length of the Exp-Golomb code of
	// a coefficient, at which Section 6.10.34 requires golomb_length_bit
	// to be 1.
	maxGolombLength = 20
)

// txSizeSqr is Tx_Size_Sqr of Section 9.3, the square transform size
// whose side is the shorter side of each transform size.
var txSizeSqr = [txSizes]txSize{tx4x4, tx8x8, tx16x16, tx32x32, tx64x64, tx4x4, tx4x4, tx8x8, tx8x8, tx16x16, tx16x16, tx32x32, tx32x32, tx4x4, tx4x4, tx8x8, tx8x8, tx16x16, tx16x16}

// txSizeSqrUp is Tx_Size_Sqr_Up of Section 9.3, the square transform
// size whose side is the longer side of each transform size.
var txSizeSqrUp = [txSizes]txSize{tx4x4, tx8x8, tx16x16, tx32x32, tx64x64, tx8x8, tx8x8, tx16x16, tx16x16, tx32x32, tx32x32, tx64x64, tx64x64, tx16x16, tx16x16, tx32x32, tx32x32, tx64x64, tx64x64}

// adjustedTxSize is Adjusted_Tx_Size of Section 9.3, the size of the
// coefficients that a transform size codes: a side of 64 codes 32.
var adjustedTxSize = [txSizes]txSize{tx4x4, tx8x8, tx16x16, tx32x32, tx32x32, tx4x8, tx8x4, tx8x16, tx16x8, tx16x32, tx32x16, tx32x32, tx32x32, tx4x16, tx16x4, tx8x32, tx32x8, tx16x32, tx32x16}

// modeToTxfm is Mode_To_Txfm of Section 9.3, the transform type of a
// chroma transform block of an intra block by UVMode.
var modeToTxfm = [intraModes + 1]txType{dctDCT, adstDCT, dctADST, dctDCT, adstADST, adstDCT, dctADST, dctADST, adstDCT, adstADST, adstDCT, dctADST, adstADST, dctDCT}

// A txSet is a transform set, Section 6.10.19. The sets of an intra
// block and those of an inter block, which only a block that uses intra
// block copy is in an intra frame, share the values 1 and 2, as the
// specification numbers them.
type txSet uint8

const (
	txSetDCTOnly txSet = iota // TX_SET_DCTONLY
	txSetIntra1               // TX_SET_INTRA_1
	txSetIntra2               // TX_SET_INTRA_2
)

const (
	txSetInter1 txSet = 1 + iota // TX_SET_INTER_1
	txSetInter2                  // TX_SET_INTER_2
	txSetInter3                  // TX_SET_INTER_3
)

// txTypeInSetIntra is Tx_Type_In_Set_Intra of Section 5.11.40, whether
// each transform type is in each intra transform set.
var txTypeInSetIntra = [3][txTypes]bool{
	{true},
	{true, true, true, true, false, false, false, false, false, true, true, true},
	{true, true, true, true, false, false, false, false, false, true},
}

// txTypeIntraInv holds Tx_Type_Intra_Inv_Set1 and
// Tx_Type_Intra_Inv_Set2 of Section 5.11.47: the transform type of each
// value of intra_tx_type, by transform set.
var txTypeIntraInv = [3][]txType{
	txSetIntra1: {idtx, dctDCT, vDCT, hDCT, adstADST, adstDCT, dctADST},
	txSetIntra2: {idtx, dctDCT, adstADST, adstDCT, dctADST},
}

// txTypeInSetInter is Tx_Type_In_Set_Inter of Section 5.11.40, whether
// each transform type is in each inter transform set.
var txTypeInSetInter = [4][txTypes]bool{
	{true},
	{true, true, true, true, true, true, true, true, true, true, true, true, true, true, true, true},
	{true, true, true, true, true, true, true, true, true, true, true, true},
	{true, false, false, false, false, false, false, false, false, true},
}

// txTypeInterInv holds Tx_Type_Inter_Inv_Set1 to Tx_Type_Inter_Inv_Set3
// of Section 5.11.47: the transform type of each value of
// inter_tx_type, by transform set.
var txTypeInterInv = [4][]txType{
	txSetInter1: {
		idtx, vDCT, hDCT, vADST, hADST, vFlipADST, hFlipADST, dctDCT, adstDCT, dctADST,
		flipADSTDCT, dctFlipADST, adstADST, flipADSTFlipADST, adstFlipADST, flipADSTADST,
	},
	txSetInter2: {
		idtx, vDCT, hDCT, dctDCT, adstDCT, dctADST, flipADSTDCT, dctFlipADST, adstADST,
		flipADSTFlipADST, adstFlipADST, flipADSTADST,
	},
	txSetInter3: {idtx, dctDCT},
}

// getTxSet is get_tx_set() of Section 5.11.48, for an inter block if
// isInter is set.
func getTxSet(txSz txSize, reducedTxSet, isInter bool) txSet {
	sqr, sqrUp := txSizeSqr[txSz], txSizeSqrUp[txSz]
	switch {
	case sqrUp > tx32x32:
		return txSetDCTOnly
	case isInter && (reducedTxSet || sqrUp == tx32x32):
		return txSetInter3
	case isInter && sqr == tx16x16:
		return txSetInter2
	case isInter:
		return txSetInter1
	case sqrUp == tx32x32:
		return txSetDCTOnly
	case reducedTxSet, sqr == tx16x16:
		return txSetIntra2
	}
	return txSetIntra1
}

// isTxTypeInSet is is_tx_type_in_set() of Section 5.11.40.
func isTxTypeInSet(set txSet, typ txType, isInter bool) bool {
	if isInter {
		return txTypeInSetInter[set][typ]
	}
	return txTypeInSetIntra[set][typ]
}

// A txClass is the transform class of a transform type, TX_CLASS_2D,
// TX_CLASS_HORIZ or TX_CLASS_VERT.
type txClass uint8

const (
	txClass2D    txClass = iota // TX_CLASS_2D
	txClassHoriz                // TX_CLASS_HORIZ
	txClassVert                 // TX_CLASS_VERT
)

// getTxClass is get_tx_class() of Section 8.3.2.
func getTxClass(typ txType) txClass {
	switch typ {
	case vDCT, vADST, vFlipADST:
		return txClassVert
	case hDCT, hADST, hFlipADST:
		return txClassHoriz
	}
	return txClass2D
}

// getScan is get_scan() of Section 5.11.41, for the transform type
// planeTxType.
func getScan(txSz txSize, planeTxType txType) []uint16 {
	switch {
	case txSz == tx16x64:
		return defaultScan16x32[:]
	case txSz == tx64x16:
		return defaultScan32x16[:]
	case txSizeSqrUp[txSz] == tx64x64:
		return defaultScan32x32[:]
	}
	switch getTxClass(planeTxType) {
	case txClassVert: // preferRow
		switch txSz {
		case tx4x4:
			return mrowScan4x4[:]
		case tx4x8:
			return mrowScan4x8[:]
		case tx8x4:
			return mrowScan8x4[:]
		case tx8x8:
			return mrowScan8x8[:]
		case tx8x16:
			return mrowScan8x16[:]
		case tx16x8:
			return mrowScan16x8[:]
		case tx16x16:
			return mrowScan16x16[:]
		case tx4x16:
			return mrowScan4x16[:]
		}
		return mrowScan16x4[:]
	case txClassHoriz: // preferCol
		switch txSz {
		case tx4x4:
			return mcolScan4x4[:]
		case tx4x8:
			return mcolScan4x8[:]
		case tx8x4:
			return mcolScan8x4[:]
		case tx8x8:
			return mcolScan8x8[:]
		case tx8x16:
			return mcolScan8x16[:]
		case tx16x8:
			return mcolScan16x8[:]
		case tx16x16:
			return mcolScan16x16[:]
		case tx4x16:
			return mcolScan4x16[:]
		}
		return mcolScan16x4[:]
	}
	// get_default_scan(), which IDTX uses too.
	switch txSz {
	case tx4x4:
		return defaultScan4x4[:]
	case tx4x8:
		return defaultScan4x8[:]
	case tx8x4:
		return defaultScan8x4[:]
	case tx8x8:
		return defaultScan8x8[:]
	case tx8x16:
		return defaultScan8x16[:]
	case tx16x8:
		return defaultScan16x8[:]
	case tx16x16:
		return defaultScan16x16[:]
	case tx16x32:
		return defaultScan16x32[:]
	case tx32x16:
		return defaultScan32x16[:]
	case tx4x16:
		return defaultScan4x16[:]
	case tx16x4:
		return defaultScan16x4[:]
	case tx8x32:
		return defaultScan8x32[:]
	case tx32x8:
		return defaultScan32x8[:]
	}
	return defaultScan32x32[:]
}

// coeffBasePosCtxOffset is Coeff_Base_Pos_Ctx_Offset of Section 8.3.2.
var coeffBasePosCtxOffset = [3]uint8{sigCoefContexts2D, sigCoefContexts2D + 5, sigCoefContexts2D + 10}

const sigCoefContexts2D = 26 // SIG_COEF_CONTEXTS_2D

// coeffBaseCtxOffset is Coeff_Base_Ctx_Offset of Section 8.3.2, the
// offset of the context of coeff_base by transform size and by the row
// and column of the coefficient, each capped at 4.
var coeffBaseCtxOffset = [txSizes][5][5]uint8{
	{
		{0, 1, 6, 6, 0},
		{1, 6, 6, 21, 0},
		{6, 6, 21, 21, 0},
		{6, 21, 21, 21, 0},
		{0, 0, 0, 0, 0},
	},
	{
		{0, 1, 6, 6, 21},
		{1, 6, 6, 21, 21},
		{6, 6, 21, 21, 21},
		{6, 21, 21, 21, 21},
		{21, 21, 21, 21, 21},
	},
	{
		{0, 1, 6, 6, 21},
		{1, 6, 6, 21, 21},
		{6, 6, 21, 21, 21},
		{6, 21, 21, 21, 21},
		{21, 21, 21, 21, 21},
	},
	{
		{0, 1, 6, 6, 21},
		{1, 6, 6, 21, 21},
		{6, 6, 21, 21, 21},
		{6, 21, 21, 21, 21},
		{21, 21, 21, 21, 21},
	},
	{
		{0, 1, 6, 6, 21},
		{1, 6, 6, 21, 21},
		{6, 6, 21, 21, 21},
		{6, 21, 21, 21, 21},
		{21, 21, 21, 21, 21},
	},
	{
		{0, 11, 11, 11, 0},
		{11, 11, 11, 11, 0},
		{6, 6, 21, 21, 0},
		{6, 21, 21, 21, 0},
		{21, 21, 21, 21, 0},
	},
	{
		{0, 16, 6, 6, 21},
		{16, 16, 6, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
		{0, 0, 0, 0, 0},
	},
	{
		{0, 11, 11, 11, 11},
		{11, 11, 11, 11, 11},
		{6, 6, 21, 21, 21},
		{6, 21, 21, 21, 21},
		{21, 21, 21, 21, 21},
	},
	{
		{0, 16, 6, 6, 21},
		{16, 16, 6, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
	},
	{
		{0, 11, 11, 11, 11},
		{11, 11, 11, 11, 11},
		{6, 6, 21, 21, 21},
		{6, 21, 21, 21, 21},
		{21, 21, 21, 21, 21},
	},
	{
		{0, 16, 6, 6, 21},
		{16, 16, 6, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
	},
	{
		{0, 11, 11, 11, 11},
		{11, 11, 11, 11, 11},
		{6, 6, 21, 21, 21},
		{6, 21, 21, 21, 21},
		{21, 21, 21, 21, 21},
	},
	{
		{0, 16, 6, 6, 21},
		{16, 16, 6, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
	},
	{
		{0, 11, 11, 11, 0},
		{11, 11, 11, 11, 0},
		{6, 6, 21, 21, 0},
		{6, 21, 21, 21, 0},
		{21, 21, 21, 21, 0},
	},
	{
		{0, 16, 6, 6, 21},
		{16, 16, 6, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
		{0, 0, 0, 0, 0},
	},
	{
		{0, 11, 11, 11, 11},
		{11, 11, 11, 11, 11},
		{6, 6, 21, 21, 21},
		{6, 21, 21, 21, 21},
		{21, 21, 21, 21, 21},
	},
	{
		{0, 16, 6, 6, 21},
		{16, 16, 6, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
	},
	{
		{0, 11, 11, 11, 11},
		{11, 11, 11, 11, 11},
		{6, 6, 21, 21, 21},
		{6, 21, 21, 21, 21},
		{21, 21, 21, 21, 21},
	},
	{
		{0, 16, 6, 6, 21},
		{16, 16, 6, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
		{16, 16, 21, 21, 21},
	},
}

// lumaTxTypes holds the transform types that the encoder can give a
// luma transform block, by the transform set that transform_type()
// codes it with: every type of the set, DCT_DCT first.
var lumaTxTypes = [3][]txType{
	txSetDCTOnly: {dctDCT},
	txSetIntra1:  {dctDCT, adstDCT, dctADST, adstADST, idtx, vDCT, hDCT},
	txSetIntra2:  {dctDCT, adstDCT, dctADST, adstADST, idtx},
}

// lumaInterTxTypes is lumaTxTypes for the inter transform sets.
var lumaInterTxTypes = [4][]txType{
	txSetDCTOnly: {dctDCT},
	txSetInter1: {
		dctDCT, adstDCT, dctADST, adstADST, flipADSTDCT, dctFlipADST, flipADSTFlipADST, adstFlipADST,
		flipADSTADST, idtx, vDCT, hDCT, vADST, hADST, vFlipADST, hFlipADST,
	},
	txSetInter2: {
		dctDCT, adstDCT, dctADST, adstADST, flipADSTDCT, dctFlipADST, flipADSTFlipADST, adstFlipADST,
		flipADSTADST, idtx, vDCT, hDCT,
	},
	txSetInter3: {dctDCT, idtx},
}

// txTypes returns the transform types that the current block can code
// the transform block of plane at x4, y4 in units of 4 samples with: the
// types that transform_type() can code for luma, and for chroma the one
// that compute_tx_type() derives.
func (t *tileCoder) txTypes(plane int, txSz txSize, x4, y4 int) []txType {
	if plane > 0 {
		t.chromaTxType[0] = t.computeTxType(plane, txSz, x4, y4)
		return t.chromaTxType[:]
	}
	if t.b.lossless || txSizeSqrUp[txSz] > tx32x32 || t.f.hdr.qindex(t.b.segmentID) == 0 {
		return lumaTxTypes[txSetDCTOnly]
	}
	set := getTxSet(txSz, t.f.hdr.ReducedTxSet, t.b.useIntrabc)
	if t.b.useIntrabc {
		return lumaInterTxTypes[set]
	}
	return lumaTxTypes[set]
}

// computeTxType is compute_tx_type() of Section 5.11.40, which reads the
// type of a luma transform block from TxTypes at blockX, blockY, and of
// a chroma one of a block that uses intra block copy, the only inter
// block of an intra frame, from TxTypes at the luma sample it covers.
func (t *tileCoder) computeTxType(plane int, txSz txSize, blockX, blockY int) txType {
	b := &t.b
	if b.lossless || txSizeSqrUp[txSz] > tx32x32 {
		return dctDCT
	}
	if plane == 0 {
		return t.f.txTypes[t.mi(blockY, blockX)]
	}
	set := getTxSet(txSz, t.f.hdr.ReducedTxSet, b.useIntrabc)
	var typ txType
	if b.useIntrabc {
		x4, y4 := max(b.miCol, blockX<<t.f.subX), max(b.miRow, blockY<<t.f.subY)
		typ = t.f.txTypes[t.mi(y4, x4)]
	} else {
		typ = modeToTxfm[b.uvMode]
	}
	if !isTxTypeInSet(set, typ, b.useIntrabc) {
		return dctDCT
	}
	return typ
}

// setTxTypes sets TxTypes to typ over the luma transform block of size
// txSz at x4, y4, inside the frame.
func (t *tileCoder) setTxTypes(x4, y4 int, txSz txSize, typ txType) {
	f := t.f
	for j := y4; j < min(y4+int(txHeight[txSz])>>2, f.miRows); j++ {
		for i := x4; i < min(x4+int(txWidth[txSz])>>2, f.miCols); i++ {
			f.txTypes[t.mi(j, i)] = typ
		}
	}
}

// txTypeCoding returns how transform_type(), Section 5.11.47, codes the
// type of a luma transform block of size txSz in the current block: the
// table of the types by the value of
// intra_tx_type or inter_tx_type, and its CDF, from the CDF selection
// process of Section 8.3.2 with the CDFs c. It returns a nil table if
// the type is DCT_DCT without being coded.
func (t *tileCoder) txTypeCoding(c *cdfs, txSz txSize) ([]txType, []uint16) {
	b := &t.b
	set := getTxSet(txSz, t.f.hdr.ReducedTxSet, b.useIntrabc)
	// get_qindex( 1, segment_id ) is base_q_idx without segmentation.
	if set == txSetDCTOnly || t.f.hdr.qindex(t.b.segmentID) == 0 {
		return nil, nil
	}
	sqr := txSizeSqr[txSz]
	switch {
	case !b.useIntrabc && set == txSetIntra1:
		return txTypeIntraInv[set], c.intraTxTypeSet1[sqr][b.intraDir()][:]
	case !b.useIntrabc:
		return txTypeIntraInv[set], c.intraTxTypeSet2[sqr][b.intraDir()][:]
	case set == txSetInter1:
		return txTypeInterInv[set], c.interTxTypeSet1[sqr][:]
	case set == txSetInter2:
		return txTypeInterInv[set], c.interTxTypeSet2[:]
	}
	return txTypeInterInv[set], c.interTxTypeSet3[sqr][:]
}

// transformType codes transform_type(), Section 5.11.47: it reads intra_tx_type or inter_tx_type, or
// writes t.wantType.
func (t *tileCoder) transformType(x4, y4 int, txSz txSize) {
	typ := dctDCT
	if inv, cdf := t.txTypeCoding(t.cdf, txSz); inv != nil {
		v := 0
		if t.enc != nil {
			for v < len(inv) && inv[v] != t.wantType {
				v++
			}
		}
		typ = inv[t.symbol(cdf, v)]
	}
	if t.enc != nil && typ != t.wantType {
		panic("av1: encoder chose a transform type the syntax cannot code")
	}
	t.setTxTypes(x4, y4, txSz, typ)
}

// bit codes a literal bit, L(1): it reads one, or writes v, or adds its
// cost to t.bits while the encoder estimates. It returns the bit.
func (t *tileCoder) bit(v bool) bool {
	if t.est {
		t.bits += costScale
		return v
	}
	if t.dec != nil {
		v = t.dec.readBool()
	} else {
		t.enc.writeBool(v)
	}
	if t.trace != nil {
		*t.trace = append(*t.trace, b2i(v))
	}
	return v
}

func abs32i(x int32) int {
	if x < 0 {
		return -int(x)
	}
	return int(x)
}

// eobPtOf returns the eobPt that codes eob, which the coefficient syntax
// of Section 5.11.39 derives eob from: eob itself up to 2, and above it
// the eobPt of the range from 2^(eobPt−2) + 1 to 2^(eobPt−1) that holds
// it.
func eobPtOf(eob int) int {
	if eob <= 2 {
		return eob
	}
	return bitLen(eob-1) + 1
}

// bitLen returns the number of bits of x, 0 for 0.
func bitLen(x int) int {
	if x <= 0 {
		return 0
	}
	return floorLog2(uint32(x)) + 1
}

// coeffs codes coeffs(), Section 5.11.39, for the transform block of
// plane at startX, startY: it reads the coefficients into t.quant, or
// writes t.want, the levels the encoder chose, laid out as Quant, with
// the transform type t.wantType. Either way t.quant ends holding Quant
// and t.planeTxType PlaneTxType. It returns eob.
func (t *tileCoder) coeffs(plane, startX, startY int, txSz txSize) int {
	x4, y4 := startX>>2, startY>>2
	w4, h4 := int(txWidth[txSz])>>2, int(txHeight[txSz])>>2
	txSzCtx := (int(txSizeSqr[txSz]) + int(txSizeSqrUp[txSz]) + 1) >> 1
	ptype := b2i(plane > 0)
	segEob := min(1024, int(txWidth[txSz])*int(txHeight[txSz]))
	if txSz == tx16x64 || txSz == tx64x16 {
		segEob = 512
	}
	quant := t.quant[:segEob]
	clear(quant)
	eob, culLevel, dcCategory := 0, 0, 0

	// The encoder's eob, in the scan of the type it codes.
	var want []int32
	wantEob := 0
	if t.enc != nil {
		want = t.want[:segEob]
		scan := getScan(txSz, t.wantType)
		for c := len(scan) - 1; c >= 0; c-- {
			if want[scan[c]] != 0 {
				wantEob = c + 1
				break
			}
		}
	}

	cdf := &t.cdf.coeff
	allZero := t.symbol(cdf.txbSkip[txSzCtx][t.allZeroCtx(plane, txSz, x4, y4, w4, h4)][:], b2i(wantEob == 0)) == 1
	if allZero {
		if plane == 0 {
			t.setTxTypes(x4, y4, txSz, dctDCT)
		}
	} else {
		if plane == 0 {
			t.transformType(x4, y4, txSz)
		}
		typ := t.computeTxType(plane, txSz, x4, y4)
		t.planeTxType = typ
		if t.enc != nil && typ != t.wantType {
			panic("av1: encoder chose a transform type the block cannot use")
		}
		scan := getScan(txSz, typ)
		class := getTxClass(typ)

		// eob_pt_16 to eob_pt_1024, eob_extra and eob_extra_bit.
		eobMultisize := min(int(txWidthLog2[txSz]), 5) + min(int(txHeightLog2[txSz]), 5) - 4
		ctx := b2i(class != txClass2D)
		var eobCDF []uint16
		switch eobMultisize {
		case 0:
			eobCDF = cdf.eobPt16[ptype][ctx][:]
		case 1:
			eobCDF = cdf.eobPt32[ptype][ctx][:]
		case 2:
			eobCDF = cdf.eobPt64[ptype][ctx][:]
		case 3:
			eobCDF = cdf.eobPt128[ptype][ctx][:]
		case 4:
			eobCDF = cdf.eobPt256[ptype][ctx][:]
		case 5:
			eobCDF = cdf.eobPt512[ptype][:]
		default:
			eobCDF = cdf.eobPt1024[ptype][:]
		}
		eobPt := t.symbol(eobCDF, eobPtOf(wantEob)-1) + 1
		eob = eobPt
		if eobPt >= 2 {
			eob = 1<<(eobPt-2) + 1
		}
		// extra is what the encoder's eob adds to the smallest of its range.
		extra := wantEob - eob
		if eobShift := eobPt - 3; eobShift >= 0 {
			if t.symbol(cdf.eobExtra[txSzCtx][ptype][eobPt-3][:], extra>>eobShift&1) == 1 {
				eob += 1 << eobShift
			}
			for i := 1; i < eobPt-2; i++ {
				eobShift = eobPt - 2 - 1 - i
				if t.bit(extra>>eobShift&1 == 1) {
					eob += 1 << eobShift
				}
			}
		}

		// coeff_base_eob, coeff_base and coeff_br, from the last
		// coefficient back. ctxLevels holds the levels coded so far, at
		// most NUM_BASE_LEVELS + COEFF_BASE_RANGE + 1, which the contexts
		// read, and zeros for the rest of the block and around it.
		adj := adjustedTxSize[txSz]
		bwl, height := int(txWidthLog2[adj]), int(txHeight[adj])
		levels := t.ctxLevels[:(height+ctxPad)*ctxStride]
		clear(levels)
		baseCDF := &cdf.coeffBase[txSzCtx][ptype]
		brCDFs := &cdf.coeffBr[min(txSzCtx, int(tx32x32))][ptype]
		for c := eob - 1; c >= 0; c-- {
			pos := int(scan[c])
			row, col := pos>>bwl, pos&(1<<bwl-1)
			i := row*ctxStride + col
			lv := 0
			if t.enc != nil {
				if lv = abs32i(want[pos]); lv > maxLevel {
					panic("av1: encoder chose a level the syntax cannot code")
				}
			}
			n := (*ctxNeighbours)(levels[i:])
			var level int
			if c == eob-1 {
				ctx := coeffBaseEobCtx(c, bwl, height)
				level = t.symbol(cdf.coeffBaseEob[txSzCtx][ptype][ctx][:], min(lv, 3)-1) + 1
			} else {
				ctx := coeffBaseCtx(n, txSz, class, row, col)
				level = t.symbol(baseCDF[ctx][:], min(lv, 3))
			}
			if level > numBaseLevels {
				brCDF := brCDFs[coeffBrCtx(n, class, row, col)][:]
				for range coeffBaseRange / (brCDFSize - 1) {
					br := t.symbol(brCDF, min(lv-level, brCDFSize-1))
					level += br
					if br < brCDFSize-1 {
						break
					}
				}
			}
			levels[i] = uint8(level)
			quant[pos] = int32(level)
		}

		// dc_sign, sign_bit and the Exp-Golomb code of the levels beyond
		// NUM_BASE_LEVELS + COEFF_BASE_RANGE, in scan order.
		for c := range eob {
			pos := int(scan[c])
			v := int(quant[pos])
			sign := false
			if v != 0 {
				neg := t.enc != nil && want[pos] < 0
				if c == 0 {
					sign = t.symbol(cdf.dcSign[ptype][t.dcSignCtx(plane, x4, y4, w4, h4)][:], b2i(neg)) == 1
				} else {
					sign = t.bit(neg)
				}
			}
			if v > numBaseLevels+coeffBaseRange {
				// x is what the encoder's level adds to v − 1.
				x := 0
				if t.enc != nil {
					x = abs32i(want[pos]) - numBaseLevels - coeffBaseRange
				}
				n := bitLen(x)
				length := 0
				for {
					length++
					if t.bit(length == n) {
						break
					}
					if length == maxGolombLength {
						t.err = FormatError("Exp-Golomb code of a coefficient longer than 20 bits")
						return 0
					}
				}
				x2 := 1
				for i := length - 2; i >= 0; i-- {
					x2 = x2<<1 | b2i(t.bit(x>>i&1 == 1))
				}
				v = x2 + coeffBaseRange + numBaseLevels
			}
			if pos == 0 && v > 0 {
				dcCategory = 2
				if sign {
					dcCategory = 1
				}
			}
			v &= 0xFFFFF
			culLevel += v
			if sign {
				v = -v
			}
			quant[pos] = int32(v)
		}
		culLevel = min(63, culLevel)
	}
	for i := range w4 {
		t.aboveLevel[plane][x4+i] = uint8(culLevel)
		t.aboveDc[plane][x4+i] = uint8(dcCategory)
	}
	for i := range h4 {
		t.leftLevel[plane][y4+i] = uint8(culLevel)
		t.leftDc[plane][y4+i] = uint8(dcCategory)
	}
	if t.levels != nil && !t.est {
		if t.enc != nil {
			*t.levels = append(*t.levels, want...)
		} else {
			*t.levels = append(*t.levels, quant...)
		}
	}
	return eob
}

// contextLimits returns maxX4 and maxY4 of the CDF selection process of
// Section 8.3.2 for plane: the size of the plane in units of 4 samples.
func (t *tileCoder) contextLimits(plane int) (maxX4, maxY4 int) {
	subX, subY := t.f.planeSubsampling(plane)
	return t.f.miCols >> subX, t.f.miRows >> subY
}

// allZeroCtx returns the context of all_zero, Section 8.3.2.
func (t *tileCoder) allZeroCtx(plane int, txSz txSize, x4, y4, w4, h4 int) int {
	maxX4, maxY4 := t.contextLimits(plane)
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	subX, subY := t.f.planeSubsampling(plane)
	bsize := subsampledSize[t.b.miSize][subX][subY]
	bw, bh := blockWidth(bsize), blockHeight(bsize)
	if plane == 0 {
		top, left := 0, 0
		for k := range w4 {
			if x4+k < maxX4 {
				top = max(top, int(t.aboveLevel[plane][x4+k]))
			}
		}
		for k := range h4 {
			if y4+k < maxY4 {
				left = max(left, int(t.leftLevel[plane][y4+k]))
			}
		}
		top, left = min(top, 255), min(left, 255)
		switch {
		case bw == w && bh == h:
			return 0
		case top == 0 && left == 0:
			return 1
		case top == 0 || left == 0:
			return 2 + b2i(max(top, left) > 3)
		case max(top, left) <= 3:
			return 4
		case min(top, left) <= 3:
			return 5
		}
		return 6
	}
	var above, left uint8
	for i := range w4 {
		if x4+i < maxX4 {
			above |= t.aboveLevel[plane][x4+i] | t.aboveDc[plane][x4+i]
		}
	}
	for i := range h4 {
		if y4+i < maxY4 {
			left |= t.leftLevel[plane][y4+i] | t.leftDc[plane][y4+i]
		}
	}
	ctx := 7 + b2i(above != 0) + b2i(left != 0)
	if bw*bh > w*h {
		ctx += 3
	}
	return ctx
}

// coeffBaseEobCtx returns the context of coeff_base_eob, Section 8.3.2,
// for the coefficient at index c of the scan of a transform block of
// height rows of 1 << bwl coefficients.
func coeffBaseEobCtx(c, bwl, height int) int {
	switch {
	case c == 0:
		return 0
	case c <= height<<bwl/8:
		return 1
	case c <= height<<bwl/4:
		return 2
	}
	return 3
}

// ctxPad is the number of rows and of columns of zeros that
// tileCoder.ctxLevels holds below and right of the coefficients of a
// transform block: the farthest coefficient whose level the context of
// coeff_base or coeff_br reads is 4 rows below or 4 columns right of the
// one coded, by Sig_Ref_Diff_Offset of Section 9.3. A neighbour outside
// the block lands on a zero, as get_coeff_base_ctx() and the context of
// coeff_br in Section 8.3.2 count it.
const ctxPad = 4

// ctxStride is the distance between the rows of tileCoder.ctxLevels: the
// widest row of coefficients, 32, and ctxPad zeros. The stride is the
// same for every transform size, so that the offsets of the neighbours
// are constants.
const ctxStride = 32 + ctxPad

// ctxNeighbours holds the levels of the coefficient at the start of it
// and of those that the contexts of coeff_base and coeff_br read, which
// are at most ctxPad rows below it.
type ctxNeighbours [ctxPad*ctxStride + 1]uint8

// coeffBaseCtx returns the context of coeff_base, get_coeff_base_ctx()
// of Section 8.3.2, for the coefficient at row, col of a transform block
// of size txSz and class class, whose neighbours' levels n holds.
//
// The levels summed are those at the offsets of Sig_Ref_Diff_Offset of
// Section 9.3 by class, each capped at 3: right and below for every
// class, and then diagonally below and right, two to the right and two
// below for TX_CLASS_2D, two, three and four to the right for
// TX_CLASS_HORIZ, and two, three and four below for TX_CLASS_VERT.
func coeffBaseCtx(n *ctxNeighbours, txSz txSize, class txClass, row, col int) int {
	mag := min(int(n[1]), 3) + min(int(n[ctxStride]), 3)
	switch class {
	case txClass2D:
		if row == 0 && col == 0 {
			return 0
		}
		mag += min(int(n[ctxStride+1]), 3) + min(int(n[2]), 3) + min(int(n[2*ctxStride]), 3)
		return min((mag+1)>>1, 4) + int(coeffBaseCtxOffset[txSz][min(row, 4)][min(col, 4)])
	case txClassHoriz:
		mag += min(int(n[2]), 3) + min(int(n[3]), 3) + min(int(n[4]), 3)
		return min((mag+1)>>1, 4) + int(coeffBasePosCtxOffset[min(col, 2)])
	}
	mag += min(int(n[2*ctxStride]), 3) + min(int(n[3*ctxStride]), 3) + min(int(n[4*ctxStride]), 3)
	return min((mag+1)>>1, 4) + int(coeffBasePosCtxOffset[min(row, 2)])
}

// coeffBrCtx returns the context of coeff_br, Section 8.3.2, for the
// coefficient at row, col of a transform block of class class, whose
// neighbours' levels n holds.
//
// The levels summed are those at the offsets of
// Mag_Ref_Offset_With_Tx_Class of Section 8.3.2 by class: right and
// below for every class, and then diagonally below and right for
// TX_CLASS_2D, two to the right for TX_CLASS_HORIZ and two below for
// TX_CLASS_VERT. The section caps each at COEFF_BASE_RANGE +
// NUM_BASE_LEVELS + 1, which no level coded so far exceeds.
func coeffBrCtx(n *ctxNeighbours, class txClass, row, col int) int {
	mag := int(n[1]) + int(n[ctxStride])
	switch class {
	case txClass2D:
		mag += int(n[ctxStride+1])
	case txClassHoriz:
		mag += int(n[2])
	default:
		mag += int(n[2*ctxStride])
	}
	mag = min((mag+1)>>1, 6)
	switch {
	case row == 0 && col == 0:
		return mag
	case class == txClass2D && row < 2 && col < 2,
		class == txClassHoriz && col == 0,
		class == txClassVert && row == 0:
		return mag + 7
	}
	return mag + 14
}

// dcSignCtx returns the context of dc_sign, Section 8.3.2.
func (t *tileCoder) dcSignCtx(plane, x4, y4, w4, h4 int) int {
	maxX4, maxY4 := t.contextLimits(plane)
	dcSign := 0
	count := func(sign uint8) {
		switch sign {
		case 1:
			dcSign--
		case 2:
			dcSign++
		}
	}
	for k := range w4 {
		if x4+k < maxX4 {
			count(t.aboveDc[plane][x4+k])
		}
	}
	for k := range h4 {
		if y4+k < maxY4 {
			count(t.leftDc[plane][y4+k])
		}
	}
	switch {
	case dcSign < 0:
		return 1
	case dcSign > 0:
		return 2
	}
	return 0
}

// resetBlockContext is reset_block_context() of Section 5.11.5, for a
// skipped block.
func (t *tileCoder) resetBlockContext() {
	b := &t.b
	bw4, bh4 := int(numW4[b.miSize]), int(numH4[b.miSize])
	for plane := range 1 + 2*b2i(b.hasChroma) {
		subX, subY := t.f.planeSubsampling(plane)
		clear(t.aboveLevel[plane][b.miCol>>subX : (b.miCol+bw4)>>subX])
		clear(t.aboveDc[plane][b.miCol>>subX : (b.miCol+bw4)>>subX])
		clear(t.leftLevel[plane][b.miRow>>subY : (b.miRow+bh4)>>subY])
		clear(t.leftDc[plane][b.miRow>>subY : (b.miRow+bh4)>>subY])
	}
}

// inverseResidual sets residual to the Residual that the reconstruct
// process of Section 7.12.3 adds to the prediction of a transform block
// of plane of size txSz and type typ in the current block, for the
// levels quant, laid out as Quant: their Dequant, with the quantizer
// matrix of the block if it has one, inverse transformed, with the flips
// applied.
func (t *tileCoder) inverseResidual(residual, quant []int32, plane int, txSz txSize, typ txType) {
	f := t.f
	qm := qmatrix(f.hdr, plane, t.b.segmentID, txSz, typ)
	if qm != nil && t.uses != nil {
		t.uses.qmatrix++
	}
	dequantize(t.dequant[:], quant, txSz, t.dcQ[plane], t.acQ[plane], qm, f.bitDepth)
	inverseTransformScratch(&t.inverseScratch, residual, t.dequant[:], txSz, typ, f.bitDepth, t.b.lossless)
}

// reconstruct is the reconstruct process of Section 7.12.3 for the
// transform block of plane at x, y, of size txSz and type typ, whose
// levels t.quant holds: it adds their residual to the prediction in
// CurrFrame.
func (t *tileCoder) reconstruct(plane, x, y int, txSz txSize, typ txType) {
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	res := t.residualBuf[:w*h]
	t.inverseResidual(res, t.quant[:], plane, txSz, typ)
	t.addResidual(plane, x, y, txSz, res)
}

// addResidual adds res, the Residual of the transform block of plane at
// x, y of size txSz, to its prediction in CurrFrame, as the reconstruct
// process of Section 7.12.3 does.
func (t *tileCoder) addResidual(plane, x, y int, txSz txSize, res []int32) {
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	cp := &t.f.cur[plane]
	maxV := int32(1)<<t.f.bitDepth - 1
	for i := range h {
		row := cp.pix[(y+i)*cp.stride+x:][:w]
		for j, r := range res[i*w : (i+1)*w] {
			row[j] = uint16(min(max(int32(row[j])+r, 0), maxV))
		}
	}
}
