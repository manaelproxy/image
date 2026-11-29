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

package vp8

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"io"
)

// FormatError reports that the input is not a VP8 key frame that a WebP
// image can hold.
type FormatError string

func (e FormatError) Error() string { return "vp8: invalid format: " + string(e) }

// errUnexpectedEOF is returned for a frame that ends before the data its
// header or its partitions need.
var errUnexpectedEOF = io.ErrUnexpectedEOF

// headerSize is the size of the uncompressed data chunk of a key frame,
// RFC 6386, Section 9.1: the 3-byte frame tag, the 3-byte start code and
// the two 16-bit dimensions.
const headerSize = 10

// maxPartitions is the largest number of token partitions, RFC 6386,
// Section 9.5.
const maxPartitions = 8

// readHeader checks the uncompressed data chunk of RFC 6386, Section 9.1,
// and returns the frame size and the size of the first partition. The
// frame must be a key frame, which is what a WebP image holds (RFC 9649,
// Section 2.1), and one that is shown, since it is the whole image, of a
// version that RFC 6386 defines.
func readHeader(data []byte) (width, height, firstPartSize int, err error) {
	if len(data) < headerSize {
		return 0, 0, 0, errUnexpectedEOF
	}
	tag := uint32(data[0]) | uint32(data[1])<<8 | uint32(data[2])<<16
	if tag&1 != 0 {
		return 0, 0, 0, FormatError("not a key frame")
	}
	// Versions 0 to 3 select the interpolation filter of inter
	// prediction, which a key frame does not use, and a loop filter that
	// only an encoder heeds: decoding follows the frame header, Section
	// 9.1. Other versions are reserved.
	if version := tag >> 1 & 7; version > 3 {
		return 0, 0, 0, FormatError(fmt.Sprintf("reserved version %d", version))
	}
	if tag>>4&1 == 0 {
		return 0, 0, 0, FormatError("frame is not shown")
	}
	if data[3] != 0x9d || data[4] != 0x01 || data[5] != 0x2a {
		return 0, 0, 0, FormatError("missing start code")
	}
	// The top two bits of each dimension are an upscaling hint, which
	// does not affect decoding.
	width = int(binary.LittleEndian.Uint16(data[6:]) & MaxDimension)
	height = int(binary.LittleEndian.Uint16(data[8:]) & MaxDimension)
	if width == 0 || height == 0 {
		return 0, 0, 0, FormatError(fmt.Sprintf("frame size %dx%d is empty", width, height))
	}
	return width, height, int(tag >> 5), nil
}

// DecodeConfig returns the colour model, color.YCbCrModel, and the
// dimensions of the VP8 key frame data, the payload of a 'VP8 ' chunk,
// from its uncompressed data chunk, RFC 6386, Section 9.1. It reads only
// those 10 bytes.
func DecodeConfig(data []byte) (image.Config, error) {
	w, h, _, err := readHeader(data)
	if err != nil {
		return image.Config{}, err
	}
	return image.Config{ColorModel: color.YCbCrModel, Width: w, Height: h}, nil
}

// Decode decodes the VP8 key frame data, the payload of a 'VP8 ' chunk, as
// RFC 6386 specifies, and returns the frame as a 4:2:0 *image.YCbCr of the
// size in its header. Bytes after the last partition are ignored.
//
// A frame that ends early returns io.ErrUnexpectedEOF, and one that is
// not a shown key frame, or is otherwise malformed, a FormatError. Memory
// use is bounded by the frame size in the header: 1.5 bytes per pixel of
// the frame rounded up to whole macroblocks, and 21 bytes per macroblock.
// The pixels are allocated only once every macroblock header has been
// read, and each header takes more than a bit of the first partition, so
// memory use also stays within a constant multiple of the data.
func Decode(data []byte) (*image.YCbCr, error) {
	w, h, firstPartSize, err := readHeader(data)
	if err != nil {
		return nil, err
	}
	d := &decoder{width: w, height: h, mbw: (w + 15) / 16, mbh: (h + 15) / 16}
	if err := d.decode(data[headerSize:], firstPartSize); err != nil {
		return nil, err
	}
	return &image.YCbCr{
		Y:              d.y,
		Cb:             d.u,
		Cr:             d.v,
		YStride:        d.yStride,
		CStride:        d.uvStride,
		SubsampleRatio: image.YCbCrSubsampleRatio420,
		Rect:           image.Rect(0, 0, w, h),
	}, nil
}

