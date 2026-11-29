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

// Package alph decodes and encodes the alpha channel of a lossy WebP
// image, the payload of an 'ALPH' chunk, RFC 9649, Section 2.7.1.2.
//
// # Decoding
//
// Decode reads the header byte, decodes the raw values or the VP8L
// image-stream that holds them, and undoes the filtering method, for the
// size of the VP8 frame that the chunk accompanies. Combine joins the
// plane to that frame as an *image.NYCbCrA. Level reduction, which the
// Preprocessing bits announce, is not undone: the section makes it a hint
// that a decoder need not act on, and the values are returned as coded.
//
// # Encoding
//
// The alpha values are kept exactly: no level reduction is applied, so the
// Preprocessing bits are always 0. The values are compressed with the WebP
// lossless format, without filtering, and stored raw when that is no
// larger.
//
// The package is internal, for manael.org/x/image/webp, which reads and
// writes the chunk and the VP8 frame it accompanies.
package alph
