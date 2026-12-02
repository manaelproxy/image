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
// DecodeAll returns the ICC profile, Exif and XMP of the metadata chunks
// ('ICCP', 'EXIF', 'XMP '), which Decode skips, and Encode and EncodeAll
// write those that they are given, all unparsed. Images and canvases are
// at most 16383x16383 pixels.
//
// The API follows image/jpeg and image/png. The decoder and the encoder
// are written from the specifications, for the container and for the
// VP8, VP8L and 'ALPH' bitstreams alike, and the package imports nothing
// outside the standard library.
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
// The package registers the "webp" format with image.RegisterFormat in
// its init function, so importing it, even with a blank import, makes
// image.Decode and image.DecodeConfig read WebP files with Decode and
// DecodeConfig, and with the size limits, error types and rejection of
// animation described here.
//
// golang.org/x/image/webp registers a format of the same name and magic,
// and the image package uses the first registered format whose magic
// matches, so a program that links both packages, directly or through a
// dependency, gets whichever registration comes first. The Go
// specification initializes packages in the order of their import paths
// where their imports allow, which puts golang.org/x/image/webp first.
// Such a program calls Decode and DecodeConfig directly wherever their
// checks matter.
//
// # Untrusted input
//
// Decode, DecodeConfig, DecodeAll and DecodeAllConfig are written to be
// fed arbitrary bytes: malformed input returns an error rather than a
// panic, and no allocation is sized from a field of the stream before the
// data it describes has been read.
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
// memory than Decode does at worst, about 1 GiB, and Canvases then
// allocates a single canvas, however many frames there are, of up to
// 16383x16383 pixels, whatever the size of the frames. A program whose
// budget is smaller calls DecodeAllConfig first, as the package example
// for animations shows. It reads the same headers without keeping or
// decoding a frame, reports the canvas size, the number of frames and
// their pixels together, and the program rejects an animation over its
// budget before calling DecodeAll. DecodeAllConfig reads an animation to
// the end of the file, so the program keeps the bytes it reads and gives
// them to DecodeAll rather than reading the input twice. It reports a
// still file as the one frame that DecodeAll returns for it, so the same
// check serves every WebP file.
//
// The package keeps no mutable state, so Decode, DecodeConfig, DecodeAll,
// DecodeAllConfig, Encode and EncodeAll may be called from any number of
// goroutines at once, each with its own reader or writer. Encode takes
// time and memory in proportion to the number of pixels of the image it
// is given, and EncodeAll to the number of pixels of all its frames.
package webp
