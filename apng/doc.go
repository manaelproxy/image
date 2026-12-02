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

// Package apng implements an animated PNG (APNG) decoder and encoder.
//
// APNG is specified by the PNG Specification, Third Edition, Section 4.9
// and the acTL, fcTL and fdAT chunks of Section 11.3.6. An APNG datastream
// is a PNG datastream whose default image, the static image that a decoder
// without APNG support displays, is accompanied by frames that share its
// colour type, bit depth, interlace method and palette. The package reads
// and checks the chunks itself and decodes each image with image/png,
// from a datastream that carries the chunks image/png reads, so that every
// frame is decoded exactly as image/png decodes a still image. It writes
// the chunks itself too, around the image data that image/png compresses
// for each image. It imports nothing outside the standard library but
// the module's internal package of PNG metadata chunks, which it shares
// with hdrpng.
//
// # Animation
//
// DecodeAll reads a datastream as image/gif's DecodeAll reads a GIF: it
// returns the default image and each frame as it is coded, a region of the
// output buffer with its delay and its blending and disposal methods, and
// Animation.Canvases assembles the frames into the output buffer that a
// viewer displays. Frames as coded take memory in proportion to the input
// and the frames, while whole canvases would take the output buffer's size
// for every frame. A datastream without an acTL chunk is returned as one
// frame, its default image, so that DecodeAll reads every PNG file.
//
// # Encoding
//
// EncodeAll writes an Animation of the same form, as image/gif's
// EncodeAll does, with each frame as it is given: its region, its delay
// fraction, and its blending and disposal methods, and chooses neither
// of those methods. Options.ReduceFrames has it reduce each frame to the
// region that changes, the bounding rectangle of the pixels that the
// frame or its disposal changes in the output buffer, so that frames
// given as whole canvases are written as partial frames with the same
// canvases. Every
// frame of an APNG datastream shares one colour type, bit depth and
// palette, so EncodeAll chooses them from what png.Encode writes for each
// image alone, and converts an image that png.Encode would write
// otherwise without changing its colours. Each image is then compressed by
// png.Encoder, at the compression level of Options.
//
// # Metadata
//
// DecodeAll returns the ICC profile, Exif and XMP of the iCCP, eXIf and
// iTXt chunks in the Animation, and EncodeAll writes them, as they are
// given, in those chunks before the image data, so that a datastream read
// is written again with its metadata. Neither parses or applies them.
//
// # Registration
//
// The package registers no format with image.RegisterFormat. An APNG
// datastream starts with the PNG signature, which image/png registers as
// "png", and image.Decode reads its default image with png.Decode, as it
// should for a caller that asks for one image. A caller that wants the
// animation calls DecodeAll.
//
// # Untrusted input
//
// DecodeAll and DecodeAllConfig are written to be fed arbitrary bytes:
// malformed input returns an error rather than a panic, and no allocation
// is sized from a field of the stream before the data it describes has
// been read. A datastream can still ask for much: one of a hundred bytes
// can declare a default image of 2^28 pixels, for which image/png
// allocates up to 8 bytes per pixel, 2 GiB, before it finds that the
// image data is missing, and a complete one takes seconds of CPU time to
// decode. A program that decodes animations from untrusted sources therefore
// bounds the work itself, as the package example shows:
//
//   - It limits the bytes it reads, for example with io.LimitReader or
//     http.MaxBytesReader, since DecodeAll keeps the compressed data in
//     memory until the datastream is complete.
//   - It calls DecodeAllConfig first, which reads the chunks without
//     keeping or decompressing their image data, and rejects a datastream
//     over its budget before calling DecodeAll: one whose number of
//     frames, or whose pixels together with the output buffer that
//     Canvases adds, are too many for its memory, or whose number of
//     frames times the size of the output buffer is too many for its
//     time, if it reads every canvas. DecodeAllConfig reads to the end of
//     the IEND chunk, so the program keeps the bytes it reads and gives
//     them to DecodeAll rather than reading the input twice.
//   - It bounds how many decodes run at once. Like image/png, DecodeAll
//     takes no context: a reader that returns an error, such as one that
//     checks a context, stops DecodeAll only while it is still reading,
//     not once it is decoding. Canvases is an iterator, so a program
//     that assembles the frames stops it between frames by leaving its
//     loop, for example once a context is done.
//
// DecodeAll reads a datastream to its end and checks every chunk before
// it decodes any image. The images it decodes may hold at most 2^28 pixels
// together and there may be at most 65536 frames, so that its memory use
// is bounded whatever a datastream declares, and Canvases then allocates
// an output buffer, however many frames there are, of up to 2^28 pixels,
// whatever the size of the frames. Canvases takes time in proportion to
// the frames' regions, but every canvas it yields is the whole output
// buffer, so a program that reads, copies or encodes each one does work
// in proportion to the number of frames times the buffer's size, which
// the number of pixels does not bound: a datastream of a few megabytes
// can hold 65536 frames of one pixel each on an output buffer of nearly
// 2^28 pixels.
//
// The package keeps no mutable state, so DecodeAll, DecodeAllConfig and
// EncodeAll may be called from any number of goroutines at once, each with
// its own reader or writer. Canvases only reads the Animation and
// allocates its own output buffer, so it too may be called from several
// goroutines at once on the same Animation, as long as none of them
// changes it. EncodeAll stops before the next image once its writer has
// returned an error, so a writer that checks a context stops it between
// images.
package apng
