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

// Package vp8 implements the VP8 key frames that hold the lossy bitstream
// of WebP, RFC 6386: a decoder, and an encoder whose output the webp
// package wraps in the RIFF container of RFC 9649.
//
// The package is internal, for manael.org/x/image/webp, which also codes
// alpha separately. A frame here is the payload of a 'VP8 ' chunk.
//
// # Decoding
//
// Decode carries out the decoding process of RFC 6386 on a key frame: the
// boolean entropy decoder (Section 7), the frame header and the token
// partitions (Sections 9 and 19), the macroblock modes (Section 11), the
// tokens and their dequantization (Sections 13 and 14.1), the inverse
// WHT and DCT (Section 14), intra prediction (Section 12) and the loop
// filters (Section 15), and returns an *image.YCbCr. Where the narrative
// and the reference decoder of Section 20 differ, the reference decoder
// is followed, as Section 1 directs.
//
// The decoder takes untrusted input. A frame that is not a key frame,
// which is what a WebP image holds (RFC 9649, Section 2.1), or is not
// shown, or has a reserved version, or whose uncompressed header is
// otherwise malformed, returns a FormatError. Every other
// field decodes to something, so a frame is otherwise malformed only by
// ending early: one whose partitions are shorter than their sizes, or
// that needs bits past the end of a partition, returns
// io.ErrUnexpectedEOF. Neither may make it panic or loop, and every
// allocation is sized by the frame size from the header, at most 16383 ×
// 16383, after a check against the data present:
//
//   - The macroblock headers are read from the first partition before
//     anything else is allocated for them, and only if the partition
//     holds at least a bit for each, since each takes more than that.
//   - The frame is allocated once every header has been read, so a
//     frame cut short in its first partition is rejected first. Its
//     residual cannot bound it, since a skipped macroblock has none.
//
// Two values are decoded as the reference decoder decodes them, which
// dwebp does not: feature data that segmentation does not send is zero
// deltas, as for any key frame, not absolute zeros; and a segment's loop
// filter level is clamped to 0 to 63 both before and after the deltas of
// loop_filter_adj_enable, where dwebp clamps only the sum. The reserved
// colour space 1 is decoded as 0, as dwebp decodes it.
//
// # Encoding
//
// The encoder writes frames that any decoder following RFC 6386
// reconstructs exactly as the encoder itself does. It is deliberately
// simple. Its choices are made one block at a time by a rate-distortion
// cost, the squared error of the reconstruction plus a multiple of the
// estimated bits: the luma of every macroblock takes whichever costs least
// of the four 16x16 modes and B_PRED, with 16 subblocks each taking the
// subblock mode that costs least of the few whose predictions cost least;
// the chroma takes the 8x8 mode that costs least; and the level of each
// coefficient is lowered from the dead-zone quantizer's where that costs
// less. The quantizer and the loop filter level are uniform over the
// frame, and the token probabilities are adapted to the frame.
// Segmentation and rate control are left for later.
//
// Alpha is not part of a VP8 frame, but the encoder reads it to spend
// nothing on the colour of fully transparent pixels and to keep that
// colour from bleeding into the visible pixels beside them.
package vp8
