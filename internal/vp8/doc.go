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

// Package vp8 implements a VP8 key frame encoder for the lossy bitstream
// of WebP, from RFC 6386.
//
// RFC 6386 specifies the decoding process; the encoder writes frames that
// any decoder following it reconstructs exactly as the encoder itself
// does. The encoder is deliberately simple: every macroblock uses one of
// the four whole-macroblock intra prediction modes, chosen by squared
// error; the quantizer and the loop filter level are uniform over the
// frame; and the token probabilities are adapted to the frame. Better
// mode decision, B_PRED subblock prediction, segmentation and rate
// control are left for later.
//
// Alpha is not part of a VP8 frame, but the encoder reads it to spend
// nothing on the colour of fully transparent pixels and to keep that
// colour from bleeding into the visible pixels beside them.
//
// The package is internal, for manael.org/x/image/webp, which is to wrap
// the frames in the RIFF container of RFC 9649 and code alpha separately.
package vp8