// mbInfo is what the first partition says about a macroblock, RFC 6386,
// Section 19.3, and what decoding its residual adds for the loop filter.
type mbInfo struct {
	yMode, uvMode uint8
	segment       uint8
	// skip is mb_skip_coeff: the macroblock has no residual data.
	skip bool
	// inner is set when the edges between the subblocks of the
	// macroblock are loop filtered, RFC 6386, Section 15.
	inner bool
	// bModes holds the subblock modes of a B_PRED macroblock, raster
	// order.
	bModes [16]uint8
}

// dequant holds the dequantization factors of a segment, RFC 6386,
// Section 14.1, for Y, Y2 and chroma blocks, each for DC and for AC
// coefficients.
type dequant struct {
	y, y2, uv [2]int32
}

// decoder holds the state of decoding one frame.
type decoder struct {
	width, height int
	mbw, mbh      int // The frame size in macroblocks.

	fp     boolDecoder // The first partition.
	parts  [maxPartitions]boolDecoder
	nParts int

	segmentEnabled bool
	segmentMap     bool // update_mb_segmentation_map.
	segmentProbs   [3]uint8
	// filterLevels is the base loop filter level of each segment, before
	// the deltas of loop_filter_adj_enable, Section 9.3; without
	// segmentation only index 0 is used.
	filterLevels [4]int

	simpleFilter bool
	filterLevel  int
	sharpness    int
	// refDelta and modeDelta are the deltas of mb_lf_adjustments that
	// apply to a key frame, Section 9.4: for intra prediction, and for
	// B_PRED. They are 0 when the adjustments are disabled.
	refDelta, modeDelta int

	dequant [4]dequant

	tokenProbs  tokenProbTable
	skipEnabled bool
	skipProb    uint8

	mbs []mbInfo

	// y, u and v are the reconstructed planes, which cover whole
	// macroblocks.
	y, u, v           []uint8
	yStride, uvStride int
}

// decode decodes the frame from data, which follows the uncompressed data
// chunk.
func (d *decoder) decode(data []byte, firstPartSize int) error {
	if firstPartSize > len(data) {
		return errUnexpectedEOF
	}
	first, rest := data[:firstPartSize], data[firstPartSize:]
	d.fp.init(first)
	if err := d.readFrameHeader(rest); err != nil {
		return err
	}
	if d.fp.eof {
		return errUnexpectedEOF
	}
	// A macroblock header codes its luma and chroma modes with fixed
	// probabilities, Sections 11.2 and 11.4, and the likeliest first
	// decision of either tree, at probability 145/256 or 142/256, is
	// taken with a probability below 0.57 after the rounding of Section
	// 7.3: every header needs more than 1.6 bits of the first partition.
	// One with fewer bits than the frame has macroblocks ends before the
	// last of them.
	n := d.mbw * d.mbh
	if n > 8*len(first) {
		return errUnexpectedEOF
	}
	d.mbs = make([]mbInfo, n)
	d.readModes()
	if d.fp.eof {
		return errUnexpectedEOF
	}

	d.yStride, d.uvStride = 16*d.mbw, 8*d.mbw
	d.y = make([]uint8, d.yStride*16*d.mbh)
	d.u = make([]uint8, d.uvStride*8*d.mbh)
	d.v = make([]uint8, d.uvStride*8*d.mbh)
	if err := d.reconstructFrame(); err != nil {
		return err
	}
	if d.filterLevel != 0 {
		d.loopFilter()
	}
	return nil
}

