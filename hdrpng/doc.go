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

// Package hdrpng implements a decoder and an encoder for PNG images with
// the HDR colour signalling of the PNG Specification, Third Edition.
//
// PNG Third Edition, Section 11.3.2, adds three chunks to the colour
// chunks of earlier editions: cICP, which identifies the colour space by
// the code points of ITU-T H.273, such as the BT.2100 primaries with the
// PQ or HLG transfer function, and mDCV and cLLI, which describe the
// display the content was mastered on and its light levels. Decode reads
// a still image with all of them, and with the iCCP, sRGB, gAMA and cHRM
// chunks of earlier editions: it returns the samples as png.Decode
// returns them, at the bit depth of the datastream and with its alpha,
// and the colour chunks as they are coded, in Color. The package reads and
// checks the chunks itself, from the specification, and decodes the
// image with image/png, so the zlib decompression, filtering and
// interlacing are the standard library's, and the samples are exactly the
// ones that png.Decode returns.
//
// # HDR and linear light
//
// A 16-bit image is not an HDR one: what makes an image HDR is its
// transfer function. Color.Space returns the colour space of the samples
// by the precedence of Section 4.3, Table 1, and Transfer.HDR reports
// whether it is PQ or HLG. Image.Linear converts the samples to a
// LinearImage of linear light, relative to SDR white, from sRGB, PQ or
// HLG with the BT.709, Display P3 or BT.2100 primaries; other colour
// descriptions, ICC profiles among them, are an UnsupportedError rather
// than taken for sRGB. Nothing is clipped or tone-mapped implicitly:
// LinearImage.ToneMap, ConvertPrimaries and SRGB make the SDR rendition
// of an HDR image, step by step, and PQ and HLG encode it again. The
// colour handling is that of the ultrahdr package, and is written from
// ITU-R BT.2100, BT.709, Report ITU-R BT.2408, CSS Color Module Level 4
// and, for the tone curve, Reinhard et al. (2002).
//
// LinearImage.PQImage and HLGImage encode linear light as PQ or HLG and
// return an Image with the cICP chunk that describes it, which Encode
// writes as an HDR PNG image.
//
// The package does not apply the mDCV and cLLI metadata: it returns them,
// and a caller that tone-maps can take the headroom from them, such as
// the MaxCLL of cLLI divided by the luminance of SDR white.
//
// # Encoding
//
// Encode writes an Image with its colour chunks: the image data is that
// which png.Encoder writes for the Pixels, in the colour type and at the
// bit depth that png.Encode chooses, and the colour chunks follow the IHDR
// chunk as they are given, so that an Image that Decode returns is written
// again with the chunks it was read with. Encode chooses no colour chunk
// and converts no sample; it checks the chunks against the rules of PNG
// Third Edition, and returns a FormatError before it writes anything for
// those that the specification does not allow.
//
// # Metadata
//
// Decode returns the Exif and XMP of the eXIf chunk and of the first iTXt
// chunk of XMP in the Image, and Encode writes them, as they are given,
// in those chunks after the colour chunks, so that a datastream read is
// written again with its metadata, as it is with its ICC profile, which
// Color holds. Neither parses or applies them. DecodeConfig returns
// neither, since an iTXt chunk may follow the image data, where it stops.
//
// # Registration
//
// The package registers no format with image.RegisterFormat. A PNG
// datastream starts with the PNG signature, which image/png registers as
// "png", and image.Decode reads its samples with png.Decode, without its
// colour chunks. A caller that wants them calls Decode.
//
// # Animation
//
// APNG is out of scope: an APNG datastream is read as its default image,
// the static image that a decoder without APNG support displays, and its
// frames are skipped. The apng package decodes the frames, without their
// colour chunks.
//
// # Errors
//
// Decode and DecodeConfig read and check every chunk that they read:
// its CRC, and for the colour chunks, their lengths and values, their
// place before PLTE and IDAT, that each appears at most once, and that an
// mDCV chunk has a cICP chunk with it, as Section 11.3.2.7 requires, and
// for the eXIf chunk, that it appears at most once, before IDAT, and
// starts with a byte-order mark. Decode also parses the first iTXt chunk
// of XMP. Section 13.2 suggests that a decoder ignore an ancillary chunk
// with an unexpected value, but a wrong colour chunk would make the
// samples be read in the wrong colour space, so Decode returns a
// FormatError instead, even for a datastream that png.Decode reads. A
// caller that wants the samples whatever the colour chunks hold calls
// png.Decode.
//
// # Untrusted input
//
// Decode and DecodeConfig are written to be fed arbitrary bytes:
// malformed input returns an error rather than a panic, and no allocation
// is sized from a field of the stream before the data it describes has
// been read. Decode keeps the image data, the Exif and the iTXt chunk of
// XMP in memory until the datastream is complete, and checks every chunk
// before image/png decodes the image. It returns an UnsupportedError for
// an image of more than 2^28 pixels, for an ICC profile or XMP that
// decompresses to more than 16 MiB, and for Exif or uncompressed XMP of
// more than 16 MiB. A datastream can still ask for much: one of a hundred
// bytes can declare an image of 2^28 pixels, for which image/png
// allocates up to 8 bytes per pixel, 2 GiB, and as much again while it
// decodes an interlaced image, and Image.Linear allocates 12 bytes per
// pixel more. A program that decodes images from untrusted sources
// therefore bounds the work itself, as the package example shows:
//
//   - It limits the bytes it reads, for example with io.LimitReader or
//     http.MaxBytesReader, since Decode keeps the compressed data in
//     memory.
//   - It calls DecodeConfig first, which reads up to the image data and
//     checks the chunks before it, and rejects an image over its budget
//     before calling Decode. DecodeConfig keeps what it reads, so the
//     program keeps the bytes it reads too and gives them to Decode,
//     rather than reading the input twice.
//   - It bounds how many decodes run at once. Like image/png, Decode
//     takes no context: a reader that returns an error, such as one that
//     checks a context, stops Decode only while it is still reading.
//
// The package keeps no mutable state, so Decode, DecodeConfig and Encode
// may be called from any number of goroutines at once, each with its own
// reader or writer.
package hdrpng
