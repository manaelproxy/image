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

// Constants of Section 3 that the upscaling process of Section 7.16
// uses.
const (
	superresFilterBits   = 6                       // SUPERRES_FILTER_BITS
	superresFilterShifts = 1 << superresFilterBits // SUPERRES_FILTER_SHIFTS
	superresFilterTaps   = 8                       // SUPERRES_FILTER_TAPS
	superresFilterOffset = 3                       // SUPERRES_FILTER_OFFSET
	superresScaleBits    = 14                      // SUPERRES_SCALE_BITS
	superresScaleMask    = 1<<14 - 1               // SUPERRES_SCALE_MASK
	superresExtraBits    = 8                       // SUPERRES_EXTRA_BITS
	upscaleFilterBits    = 7                       // FILTER_BITS
)

// upscaleFilter is Upscale_Filter of Section 7.16.
var upscaleFilter = [superresFilterShifts][superresFilterTaps]int32{
	{0, 0, 0, 128, 0, 0, 0, 0}, {0, 0, -1, 128, 2, -1, 0, 0},
	{0, 1, -3, 127, 4, -2, 1, 0}, {0, 1, -4, 127, 6, -3, 1, 0},
	{0, 2, -6, 126, 8, -3, 1, 0}, {0, 2, -7, 125, 11, -4, 1, 0},
	{-1, 2, -8, 125, 13, -5, 2, 0}, {-1, 3, -9, 124, 15, -6, 2, 0},
	{-1, 3, -10, 123, 18, -6, 2, -1}, {-1, 3, -11, 122, 20, -7, 3, -1},
	{-1, 4, -12, 121, 22, -8, 3, -1}, {-1, 4, -13, 120, 25, -9, 3, -1},
	{-1, 4, -14, 118, 28, -9, 3, -1}, {-1, 4, -15, 117, 30, -10, 4, -1},
	{-1, 5, -16, 116, 32, -11, 4, -1}, {-1, 5, -16, 114, 35, -12, 4, -1},
	{-1, 5, -17, 112, 38, -12, 4, -1}, {-1, 5, -18, 111, 40, -13, 5, -1},
	{-1, 5, -18, 109, 43, -14, 5, -1}, {-1, 6, -19, 107, 45, -14, 5, -1},
	{-1, 6, -19, 105, 48, -15, 5, -1}, {-1, 6, -19, 103, 51, -16, 5, -1},
	{-1, 6, -20, 101, 53, -16, 6, -1}, {-1, 6, -20, 99, 56, -17, 6, -1},
	{-1, 6, -20, 97, 58, -17, 6, -1}, {-1, 6, -20, 95, 61, -18, 6, -1},
	{-2, 7, -20, 93, 64, -18, 6, -2}, {-2, 7, -20, 91, 66, -19, 6, -1},
	{-2, 7, -20, 88, 69, -19, 6, -1}, {-2, 7, -20, 86, 71, -19, 6, -1},
	{-2, 7, -20, 84, 74, -20, 7, -2}, {-2, 7, -20, 81, 76, -20, 7, -1},
	{-2, 7, -20, 79, 79, -20, 7, -2}, {-1, 7, -20, 76, 81, -20, 7, -2},
	{-2, 7, -20, 74, 84, -20, 7, -2}, {-1, 6, -19, 71, 86, -20, 7, -2},
	{-1, 6, -19, 69, 88, -20, 7, -2}, {-1, 6, -19, 66, 91, -20, 7, -2},
	{-2, 6, -18, 64, 93, -20, 7, -2}, {-1, 6, -18, 61, 95, -20, 6, -1},
	{-1, 6, -17, 58, 97, -20, 6, -1}, {-1, 6, -17, 56, 99, -20, 6, -1},
	{-1, 6, -16, 53, 101, -20, 6, -1}, {-1, 5, -16, 51, 103, -19, 6, -1},
	{-1, 5, -15, 48, 105, -19, 6, -1}, {-1, 5, -14, 45, 107, -19, 6, -1},
	{-1, 5, -14, 43, 109, -18, 5, -1}, {-1, 5, -13, 40, 111, -18, 5, -1},
	{-1, 4, -12, 38, 112, -17, 5, -1}, {-1, 4, -12, 35, 114, -16, 5, -1},
	{-1, 4, -11, 32, 116, -16, 5, -1}, {-1, 4, -10, 30, 117, -15, 4, -1},
	{-1, 3, -9, 28, 118, -14, 4, -1}, {-1, 3, -9, 25, 120, -13, 4, -1},
	{-1, 3, -8, 22, 121, -12, 4, -1}, {-1, 3, -7, 20, 122, -11, 3, -1},
	{-1, 2, -6, 18, 123, -10, 3, -1}, {0, 2, -6, 15, 124, -9, 3, -1},
	{0, 2, -5, 13, 125, -8, 2, -1}, {0, 1, -4, 11, 125, -7, 2, 0},
	{0, 1, -3, 8, 126, -6, 2, 0}, {0, 1, -3, 6, 127, -4, 1, 0},
	{0, 1, -2, 4, 127, -3, 1, 0}, {0, 0, -1, 2, 128, -1, 0, 0},
}