// readFrameHeader reads the frame header of a key frame from the first
// partition, RFC 6386, Section 19.2, and sets up the token partitions,
// which rest begins with.
func (d *decoder) readFrameHeader(rest []byte) error {
	fp := &d.fp
	// color_space and clamping_type, Section 9.2. Colour space 1 is
	// reserved; it is decoded as 0, as dwebp does, since it has no other
	// defined meaning. Clamping is always done, which a frame that does
	// not need it cannot tell apart.
	fp.readLiteral(2)

	// update_segmentation(), Section 9.3. Feature data that a key frame
	// does not send is 0, as deltas: the reference decoder, which RFC
	// 6386, Section 1, makes the definition of the format, clears the
	// segment header of every key frame.
	var quant, filter [4]int
	absolute := false
	d.segmentProbs = [3]uint8{defaultSegmentProb, defaultSegmentProb, defaultSegmentProb}
	d.segmentEnabled = fp.readBool(128)
	if d.segmentEnabled {
		d.segmentMap = fp.readBool(128)
		if fp.readBool(128) { // update_segment_feature_data.
			// segment_feature_mode is 1 for absolute values and 0 for
			// deltas, Section 19.2 (the description in Section 9.3
			// has them the other way round; the reference decoder
			// agrees with Section 19.2).
			absolute = fp.readBool(128)
			for i := range quant {
				quant[i] = fp.readOptionalSigned(7)
			}
			for i := range filter {
				filter[i] = fp.readOptionalSigned(6)
			}
		}
		if d.segmentMap {
			for i := range d.segmentProbs {
				if fp.readBool(128) {
					d.segmentProbs[i] = uint8(fp.readLiteral(8))
				}
			}
		}
	}

	// The loop filter, Section 9.4, and mb_lf_adjustments(). Of the
	// deltas, only those for intra prediction (ref_frame 0) and for
	// B_PRED (mode 0) apply to a key frame.
	d.simpleFilter = fp.readBool(128)
	d.filterLevel = fp.readLiteral(6)
	d.sharpness = fp.readLiteral(3)
	if fp.readBool(128) { // loop_filter_adj_enable.
		if fp.readBool(128) { // mode_ref_lf_delta_update.
			var ref, mode [4]int
			for i := range ref {
				ref[i] = fp.readOptionalSigned(6)
			}
			for i := range mode {
				mode[i] = fp.readOptionalSigned(6)
			}
			d.refDelta, d.modeDelta = ref[0], mode[0]
		}
	}
	for i := range d.filterLevels {
		level := d.filterLevel
		if d.segmentEnabled {
			if absolute {
				level = filter[i]
			} else {
				level += filter[i]
			}
		}
		d.filterLevels[i] = level
	}

	// log2_nbr_of_dct_partitions, Section 9.5.
	d.nParts = 1 << fp.readLiteral(2)
	if err := d.initPartitions(rest); err != nil {
		return err
	}

	// quant_indices(), Section 9.6, and the factors of Section 14.1.
	q := fp.readLiteral(7)
	var deltas [5]int // y_dc, y2_dc, y2_ac, uv_dc, uv_ac.
	for i := range deltas {
		deltas[i] = fp.readOptionalSigned(4)
	}
	for i := range d.dequant {
		qi := q
		if d.segmentEnabled {
			if absolute {
				qi = quant[i]
			} else {
				qi += quant[i]
			}
		}
		d.dequant[i] = dequantFor(qi, deltas)
	}

	fp.readBool(128) // refresh_entropy_probs, which concerns later frames.

	// token_prob_update(), Section 13.4, on the defaults of Section 13.5.
	d.tokenProbs = defaultCoeffProbs
	for t := range numBlockTypes {
		for b := range numBands {
			for c := range numContexts {
				for n := range numTokenProbs {
					if fp.readBool(coeffUpdateProbs[t][b][c][n]) {
						d.tokenProbs[t][b][c][n] = uint8(fp.readLiteral(8))
					}
				}
			}
		}
	}

	d.skipEnabled = fp.readBool(128) // mb_no_skip_coeff.
	if d.skipEnabled {
		d.skipProb = uint8(fp.readLiteral(8))
	}
	return nil
}

// dequantFor returns the dequantization factors for quantizer index q and
// the deltas of the other five indices, RFC 6386, Section 14.1, as the
// reference decoder computes them: each index is clamped to 0 to 127 only
// once its delta is added.
func dequantFor(q int, deltas [5]int) dequant {
	dc := func(i int) int32 { return dcQLookup[min(max(i, 0), 127)] }
	ac := func(i int) int32 { return acQLookup[min(max(i, 0), 127)] }
	return dequant{
		y:  [2]int32{dc(q + deltas[0]), ac(q)},
		y2: [2]int32{2 * dc(q+deltas[1]), max(ac(q+deltas[2])*155/100, 8)},
		uv: [2]int32{min(dc(q+deltas[3]), 132), ac(q + deltas[4])},
	}
}

