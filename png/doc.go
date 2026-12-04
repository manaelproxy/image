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

// Package png implements a PNG decoder and encoder for still images,
// animated PNG (APNG) images and the HDR colour signalling of the PNG
// Specification, Third Edition.
//
// The package reads and checks the chunks itself, from the
// specification, with one scanner for every function that reads chunks,
// and decodes each image with image/png, from a datastream that carries
// the chunks that image/png reads, so that the zlib decompression,
// filtering and interlacing are the standard library's, and the samples
// are exactly the ones that image/png returns. It writes the chunks
// itself too, around the image data that image/png compresses for each
// image. It imports nothing outside the standard library but the
// module's internal packages.
//
// # Still images
//
// Decode, DecodeConfig and Encode are those of image/png: they return
// and write what image/png returns and writes, so that the package is a
// drop-in for it, and image.Decode, which reads a PNG datastream with
// image/png, agrees with Decode. They read and write no colour chunk:
// the samples of a PQ or HLG image are returned as they are coded.
// DecodeHDR and EncodeHDR read and write them with the colour chunks
// that describe them. Options.CompressionLevel is image/png's
// CompressionLevel, and DefaultCompression, NoCompression, BestSpeed and
// BestCompression are its values.
//
// # Animation
//
// DecodeAll reads a datastream as image/gif's DecodeAll reads a GIF: it
// returns the default image and each frame as it is coded, a region of
// the output buffer with its delay and its blending and disposal
// methods, and Animation.Canvases assembles the frames into the output
// buffer that a viewer displays. APNG is specified by PNG Third Edition,
// Section 4.9, and the acTL, fcTL and fdAT chunks of Section 11.3.6. An
// APNG datastream is a PNG datastream whose default image, the static
// image that a decoder without APNG support displays, is accompanied by
// frames that share its colour type, bit depth, interlace method,
// palette and colour chunks. Frames as coded take memory in proportion
// to the input and the frames, while whole canvases would take the
// output buffer's size for every frame. A datastream without an acTL
// chunk is returned as one frame, its default image, so that DecodeAll
// reads every PNG file.
//
// EncodeAll writes an Animation of the same form, as image/gif's
// EncodeAll does, with each frame as it is given: its region, its delay
// fraction, and its blending and disposal methods, and chooses neither
// of those methods. Options.ReduceFrames has it reduce each frame to the
// region that changes, the bounding rectangle of the pixels that the
// frame or its disposal changes in the output buffer, so that frames
// given as whole canvases are written as partial frames with the same
// canvases. Every frame of an APNG datastream shares one colour type,
// bit depth and palette, so EncodeAll chooses them from what Encode
// writes for each image alone, and converts an image that Encode would
// write otherwise without changing its colours. Each image is then
// compressed by image/png's Encoder, at the compression level of
// Options.
//
// # HDR and linear light
//
// PNG Third Edition, Section 11.3.2, adds three chunks to the colour
// chunks of earlier editions: cICP, which identifies the colour space by
// the code points of ITU-T H.273, such as the BT.2100 primaries with the
// PQ or HLG transfer function, and mDCV and cLLI, which describe the
// display the content was mastered on and its light levels. DecodeHDR
// reads a still image with all of them, and with the iCCP, sRGB, gAMA
// and cHRM chunks of earlier editions: it returns the samples as Decode
// returns them, at the bit depth of the datastream and with its alpha,
// and the colour chunks as they are coded, in Color. EncodeHDR writes an
// HDRImage with its colour chunks as they are given, so that an HDRImage
// that DecodeHDR returns is written again with the chunks it was read
// with; it chooses no colour chunk and converts no sample, and returns a
// FormatError before it writes anything for colour chunks that the
// specification does not allow. DecodeAll and EncodeAll read and write
// the colour chunks of an animation in Animation.Color in the same way,
// with the same checks, so that an HDR animation is read and written
// with its colour chunks too.
//
// A 16-bit image is not an HDR one: what makes an image HDR is its
// transfer function. Color.Space returns the colour space of the samples
// by the precedence of Section 4.3, Table 1, and Transfer.HDR reports
// whether it is PQ or HLG. HDRImage.Linear converts the samples to a
// LinearImage of linear light, relative to SDR white, from sRGB, PQ or
// HLG with the BT.709, Display P3 or BT.2100 primaries; other colour
// descriptions, ICC profiles among them, are an UnsupportedError rather
// than taken for sRGB. Nothing is clipped or tone-mapped implicitly:
// LinearImage.ToneMap, ConvertPrimaries and SRGB make the SDR rendition
// of an HDR image, step by step, and PQ and HLG encode it again. The
// colour handling is that of the ultrahdr and avif packages, and is
// written from ITU-R BT.2100, BT.709, Report ITU-R BT.2408, CSS Color
// Module Level 4 and, for the tone curve, Reinhard et al. (2002).
// LinearImage.PQImage and HLGImage encode linear light as PQ or HLG and
// return an HDRImage with the cICP chunk that describes it, which
// EncodeHDR writes as an HDR PNG image.
//
// An HDR animation is handled frame by frame with the same functions,
// since every frame shares the colour chunks in Animation.Color: a canvas
// that Canvases yields, given to HDRImage.Linear with Animation.Color,
// converts to linear light as a still image does, and frames that
// LinearImage.PQ or HLG encode are written by EncodeAll with the cICP
// chunk that describes them in Animation.Color, as the examples of
// DecodeAll and EncodeAll show.
//
// The package does not apply the mDCV and cLLI metadata: it returns
// them, and a caller that tone-maps can take the headroom from them,
// such as the MaxCLL of cLLI divided by the luminance of SDR white.
//
// # Metadata
//
// DecodeAll and DecodeHDR return the Exif and XMP of the eXIf chunk and
// of the first iTXt chunk of XMP, and EncodeAll and EncodeHDR write
// them, as they are given, in those chunks before the image data, so that
// a datastream read is written again with its metadata, as it is with
// its ICC profile, which Color holds. Neither parses or applies them.
// DecodeHDRConfig returns neither, since an iTXt chunk may follow the
// image data, where it stops, and DecodeAllConfig keeps none of them.
//
// # Registration
//
// The package registers no format with image.RegisterFormat. A PNG
// datastream starts with the PNG signature, which image/png registers as
// "png", and image.Decode reads it with image/png's Decode, which Decode
// is: an APNG datastream as its default image, and an HDR image without
// its colour chunks, as it should for a caller that asks for one image.
// A caller that wants the animation calls DecodeAll, and one that wants
// the colour chunks DecodeHDR.
//
// # Errors
//
// DecodeAll, DecodeAllConfig, DecodeHDR and DecodeHDRConfig read and
// check every chunk that they read: the signature, its CRC, the order of
// the chunks, the fields of IHDR, PLTE and tRNS, the chunks of an
// animation, including their sequence numbers, and the colour chunks,
// their lengths and values, their place before PLTE and IDAT, that each
// appears at most once, and that an mDCV chunk has a cICP chunk with it,
// as Section 11.3.2.7 requires, and for the eXIf chunk, that it appears
// at most once, before IDAT, and starts with a byte-order mark. Section
// 13.2 suggests that a decoder ignore an ancillary chunk with an
// unexpected value, but a wrong colour chunk would make the samples be
// read in the wrong colour space, so they return a FormatError instead,
// even for a datastream that Decode reads. A caller that wants the
// samples whatever the colour chunks hold calls Decode. A truncated
// datastream returns io.ErrUnexpectedEOF, a malformed one a FormatError,
// and one beyond the package's limits or with an unknown critical chunk
// an UnsupportedError. Decode, DecodeConfig and Encode return the errors
// of image/png as the package's FormatError and UnsupportedError, with
// the same messages, which image/png prefixes with "png: " too.
//
// # Untrusted input
//
// The decoders are written to be fed arbitrary bytes: malformed input
// returns an error rather than a panic, and no allocation is sized from a
// field of the stream before the data it describes has been read. A
// datastream can still ask for much: one of a hundred bytes can declare a
// default image of 2^28 pixels, for which image/png allocates up to 8
// bytes per pixel, 2 GiB, and as much again while it decodes an
// interlaced image, before it finds that the image data is missing, and
// a complete one takes seconds of CPU time to decode; HDRImage.Linear
// allocates 12 bytes per pixel more. A program that decodes images from
// untrusted sources therefore bounds the work itself, as the package
// examples show:
//
//   - It limits the bytes it reads, for example with io.LimitReader or
//     http.MaxBytesReader, since DecodeAll and DecodeHDR keep the
//     compressed data in memory until the datastream is complete.
//   - It calls DecodeConfig, DecodeHDRConfig or DecodeAllConfig first,
//     and rejects a datastream over its budget before decoding it.
//     DecodeConfig and DecodeHDRConfig read up to the image data;
//     DecodeAllConfig reads to the end of the IEND chunk, without keeping
//     or decompressing the image data, and reports the number of frames
//     and their pixels, together with the output buffer that Canvases
//     adds, and a program that reads every canvas also checks the number
//     of frames times the size of the output buffer against its time.
//     The program keeps the bytes that the Config function reads and
//     gives them to the decoder rather than reading the input twice.
//   - It bounds how many decodes run at once. Like image/png, the
//     decoders take no context: a reader that returns an error, such as
//     one that checks a context, stops a decoder only while it is still
//     reading, not once it is decoding. Canvases is an iterator, so a
//     program that assembles the frames stops it between frames by
//     leaving its loop, for example once a context is done.
//
// DecodeHDR returns an UnsupportedError for an image of more than 2^28
// pixels. DecodeAll reads a datastream to its end and checks every chunk
// before it decodes any image. The images it decodes may hold at most
// 2^28 pixels together and there may be at most 65536 frames, so that
// its memory use is bounded whatever a datastream declares, and Canvases
// then allocates an output buffer, however many frames there are, of up
// to 2^28 pixels, whatever the size of the frames. Canvases takes time
// in proportion to the frames' regions, but every canvas it yields is the
// whole output buffer, so a program that reads, copies or encodes each
// one does work in proportion to the number of frames times the buffer's
// size, which the number of pixels does not bound: a datastream of a few
// megabytes can hold 65536 frames of one pixel each on an output buffer
// of nearly 2^28 pixels. An ICC profile or XMP that decompresses to more
// than 16 MiB, and Exif or uncompressed XMP of more than 16 MiB, return
// an UnsupportedError.
//
// The package keeps no mutable state, so its functions may be called
// from any number of goroutines at once, each with its own reader or
// writer. Canvases only reads the Animation and allocates its own output
// buffer, so it too may be called from several goroutines at once on the
// same Animation, as long as none of them changes it. EncodeAll stops
// before the next image once its writer has returned an error, so a
// writer that checks a context stops it between images.
package png
