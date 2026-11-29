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
// WebP is specified by RFC 9649. The package covers still images, the
// lossy (VP8, RFC 6386) and lossless (VP8L) formats, both with alpha, in
// the simple and extended file formats, and animated images.
// Metadata ('ICCP', 'EXIF', 'XMP ') is skipped when decoding and never
// written. Images and canvases are at most 16383x16383 pixels.
//
// The API follows image/jpeg and image/png. Decode checks the container
// itself and leaves the bitstream to golang.org/x/image/webp, which this
// package imports. Encode and EncodeAll are written from the
// specifications.
//
// # Animation
//
// Decode and DecodeConfig return an UnsupportedError for an animated file,
// so that a caller that expects a still image can tell the two apart.
// DecodeAll reads an animated file, as image/gif's DecodeAll does: it
// returns each frame as it is coded, a rectangle of the canvas with its
// duration and its blending and disposal methods, and Animation.Canvases
// assembles the frames into the canvas that a viewer displays, RFC 9649,
// Section 2.7.2. Frames as coded take memory in proportion to the input,
// while whole canvases would take the canvas size for every frame.
//
// EncodeAll writes an Animation of the same form, as image/gif's
// EncodeAll does, with each frame as it is given: its rectangle, duration,
// blending and disposal, and the format that the Options select for every
// frame. It makes no choice of its own, such as reducing a frame to the
// rectangle that changes since the previous one, so a caller that wants
// smaller files gives it frames that cover only what changes.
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
//
// # Untrusted input
//
// Decode, DecodeConfig and DecodeAll are written to be fed arbitrary
// bytes: malformed input returns an error rather than a panic, and no
// allocation is sized from a field of the stream before the data it
// describes has been read.
// A valid file can still ask for much: one of a few dozen bytes can
// declare a 16383x16383 image, which Decode holds in up to 4 bytes per
// pixel, about 1 GiB, and takes seconds of CPU time to fill. A program
// that decodes images from untrusted sources therefore bounds the work
// itself, as the package example shows:
//
//   - It limits the bytes it reads, for example with io.LimitReader or
//     http.MaxBytesReader, since Decode keeps the compressed data in
//     memory until it is complete.
//   - It calls DecodeConfig first, which reads only the headers, and
//     rejects an image whose width times height exceeds its budget before
//     calling Decode.
//   - It bounds how many decodes run at once. Like image/jpeg and
//     image/png, Decode takes no context: a reader that returns an error,
//     such as one that checks a context, stops Decode only while it is
//     still reading, not once it is decoding.
//
// DecodeAll reads an animation to its end and checks every frame header
// before it decodes any frame. The frames may hold at most as many pixels
// together as the largest still image, so that DecodeAll needs no more
// memory than Decode does at worst, about 1 GiB. Canvases then allocates a
// single canvas, however many frames there are, of up to 16383x16383
// pixels, whatever the size of the frames, so a program checks the canvas
// size in Animation.Config against its budget before calling it. The
// package has no
// counterpart of DecodeConfig for an animation, so that limit is the only
// one on what DecodeAll decodes, and a program whose budget is smaller
// does not call DecodeAll on untrusted input.
//
// The package keeps no mutable state, so Decode, DecodeConfig, DecodeAll,
// Encode and EncodeAll may be called from any number of goroutines at
// once, each with its own reader or writer. Encode takes time and memory in
// proportion to the number of pixels of the image it is given, and
// EncodeAll to the number of pixels of all its frames.
package webp