// superresWidths reports whether the upscaling process of Section 7.16
// widens every plane of a frame whose header is hdr in a sequence with
// color config cc, as the process requires for bitstream conformance:
// the upscaled width of each plane, Round2( UpscaledWidth, subX ), is
// greater than the width it is coded at, Round2( FrameWidth, subX ). It
// is true of a frame without superres, which the process leaves as it
// is.
func superresWidths(cc *ColorConfig, hdr *FrameHeader) bool {
	if !hdr.UseSuperres {
		return true
	}
	if hdr.UpscaledWidth <= hdr.FrameWidth {
		return false
	}
	if cc.MonoChrome || !cc.SubsamplingX {
		return true
	}
	return (hdr.UpscaledWidth+1)>>1 > (hdr.FrameWidth+1)>>1
}

// upscale carries out the upscaling process of Section 7.16 on CurrFrame
// if the frame uses superres, so that each plane becomes upscaledPlaneW,
// Round2( UpscaledWidth, subX ), samples wide. The decode frame wrapup
// process of Section 7.4 upscales both CdefFrame and CurrFrame for loop
// restoration, which reads them both; the package does not apply loop
// restoration yet, so that only CdefFrame, which CurrFrame holds once
// wrapUp has applied CDEF, is upscaled.
func (f *frameState) upscale() {
	if !f.hdr.UseSuperres {
		return
	}
	for p := range f.numPlanes {
		subX, subY := f.planeSubsampling(p)
		f.cur[p] = upscalePlane(&f.cur[p],
			(f.hdr.FrameWidth+subX)>>subX, (f.hdr.UpscaledWidth+subX)>>subX, (f.hdr.FrameHeight+subY)>>subY,
			(f.miCols>>subX)*4-1, f.bitDepth)
	}
}

// upscalePlane returns the plane src, coded downW samples wide, upscaled
// by the loop of Section 7.16 to upW samples, h rows of them, at
// bitDepth. maxX is the largest column of src that the filter reads,
// miW * MI_SIZE - 1, past which it reads that column again, as it reads
// column 0 before the first.
//
// The position of the filter, srcX, depends only on the column of the
// output, so that it is worked out once for each column, and the taps
// are read from a copy of each row padded on both sides with its first
// and last samples rather than clamped one by one.
func upscalePlane(src *plane, downW, upW, h, maxX, bitDepth int) plane {
	stepX := (downW<<superresScaleBits + upW/2) / upW
	err := upW*stepX - downW<<superresScaleBits
	initialSubpelX := (-((upW-downW)<<(superresScaleBits-1))+upW/2)/upW +
		1<<(superresExtraBits-1) - err/2
	initialSubpelX &= superresScaleMask
	// start[x] is the first column that the taps of output column x
	// read, srcXPx - SUPERRES_FILTER_OFFSET, and filter[x] the row of
	// Upscale_Filter, srcXSubpel, that weighs them.
	start := make([]int, upW)
	filter := make([]uint8, upW)
	lo, hi := 0, maxX
	for x := range upW {
		srcX := -(1 << superresScaleBits) + initialSubpelX + x*stepX
		start[x] = srcX>>superresScaleBits - superresFilterOffset
		filter[x] = uint8(srcX & superresScaleMask >> superresExtraBits)
		lo, hi = min(lo, start[x]), max(hi, start[x]+superresFilterTaps-1)
	}
	// row[i] is the sample of column Clip3( 0, maxX, lo + i ).
	row := make([]int32, hi-lo+1)
	out := plane{pix: make([]uint16, upW*h), stride: upW}
	maxV := int32(1)<<bitDepth - 1
	for y := range h {
		in := src.pix[y*src.stride:][:maxX+1]
		for i := range row {
			row[i] = int32(in[min(max(lo+i, 0), maxX)])
		}
		dst := out.pix[y*upW:][:upW]
		for x := range dst {
			taps := row[start[x]-lo:][:superresFilterTaps]
			c := &upscaleFilter[filter[x]]
			sum := taps[0]*c[0] + taps[1]*c[1] + taps[2]*c[2] + taps[3]*c[3] +
				taps[4]*c[4] + taps[5]*c[5] + taps[6]*c[6] + taps[7]*c[7]
			dst[x] = uint16(min(max(round2(sum, upscaleFilterBits), 0), maxV))
		}
	}
	return out
}
