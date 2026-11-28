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

// Package vp8l implements a WebP lossless (VP8L) bitstream encoder, RFC
// 9649, Section 3. The webp package wraps its output in a RIFF container.
// EncodeAlpha codes the alpha channel of a lossy image the same way, as an
// image-stream without the header, for an 'ALPH' chunk.
//
// The encoder aims at correct, conformant output with straightforward
// choices:
//
//   - The image is coded with the subtract green, predictor and color
//     transforms, with one predictor mode per 16 × 16 block and one color
//     transform element per 32 × 32 block. An image of at most 256 colours
//     is also coded with the color indexing transform alone, with pixel
//     bundling for 16 colours or fewer, and the smaller result is kept.
//   - Backward references come from a single greedy pass over hash chains;
//     see backwardReferences for how the search keeps clear of the encoder
//     patents described in PATENTS.md.
//   - The color cache size is chosen by the exact size of the coded
//     result, and every image uses a single prefix code group, with
//     length-limited canonical Huffman codes.
//
// Searching further, for example over transform combinations, block
// sizes or several prefix code groups, is left for later work on
// compression.
package vp8l
