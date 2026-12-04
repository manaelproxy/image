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

// Package jpegxl implements a JPEG XL image decoder and encoder.
//
// JPEG XL is specified by ISO/IEC 18181-1, the codestream, and ISO/IEC
// 18181-2, the file format, whose licence terms forbid using them with
// AI models, with which this repository is developed. The package is
// therefore written, as CONTRIBUTING.md describes, from the article by
// the authors of the format, Sneyers et al., "The JPEG XL Image Coding
// System" (arXiv 2506.05987, 2025), and from libjxl, and does not claim
// conformance to ISO/IEC 18181: it is checked against libjxl's cjxl,
// djxl and jxlinfo and the files of the libjxl conformance suite
// instead. It imports nothing outside the standard library.
//
// Decode, DecodeConfig and Encode follow image/jpeg and image/png, and
// DecodeAll returns a file as an Animation of one frame, with its ICC
// profile, Exif and XMP, as webp.DecodeAll and avif.DecodeAll do.
// Importing the package registers the "jxl" format with
// image.RegisterFormat, for a naked codestream and for a file in the
// container format, by their signatures (Sneyers et al. 2025, Section
// 2.1.2). See the repository README for the scope, limitations and API
// conventions, and PATENTS.md for the patent terms.
//
// # Decoding
//
// Decode decodes a still image: a codestream of one frame, Modular or
// VarDCT, besides a preview frame, which it skips, and the LF frames that
// code the LF image of a VarDCT frame, in a naked codestream or a file in
// the container format, of level 5 or 10. It returns the image turned
// by the orientation of the image header (Section 3.1.2), as libjxl's
// decoder turns it by default, so that the image and the size that
// DecodeConfig reports are those for display. It returns the standard
// library type that holds the samples:
//
//   - Greyscale without alpha: an *image.Gray, or an *image.Gray16 for
//     samples of more than 8 bits.
//   - Colour, or greyscale with alpha, that is opaque or premultiplied by
//     an associated alpha channel (Section 4.3.1): an *image.RGBA, or an
//     *image.RGBA64 when a channel has more than 8 bits, as image/png
//     returns an opaque image.
//   - Colour, or greyscale, with an alpha channel that is not associated:
//     an *image.NRGBA, or an *image.NRGBA64, which keeps the colour of
//     transparent pixels.
//
// Integer samples of other bit depths, from 1 to 16 bits, are scaled to
// 8 bits, or to 16 when a channel has more than 8, by v · (2^n − 1) /
// (2^b − 1), rounded to the nearest. The alpha is that of the first
// alpha channel; other extra channels, such as depth, are not returned.
// Colour premultiplied by alpha is clamped to the alpha, which lossy
// coding or scaling may make it exceed.
//
// The samples of a lossless frame are those that it codes. Where libjxl's
// decoder computes in floating point, to reconstruct a VarDCT frame,
// filter it, convert XYB to the colour encoding of the image, upsample
// an extra channel or blend a frame, the samples are its results within
// the rounding of float32, rounded to the nearest integer; libjxl dithers
// those of 8-bit output, which the package does not.
//
// The samples are in the colour space of the image, which the colour
// encoding of the image header or the embedded ICC profile describes
// (Sections 4.1.2 and 4.1.3). The colour of an XYB image is converted to
// that encoding as libjxl's decoder converts it without a colour
// management system; no other colour is converted, so the values of an
// image whose colour space is not sRGB are those that the file codes, and
// an ICC profile is not applied.
//
// Decode, DecodeConfig and DecodeAll return an UnsupportedError, rather
// than an image they would misread, for what the package does not
// decode, which README.md lists:
//
//   - An animation, and an image of several displayed frames, such as
//     layers or the reference frames of patches, which cjxl may write at
//     effort 9.
//   - Patches, splines and noise, upsampled colour channels, such as
//     cjxl --resampling writes, and YCbCr in a Modular frame.
//   - Floating-point samples and integers of more than 16 bits, in the
//     colour channels or the alpha channel, and the PQ and HLG transfer
//     functions, of high bit depth and HDR images.
//   - A spot colour or black channel, which libjxl renders into the
//     colour channels or which makes the image CMYK, a colour space other
//     than RGB and greyscale, and an XYB image of an ICC profile or of
//     another colour encoding that libjxl's decoder converts to only with
//     a colour management system.
//   - More than one LF frame of a level, and a frame wider or taller
//     than the image, which cjxl does not write in a still image, so
//     that the size that DecodeConfig reports bounds what Decode does.
//   - A file whose 'jxlp' boxes are out of order.
//
// DecodeConfig reads only the headers, and returns the errors that Decode
// returns for them; a file whose frames are malformed or use a feature
// above returns its error only from Decode.
//
// # Metadata
//
// DecodeAll returns the ICC profile embedded in the codestream, and the
// Exif and XMP of the 'Exif' and 'xml ' boxes of a file in the container
// format (Section 2.4.1), which Decode and DecodeConfig skip, as the file
// holds them, but for the 4-byte offset at the start of an 'Exif' box
// and the bytes before the TIFF header that it skips. They are not parsed
// or applied: the pixels are not converted from the ICC profile, nor
// rotated by an Exif or XMP orientation. Of several boxes of a kind, the
// first is returned.
//
// cjxl compresses the Exif and XMP boxes with Brotli by default, into
// 'brob' boxes (Section 2.4.2), which DecodeAll decompresses with a
// Brotli decoder of the module's own, written from RFC 7932, since
// neither the standard library nor golang.org/x has one; a stream that is
// not valid returns a FormatError, though Decode reads the image.
// DecodeAll returns an UnsupportedError for an ICC profile, Exif or XMP
// of more than 16 MiB, the profile once the first bytes of its stream
// give its size and before it is decoded, and a compressed box once it
// decompresses to more, at which the decompression stops; and a
// FormatError for an 'Exif' box whose offset lies past its end.
//
// # Encoding
//
// Encode writes an image as one frame, lossy by default and lossless with
// Options.Lossless (Sneyers et al. 2025, Sections 5 and 6):
//
//   - The lossy frame is a VarDCT frame in XYB at Options.Quality, from
//     1 to 100 and DefaultQuality, 75, for nil options, which the
//     encoder maps to its quantisation as cjxl maps its -q. The colour,
//     taken to be sRGB, is converted to linear light and to XYB, and
//     coded with a restricted set of coding tools, for the reasons that
//     PATENTS.md gives: varblocks of the DCT from 8 × 8 to 32 × 32 chosen
//     by their size and error, one quantisation for the frame, the default
//     quantisation tables, coefficient orders sorted for the frame, the
//     colour correlation fitted to each tile, and no restoration filter
//     other than the smoothing of the LF image.
//   - The lossless frame is a Modular frame, of groups of 256 × 256 for
//     an image larger than one group of 128 × 128, with the reversible
//     colour transforms and palettes that make each group smallest and
//     MA trees fixed in the code, from which Decode returns the samples
//     exactly.
//
// An image is coded in greyscale when every pixel is grey, and in RGB
// otherwise; with an alpha channel only when a pixel is not opaque, coded
// losslessly at every quality, so that the alpha is kept exactly; and in
// 8 bits per sample when every sample, read in 16 bits, is an 8-bit
// value multiplied by 257, as image/color holds 8-bit samples, and in 16
// otherwise. Colour that the image does not multiply by alpha, as an
// *image.NRGBA does, is coded with an alpha channel that is not
// associated with it, the colour of transparent pixels included; colour
// that it does, as an *image.RGBA does, is coded as it is, with an
// associated alpha channel, rather than divided by alpha, which would
// round it.
//
// Options.ICCProfile is embedded in the codestream as the colour encoding
// of the image, which describes the colour space of the samples in place
// of sRGB. It is written only with Options.Lossless, whose samples are
// coded as they are: a lossy frame codes XYB, which needs the colour
// converted from the colour space of the profile, and the package has no
// colour management system, so Encode returns an UnsupportedError for a
// profile without Lossless. With a profile, the image is coded in
// greyscale exactly when its colour model is color.GrayModel or
// color.Gray16Model, so that the caller knows whether to give a
// greyscale or an RGB profile. Options.Exif and Options.XMP are written
// in an 'Exif' and an 'xml ' box, uncompressed, which put the codestream
// in a container. None of them is parsed.
//
// The image header has orientation 1, the image as it is, and the sRGB
// colour encoding unless a profile is given. The file is the naked
// codestream, of level 5, unless metadata boxes or level 10 need the
// container format: a Modular channel of more than 12 bits needs level
// 10, the colour of a lossless image of 16 bits per sample and the alpha
// of any image of 16 bits per sample, which a 'jxll' box then declares
// (Section 2.4.6). Images larger than level 5 allows, 2^18 pixels on a
// side and 2^28 in all, are not encoded. Nor are animations, previews,
// progressive passes, high bit depth and HDR images, or JPEG
// recompression.
//
// # Untrusted input
//
// Decode, DecodeConfig and DecodeAll are written to be fed arbitrary
// bytes: malformed input returns an error rather than a panic, and no
// allocation is sized from a field of the file before it is checked
// against the limits of the format and the bytes it describes are known
// to be present.
//
// Decode and DecodeAll read the file to its end and keep its codestream
// in memory, and DecodeAll the boxes of the container besides, which add
// up to no more than the file, and the Exif and XMP that it decompresses
// from 'brob' boxes, of up to 16 MiB each, which a few bytes of Brotli
// can expand to. DecodeConfig reads past the boxes before
// the codestream without keeping them, and the codestream up to the end
// of its headers, the embedded ICC profile included,
// and at most 1 KiB or twice their bytes, whichever is more, and
// allocates in proportion to what it reads; it decodes the ICC profile,
// of up to 256 bytes for each byte of its stream and up to 16 MiB, the
// bound beyond which it returns an UnsupportedError, but no frame.
//
// The size of the image is bounded by the level of the codestream (Section
// 2.4.6): 2^18 pixels on a side and 2^28 in all for level 5, the level of
// a file without a 'jxll' box, and 2^30 and 2^40 for level 10. A frame is
// no larger than the image, and an LF frame, of which there is at most one
// of each level, is the image scaled down by 8 or more on each side, or
// Decode returns an UnsupportedError, so that the size DecodeConfig
// reports bounds the frames that Decode decodes. Where an int is 32 bits,
// an image of more samples than an int counts returns an UnsupportedError,
// from DecodeConfig too, so that the size DecodeConfig reports is one that
// Decode counts. What Decode allocates grows with the size of the image,
// its channels and the sections decoded: decoding the files that cjxl and
// Encode write of the images of the corpus of the tests, of 8 and 16 bits,
// with and without alpha, lossy and lossless, takes in all at most 160
// bytes per pixel and 1 MiB besides about twice the file, as the interop
// tests check. That is a measure of those files, not a bound: the
// internal/jxl package documents the bounds of each part of the decoder
// for any file.
//
// A file of a few dozen bytes can declare an image of 2^28 pixels, and a
// container a level-10 image of far more, so a program that decodes
// images from untrusted sources bounds the work itself, as the package
// example shows:
//
//   - It limits the bytes it reads, for example with io.LimitReader or
//     http.MaxBytesReader, since Decode keeps the whole file in memory.
//   - It calls DecodeConfig first and rejects an image whose size exceeds
//     its memory budget before calling Decode, giving Decode the bytes
//     that DecodeConfig read rather than reading the input twice.
//   - It bounds how many decodes run at once. Like image/jpeg and
//     image/png, Decode takes no context: a reader that returns an error,
//     such as one that checks a context, stops Decode only while it is
//     reading the file, before it decodes anything, and not once it is
//     decoding.
//
// The package keeps no mutable state, so Decode, DecodeConfig, DecodeAll
// and Encode may be called from any number of goroutines at once, each
// with its own reader or writer, and each runs in the goroutine that
// calls it.
//
// Encode takes time and memory in proportion to the number of pixels of
// the image, which the caller controls, and runs to its end once called.
// It rejects a nil image or one of no pixels with a FormatError, and one
// beyond level 5 with an UnsupportedError, before anything is allocated
// or written. Encoding the photograph of 750 × 562 pixels of the corpus
// holds at most about 70 bytes per pixel at once lossily, 130 losslessly
// in 8 bits and 230 in 16, and allocates in all several times as much,
// most of it short-lived: the lossless encoder codes each group with
// every transform and tree that it tries before it keeps the smallest.
package jpegxl
