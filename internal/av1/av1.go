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

// FormatError reports that the input is not a valid AV1 bitstream, or
// that a header given to a writer could not be read back.
type FormatError string

func (e FormatError) Error() string { return "av1: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid AV1 bitstream that
// uses a feature outside the package's scope.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "av1: unsupported feature: " + string(e) }

// Constants of the AV1 specification, Section 3, that the headers use.
const (
	numRefFrames      = 8  // NUM_REF_FRAMES
	refsPerFrame      = 7  // REFS_PER_FRAME
	totalRefsPerFrame = 8  // TOTAL_REFS_PER_FRAME
	maxSegments       = 8  // MAX_SEGMENTS
	segLvlMax         = 8  // SEG_LVL_MAX
	segLvlAltQ        = 0  // SEG_LVL_ALT_Q
	segLvlAltLFYV     = 1  // SEG_LVL_ALT_LF_Y_V
	segLvlRefFrame    = 5  // SEG_LVL_REF_FRAME
	segLvlSkip        = 6  // SEG_LVL_SKIP
	intraFrame        = 0  // INTRA_FRAME
	lastFrame         = 1  // LAST_FRAME
	last2Frame        = 2  // LAST2_FRAME
	last3Frame        = 3  // LAST3_FRAME
	goldenFrame       = 4  // GOLDEN_FRAME
	bwdrefFrame       = 5  // BWDREF_FRAME
	altref2Frame      = 6  // ALTREF2_FRAME
	altrefFrame       = 7  // ALTREF_FRAME
	maxLoopFilter     = 63 // MAX_LOOP_FILTER
	maxTileWidth      = 4096
	maxTileArea       = 4096 * 2304
	maxTileRows       = 64
	maxTileCols       = 64
	primaryRefNone    = 7 // PRIMARY_REF_NONE

	superresNum       = 8 // SUPERRES_NUM
	superresDenomMin  = 9 // SUPERRES_DENOM_MIN
	superresDenomBits = 3 // SUPERRES_DENOM_BITS

	restorationTileSizeMax = 256 // RESTORATION_TILESIZE_MAX

	selectScreenContentTools = 2 // SELECT_SCREEN_CONTENT_TOOLS
	selectIntegerMV          = 2 // SELECT_INTEGER_MV

	warpedModelPrecBits = 16 // WARPEDMODEL_PREC_BITS
	gmAbsTransBits      = 12 // GM_ABS_TRANS_BITS
	gmAbsTransOnlyBits  = 9  // GM_ABS_TRANS_ONLY_BITS
	gmAbsAlphaBits      = 12 // GM_ABS_ALPHA_BITS
	gmAlphaPrecBits     = 15 // GM_ALPHA_PREC_BITS
	gmTransPrecBits     = 6  // GM_TRANS_PREC_BITS
	gmTransOnlyPrecBits = 3  // GM_TRANS_ONLY_PREC_BITS
)

// Colour code points of Section 6.4.2 that change the color_config
// syntax.
const (
	cpBT709    = 1  // CP_BT_709
	cpUnspec   = 2  // CP_UNSPECIFIED
	tcUnspec   = 2  // TC_UNSPECIFIED
	tcSRGB     = 13 // TC_SRGB
	mcIdentity = 0  // MC_IDENTITY
	mcUnspec   = 2  // MC_UNSPECIFIED
)

// floorLog2 is FloorLog2 of Section 4.7, for x >= 1.
func floorLog2(x uint32) int {
	n := -1
	for x != 0 {
		x >>= 1
		n++
	}
	return n
}

// tileLog2 is tile_log2 of Section 5.9.16: the smallest k for which
// blkSize << k is at least target.
func tileLog2(blkSize, target int) int {
	k := 0
	for blkSize<<k < target {
		k++
	}
	return k
}
