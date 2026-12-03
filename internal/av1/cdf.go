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

// The CDFs that a frame starts with and saves. A frame without a
// primary reference frame starts with the defaults of Section 9.4, and
// one with a primary reference frame with those that the reference frame
// update process of Section 7.20 saved with it, which load_cdfs() loads
// (Section 6.8.2). Each tile adapts a copy of them; once the frame is
// decoded, frame_end_update_cdf() replaces them with those that the tile
// of context_update_tile_id ended with (Sections 7.7 and 8.2.4), unless
// disable_frame_end_update_cdf is set, and the frame saves them in turn.

// loadCDFs returns a copy of the CDFs c that load_cdfs() loads, with the
// count of each set to 0.
func loadCDFs(c *cdfs) *cdfs {
	l := new(cdfs)
	*l = *c
	l.each(func(cdf []uint16) { cdf[len(cdf)-1] = 0 })
	return l
}

// each calls fn with each CDF of c.
func (c *cdfs) each(fn func([]uint16)) {
	for i := range c.intraFrameYMode {
		for j := range c.intraFrameYMode[i] {
			fn(c.intraFrameYMode[i][j][:])
		}
	}
	for i := range c.uvModeCflNotAllowed {
		fn(c.uvModeCflNotAllowed[i][:])
	}
	for i := range c.uvModeCflAllowed {
		fn(c.uvModeCflAllowed[i][:])
	}
	for i := range c.angleDelta {
		fn(c.angleDelta[i][:])
	}
	for i := range c.partitionW8 {
		fn(c.partitionW8[i][:])
	}
	for i := range c.partitionW16 {
		fn(c.partitionW16[i][:])
	}
	for i := range c.partitionW32 {
		fn(c.partitionW32[i][:])
	}
	for i := range c.partitionW64 {
		fn(c.partitionW64[i][:])
	}
	for i := range c.partitionW128 {
		fn(c.partitionW128[i][:])
	}
	for i := range c.skip {
		fn(c.skip[i][:])
	}
	for i := range c.intraTxTypeSet1 {
		for j := range c.intraTxTypeSet1[i] {
			fn(c.intraTxTypeSet1[i][j][:])
		}
	}
	for i := range c.intraTxTypeSet2 {
		for j := range c.intraTxTypeSet2[i] {
			fn(c.intraTxTypeSet2[i][j][:])
		}
	}
	for i := range c.filterIntra {
		fn(c.filterIntra[i][:])
	}
	fn(c.filterIntraMode[:])
	fn(c.cflSign[:])
	for i := range c.cflAlpha {
		fn(c.cflAlpha[i][:])
	}
	fn(c.intrabc[:])
	for i := range c.interTxTypeSet1 {
		fn(c.interTxTypeSet1[i][:])
	}
	fn(c.interTxTypeSet2[:])
	for i := range c.interTxTypeSet3 {
		fn(c.interTxTypeSet3[i][:])
	}
	for i := range c.mv {
		c.mv[i].each(fn)
	}
	for i := range c.yMode {
		fn(c.yMode[i][:])
	}
	for i := range c.isInter {
		fn(c.isInter[i][:])
	}
	for i := range c.compMode {
		fn(c.compMode[i][:])
	}
	for i := range c.skipMode {
		fn(c.skipMode[i][:])
	}
	for i := range c.singleRef {
		for j := range c.singleRef[i] {
			fn(c.singleRef[i][j][:])
		}
	}
	for i := range c.compRefType {
		fn(c.compRefType[i][:])
	}
	for i := range c.uniCompRef {
		for j := range c.uniCompRef[i] {
			fn(c.uniCompRef[i][j][:])
		}
	}
	for i := range c.compRef {
		for j := range c.compRef[i] {
			fn(c.compRef[i][j][:])
		}
	}
	for i := range c.compBwdRef {
		for j := range c.compBwdRef[i] {
			fn(c.compBwdRef[i][j][:])
		}
	}
	for i := range c.compoundMode {
		fn(c.compoundMode[i][:])
	}
	for i := range c.compGroupIdx {
		fn(c.compGroupIdx[i][:])
	}
	for i := range c.compoundIdx {
		fn(c.compoundIdx[i][:])
	}
	for i := range c.compoundType {
		fn(c.compoundType[i][:])
	}
	for i := range c.wedgeIndex {
		fn(c.wedgeIndex[i][:])
	}
	for i := range c.newMV {
		fn(c.newMV[i][:])
	}
	for i := range c.zeroMV {
		fn(c.zeroMV[i][:])
	}
	for i := range c.refMV {
		fn(c.refMV[i][:])
	}
	for i := range c.drlMode {
		fn(c.drlMode[i][:])
	}
	for i := range c.interpFilter {
		fn(c.interpFilter[i][:])
	}
	for i := range c.motionMode {
		fn(c.motionMode[i][:])
	}
	for i := range c.useOBMC {
		fn(c.useOBMC[i][:])
	}
	for i := range c.interIntra {
		fn(c.interIntra[i][:])
	}
	for i := range c.interIntraMode {
		fn(c.interIntraMode[i][:])
	}
	for i := range c.wedgeInterIntra {
		fn(c.wedgeInterIntra[i][:])
	}
	for i := range c.segmentIDPredicted {
		fn(c.segmentIDPredicted[i][:])
	}
	for i := range c.paletteYMode {
		for j := range c.paletteYMode[i] {
			fn(c.paletteYMode[i][j][:])
		}
	}
	for i := range c.paletteUVMode {
		fn(c.paletteUVMode[i][:])
	}
	for i := range c.paletteYSize {
		fn(c.paletteYSize[i][:])
	}
	for i := range c.paletteUVSize {
		fn(c.paletteUVSize[i][:])
	}
	for i := range c.paletteSize2Y {
		fn(c.paletteSize2Y[i][:])
	}
	for i := range c.paletteSize3Y {
		fn(c.paletteSize3Y[i][:])
	}
	for i := range c.paletteSize4Y {
		fn(c.paletteSize4Y[i][:])
	}
	for i := range c.paletteSize5Y {
		fn(c.paletteSize5Y[i][:])
	}
	for i := range c.paletteSize6Y {
		fn(c.paletteSize6Y[i][:])
	}
	for i := range c.paletteSize7Y {
		fn(c.paletteSize7Y[i][:])
	}
	for i := range c.paletteSize8Y {
		fn(c.paletteSize8Y[i][:])
	}
	for i := range c.paletteSize2UV {
		fn(c.paletteSize2UV[i][:])
	}
	for i := range c.paletteSize3UV {
		fn(c.paletteSize3UV[i][:])
	}
	for i := range c.paletteSize4UV {
		fn(c.paletteSize4UV[i][:])
	}
	for i := range c.paletteSize5UV {
		fn(c.paletteSize5UV[i][:])
	}
	for i := range c.paletteSize6UV {
		fn(c.paletteSize6UV[i][:])
	}
	for i := range c.paletteSize7UV {
		fn(c.paletteSize7UV[i][:])
	}
	for i := range c.paletteSize8UV {
		fn(c.paletteSize8UV[i][:])
	}
	for i := range c.segmentID {
		fn(c.segmentID[i][:])
	}
	fn(c.deltaQ[:])
	fn(c.deltaLF[:])
	for i := range c.deltaLFMulti {
		fn(c.deltaLFMulti[i][:])
	}
	for i := range c.tx8x8 {
		fn(c.tx8x8[i][:])
	}
	for i := range c.tx16x16 {
		fn(c.tx16x16[i][:])
	}
	for i := range c.tx32x32 {
		fn(c.tx32x32[i][:])
	}
	for i := range c.tx64x64 {
		fn(c.tx64x64[i][:])
	}
	for i := range c.txfmSplit {
		fn(c.txfmSplit[i][:])
	}
	fn(c.useWiener[:])
	fn(c.useSgrproj[:])
	fn(c.restorationType[:])
	c.coeff.each(fn)
}