// initPartitions sets up the token partitions from rest, which begins
// with the sizes of all of them but the last, 3 bytes each, RFC 6386,
// Section 9.5. A size beyond the data means that the frame was cut short.
func (d *decoder) initPartitions(rest []byte) error {
	sizes := 3 * (d.nParts - 1)
	if len(rest) < sizes {
		return errUnexpectedEOF
	}
	sizeData, rest := rest[:sizes], rest[sizes:]
	for i := range d.nParts - 1 {
		n := int(sizeData[3*i]) | int(sizeData[3*i+1])<<8 | int(sizeData[3*i+2])<<16
		if n > len(rest) {
			return errUnexpectedEOF
		}
		d.parts[i].init(rest[:n])
		rest = rest[n:]
	}
	d.parts[d.nParts-1].init(rest)
	return nil
}

// readModes reads the macroblock headers of the first partition, RFC
// 6386, Section 19.3, in raster order. The subblock modes of B_PRED
// macroblocks are coded in the context of the subblocks above and to the
// left, Section 11.3, for which every other macroblock, and the outside
// of the frame, counts as the subblock mode its luma mode implies.
func (d *decoder) readModes() {
	fp := &d.fp
	above := make([]uint8, 4*d.mbw) // Initially B_DC_PRED.
	for mby := range d.mbh {
		var left [4]uint8
		for mbx := range d.mbw {
			mb := &d.mbs[mby*d.mbw+mbx]
			if d.segmentMap {
				// mb_segment_tree, Section 10.
				if !fp.readBool(d.segmentProbs[0]) {
					mb.segment = btou8(fp.readBool(d.segmentProbs[1]))
				} else {
					mb.segment = 2 + btou8(fp.readBool(d.segmentProbs[2]))
				}
			}
			if d.skipEnabled {
				mb.skip = fp.readBool(d.skipProb)
			}
			a := above[4*mbx : 4*mbx+4]
			mb.yMode = readKFYMode(fp)
			if mb.yMode == predB {
				for i := range mb.bModes {
					m := readBMode(fp, &kfBModeProbs[a[i%4]][left[i/4]])
					mb.bModes[i] = m
					a[i%4], left[i/4] = m, m
				}
			} else {
				m := impliedBMode[mb.yMode]
				for i := range 4 {
					a[i], left[i] = m, m
				}
			}
			mb.uvMode = readUVMode(fp)
		}
	}
}

func btou8(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}

// readKFYMode reads a luma mode with kf_ymode_tree, RFC 6386, Section
// 11.2: B_PRED is "0", DC_PRED "100", V_PRED "101", H_PRED "110" and
// TM_PRED "111".
func readKFYMode(d *boolDecoder) uint8 {
	if !d.readBool(kfYModeProbs[0]) {
		return predB
	}
	if !d.readBool(kfYModeProbs[1]) {
		if !d.readBool(kfYModeProbs[2]) {
			return predDC
		}
		return predV
	}
	if !d.readBool(kfYModeProbs[3]) {
		return predH
	}
	return predTM
}

// readUVMode reads a chroma mode with uv_mode_tree, RFC 6386, Section
// 11.4: DC_PRED is "0", V_PRED "10", H_PRED "110" and TM_PRED "111".
func readUVMode(d *boolDecoder) uint8 {
	if !d.readBool(kfUVModeProbs[0]) {
		return predDC
	}
	if !d.readBool(kfUVModeProbs[1]) {
		return predV
	}
	if !d.readBool(kfUVModeProbs[2]) {
		return predH
	}
	return predTM
}

// readBMode reads a subblock mode with bmode_tree, RFC 6386, Section 11.2,
// whose node probabilities p are listed in the order of the tree's even
// indices.
func readBMode(d *boolDecoder, p *[numBModes - 1]uint8) uint8 {
	if !d.readBool(p[0]) {
		return bDC
	}
	if !d.readBool(p[1]) {
		return bTM
	}
	if !d.readBool(p[2]) {
		return bVE
	}
	if !d.readBool(p[3]) {
		if !d.readBool(p[4]) {
			return bHE
		}
		if !d.readBool(p[5]) {
			return bRD
		}
		return bVR
	}
	if !d.readBool(p[6]) {
		return bLD
	}
	if !d.readBool(p[7]) {
		return bVL
	}
	if !d.readBool(p[8]) {
		return bHD
	}
	return bHU
}
