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

// Package webp implements a WebP image decoder and encoder.
//
// WebP is specified by RFC 9649. The package covers still images: the
// lossy (VP8, RFC 6386) and lossless (VP8L) formats, both with alpha, in
// the simple and extended file formats. Animated images are rejected with
// an UnsupportedError, and metadata ('ICCP', 'EXIF', 'XMP ') is skipped
// when decoding and never written. Images are at most 16383x16383 pixels.
//
// The API follows image/jpeg and image/png. Decode checks the container
// itself and leaves the bitstream to golang.org/x/image/webp, which this
// package imports. Encode is written from the specifications.
//
// # Registration
//
// golang.org/x/image/webp registers the "webp" format with
// image.RegisterFormat in its init function, so importing this package,
// even with a blank import, makes image.Decode and image.DecodeConfig read
// WebP files. This package registers no second decoder under the same name:
// the image package uses the first registered format whose magic matches,
// and that one, as a dependency, is always registered first, so a second
// registration would never be used. image.Decode
// therefore decodes with golang.org/x/image/webp directly; call Decode for
// the size limits, error types and rejection of animation described here.
package webp
