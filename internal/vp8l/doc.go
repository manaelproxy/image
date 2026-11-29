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

// Package vp8l implements the WebP lossless (VP8L) bitstream, RFC 9649,
// Section 3: an encoder, whose output the webp package wraps in a RIFF
// container, and a decoder. EncodeAlpha and DecodeAlpha code the alpha
// channel of a lossy image the same way, as an image-stream without the
// header, for an 'ALPH' chunk.
//
// # Decoding
//
// Decode carries out the decoding process of Section 3 on the payload of a
// 'VP8L' chunk, and returns an *image.NRGBA. The decoder takes untrusted
// input: a malformed stream returns a FormatError and a truncated one
// io.ErrUnexpectedEOF, and neither may make it panic or loop. Every
// allocation is sized by the image dimensions from the header, at most
// 16384 × 16384, or by a field that has been checked against them, against
// a limit of the format or against the bits left in the stream:
//
//   - The image buffer, 4 bytes per pixel, is allocated only once the
//     transforms and prefix codes have been read, and the subresolution
//     images are smaller than the image they describe.
//   - Each transform may appear once (Section 3.5), the color table holds
//     at most 256 entries (Section 3.5.4), and the color cache at most
//     2048 (Section 3.6.2.3).
//   - The number of prefix code groups, up to 65536 from a single pixel of
//     the entropy image (Section 3.7.2.2.2), is checked against the bits
//     left, since each group takes at least 20 bits. Decoding tables are
//     built only for the groups the entropy image uses, and their total
//     size is limited to one entry per pixel plus a fixed amount; a stream
//     beyond it returns an UnsupportedError.
//   - Code lengths are read at most up to the size of their alphabet, and
//     must describe a complete prefix code (Section 3.7.2.1).
//
// Two values that Section 3 leaves undefined are decoded as the reference
// decoder, dwebp, decodes them, so that a file libwebp reads is not
// rejected: a predictor mode is the low four bits of its green, and modes
// 14 and 15 predict as mode 0 does (Section 3.5.1), and a simple code
// length code symbol outside its alphabet is ignored (Section 3.7.2.1.1).
// golang.org/x/image/vp8l rejects the second and decodes modes 14 and 15
// differently.
//
// The decoding tables resolve 8 bits at a time, and the image is kept in
// the byte order of image.NRGBA throughout, so that it needs no
// conversion.
//
// # Encoding
//
// The encoder aims at correct, conformant output with straightforward
// choices:
//
//   - The transforms and their block sizes are chosen by an estimate of
//     the bits of the result: the Shannon entropy of each channel, which
//     the prefix codes come close to (see planTransforms). Each block of
//     the predictor transform takes the mode whose residuals take the
//     fewest bits by the histograms of the blocks before it, whatever the
//     modes of other blocks, and each color transform element is fitted
//     to its block by the magnitude of the transformed values. The block
//     sizes of both are searched from 4 × 4 up, and subtract green and
//     each of the two transforms are applied only if they lower the
//     estimate. PATENTS.md explains why the choices stop there. An image of at most 256 colours is also
//     coded with the color indexing transform alone, with pixel bundling
//     for 16 colours or fewer, and the smaller result is kept.
//   - Backward references come from a single greedy pass over hash chains;
//     see backwardReferences for how the search keeps clear of the encoder
//     patents described in PATENTS.md.
//   - The color cache size is chosen by the exact size of the coded
//     result with a single prefix code group. The ARGB image is then
//     divided into equal tiles, up to 4 × 4, each with a group of its
//     own, if that makes the coded result smaller: the search adds a tile
//     across or down while the exact size falls, and a block's group
//     depends on its position alone (see chooseEntropyImage and
//     PATENTS.md). The codes are length-limited canonical Huffman codes.
//
// Searching further, for example applying the predictor transform to
// color indices, is left for later work on compression.
package vp8l