// each calls fn with each CDF of c.
func (c *mvCDFs) each(fn func([]uint16)) {
	fn(c.joint[:])
	for i := range c.sign {
		fn(c.sign[i][:])
	}
	for i := range c.class {
		fn(c.class[i][:])
	}
	for i := range c.class0Bit {
		fn(c.class0Bit[i][:])
	}
	for i := range c.class0Fr {
		for j := range c.class0Fr[i] {
			fn(c.class0Fr[i][j][:])
		}
	}
	for i := range c.class0Hp {
		fn(c.class0Hp[i][:])
	}
	for i := range c.fr {
		fn(c.fr[i][:])
	}
	for i := range c.hp {
		fn(c.hp[i][:])
	}
	for i := range c.bit {
		for j := range c.bit[i] {
			fn(c.bit[i][j][:])
		}
	}
}

// each calls fn with each CDF of c.
func (c *coeffCDFs) each(fn func([]uint16)) {
	for i := range c.txbSkip {
		for j := range c.txbSkip[i] {
			fn(c.txbSkip[i][j][:])
		}
	}
	for i := range c.eobPt16 {
		for j := range c.eobPt16[i] {
			fn(c.eobPt16[i][j][:])
		}
	}
	for i := range c.eobPt32 {
		for j := range c.eobPt32[i] {
			fn(c.eobPt32[i][j][:])
		}
	}
	for i := range c.eobPt64 {
		for j := range c.eobPt64[i] {
			fn(c.eobPt64[i][j][:])
		}
	}
	for i := range c.eobPt128 {
		for j := range c.eobPt128[i] {
			fn(c.eobPt128[i][j][:])
		}
	}
	for i := range c.eobPt256 {
		for j := range c.eobPt256[i] {
			fn(c.eobPt256[i][j][:])
		}
	}
	for i := range c.eobPt512 {
		fn(c.eobPt512[i][:])
	}
	for i := range c.eobPt1024 {
		fn(c.eobPt1024[i][:])
	}
	for i := range c.eobExtra {
		for j := range c.eobExtra[i] {
			for k := range c.eobExtra[i][j] {
				fn(c.eobExtra[i][j][k][:])
			}
		}
	}
	for i := range c.dcSign {
		for j := range c.dcSign[i] {
			fn(c.dcSign[i][j][:])
		}
	}
	for i := range c.coeffBaseEob {
		for j := range c.coeffBaseEob[i] {
			for k := range c.coeffBaseEob[i][j] {
				fn(c.coeffBaseEob[i][j][k][:])
			}
		}
	}
	for i := range c.coeffBase {
		for j := range c.coeffBase[i] {
			for k := range c.coeffBase[i][j] {
				fn(c.coeffBase[i][j][k][:])
			}
		}
	}
	for i := range c.coeffBr {
		for j := range c.coeffBr[i] {
			for k := range c.coeffBr[i][j] {
				fn(c.coeffBr[i][j][k][:])
			}
		}
	}
}
