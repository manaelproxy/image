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

// Package ultrahdr implements an Ultra HDR JPEG decoder and encoder.
//
// An Ultra HDR JPEG file, as the Ultra HDR Image Format v1.1 defines it,
// is a JPEG file whose primary image is an SDR rendition that any JPEG
// decoder displays, followed by a gain map image, a second JPEG image
// that records how much brighter each part of the HDR rendition is. The
// metadata that describes the gain map is held in the gain map image's
// XMP packet, in the hdrgm namespace, or in an ISO 21496-1 segment, or in
// both. A display that can show more than SDR white applies the gain map
// to the primary image, in proportion to how much brighter it can go.
//
// DecodeAll reads the primary image and, when the file has one, the gain
// map and its metadata; Image.HDR applies them for a given display.
// GenerateGainMap computes a gain map from an SDR and an HDR rendition,
// and EncodeAll writes an Image, the one DecodeAll returns or the one
// GenerateGainMap returns, as an Ultra HDR file. The package reads, checks
// and writes the container itself, the JPEG marker segments, the MPF
// segment, the GContainer directory and both kinds of metadata, and
// decodes and encodes both images with image/jpeg, so that the primary
// image is exactly what image/jpeg returns for the file. It is written
// from the Android specification, cited by heading because its headings
// are not numbered, and from libultrahdr where the specification leaves a
// detail open, as CONTRIBUTING.md explains. The package does not claim
// conformance to ISO 21496-1, whose text it is not written from.
//
// # SDR fallback
//
// A JPEG file without a gain map is read as an Image whose GainMap is nil,
// and so is a file whose gain map cannot be used: Ultra HDR v1.1, "Handle
// invalid metadata", has a decoder display the SDR image when the
// metadata is invalid, so DecodeAll returns the base image with a nil
// error, and says in Image.GainMapError why it returns no gain map. A
// caller that shows HDR where it can therefore displays Base whenever
// GainMap is nil, and may log GainMapError; a caller that requires a gain
// map checks it. HDR returns ErrNoGainMap rather than the SDR rendition
// for an image without a gain map, so that a missing gain map is never
// mistaken for one that does nothing.
//
// # Encoding
//
// GenerateGainMap takes both renditions, an SDR image encoded with the
// sRGB transfer function and an HDR LinearImage, which FromPQ and FromHLG
// make from a BT.2100 PQ or HLG image, and makes the gain map that turns
// one into the other, with the defaults of the specification's tips: a
// single-channel gain map of a quarter of the base image's width and
// height, a gamma of 1.0 and offsets of 1/64. It does not invent HDR
// content: given only an SDR image there is nothing to recover. EncodeAll
// then compresses the base image and the gain map with image/jpeg, at
// Options.Quality and Options.GainMapQuality, and writes the hdrgm XMP
// metadata and the ISO 21496-1 metadata, both, as "ISO 21496-1
// Compatibility" says an encoder should.
//
// The HDR rendition that a decoder reconstructs from the file differs
// from the one GenerateGainMap was given in four ways:
//
//   - The gain map holds 8-bit samples, which moves the log2 gain by up to
//     (GainMapMax - GainMapMin)/510 at a gamma of 1.0, and its JPEG
//     compression adds to that, scaled by the same range.
//   - A gain map smaller than the base image holds the gain averaged over
//     each of its pixels, which a decoder interpolates, so it cannot
//     follow a gain that changes within one, at the edge of a highlight.
//   - A single-channel gain map gives every channel the gain of the
//     luminance, so the HDR rendition takes the colour of the SDR one;
//     a multi-channel gain map keeps the colour of the HDR one, but
//     image/jpeg writes it with its chroma subsampled 4:2:0, which blurs
//     the differences between the gains of the channels.
//   - The base image is compressed too, and the gain map, computed from
//     the SDR rendition before compression, does not correct that.
//
// On a smooth image at quality 95 for both, the luminance of the
// reconstruction is within 0.02 stops of the HDR rendition on average;
// internal/interop measures the figures on the benchmark corpus, as
// CONTRIBUTING.md describes.
//
// The specification indicates the colour profile of the primary image by
// an ICC profile ("Color profile"). EncodeAll writes Image.ICCProfile as
// it is given, so that one DecodeAll returned is kept, but generates none:
// an Image without a profile is written without one, which a decoder takes
// as sRGB, so EncodeAll rejects primaries other than BT709 without a
// profile, and a caller with a Display P3 or BT.2100 SDR rendition gives
// the profile of that colour space.
//
// DecodeAll returns, and EncodeAll writes, the Exif and XMP metadata of
// the primary image, Image.Exif and Image.XMP. The Exif is returned and
// written as it is, in the APP1 segment that JPEG files hold it in. The
// primary image of a file with a gain map has one XMP packet, which holds
// the GContainer directory, so EncodeAll parses Image.XMP as RDF/XML and
// writes its properties into that packet, not its bytes, and DecodeAll
// returns the properties of that packet other than the container's in a
// packet serialized again; without a gain map, the XMP is returned and
// written as it is. Neither is applied: the values of their properties
// are not read, and an orientation in them is not applied to the pixels.
//
// # Registration
//
// The package registers no format with image.RegisterFormat. An Ultra HDR
// file starts with the JPEG signature, which image/jpeg registers as
// "jpeg", and image.Decode reads its primary image with jpeg.Decode, which
// is the SDR rendition that a caller asking for one image should get. A
// caller that wants the gain map calls DecodeAll.
//
// # Untrusted input
//
// DecodeAll is written to be fed arbitrary bytes: malformed input returns
// an error, or a GainMapError, rather than a panic, every offset and
// length read from the file is checked against the file before it is
// used, and no allocation is sized from a field of the file before the
// data it describes has been read. The container is read in time linear
// in the size of the file: the JPEG marker segments are scanned once, and
// the images that an MPF segment lists may not overlap, so that each byte
// is read at most once more when they are searched for the gain map.
//
// DecodeAll keeps the whole file in memory, and image/jpeg allocates the
// primary image from the size in its frame header, as jpeg.Decode does,
// together with what it needs to decode it: 1.5 bytes per pixel for a
// baseline image subsampled 4:2:0, as image/jpeg writes it, 3 at 4:4:4,
// and up to 24 for a progressive image of four components, whose
// coefficients image/jpeg keeps until the last scan. A file of a few
// hundred bytes can declare an image of 65535 × 65535 pixels, which then
// takes up to 96 GiB. The gain map image is decoded only when the primary
// image is YCbCr or grayscale, and only once its frame header shows that
// it is no larger than the primary image and has its aspect ratio; it is
// YCbCr or grayscale too, so it takes up to 15 bytes more per pixel of the
// primary image, and DecodeAll up to 30 in all, besides the file. HDR then
// allocates 12 bytes per pixel of the primary image, twice, and up to 12
// per pixel of the gain map, so up to 36 per pixel of the primary image,
// and takes time in proportion to its size. These counts are of the
// primary image with its sides rounded up to whole minimum coded units,
// MCUs, of up to 32 × 32 pixels, as image/jpeg allocates them. Besides the
// images, DecodeAll joins the ICC profile, which up to 255 segments hold
// in parts, into Image.ICCProfile, no larger than the file, copies the
// Exif and the XMP of the primary image, of at most 64 KiB each, which
// one segment holds, into Image.Exif and Image.XMP, and parses each XMP
// packet, of at most 64 KiB, with up to a few MiB that do not add up,
// since it parses one packet at a time. A program that decodes Ultra HDR
// files from untrusted sources therefore bounds the work itself, as the
// package example shows:
//
//   - It limits the bytes it reads, for example with io.LimitReader or
//     http.MaxBytesReader, since DecodeAll reads its input to the end,
//     and counts that limit twice, for the file and the ICC profile.
//   - It reads the size of the primary image with jpeg.DecodeConfig
//     first, which reads only the headers of the primary image, and
//     rejects an image too large for its budget before calling DecodeAll,
//     counting 30 bytes per pixel for DecodeAll and, if it calls HDR, 36
//     more. The size of the gain map need not be read: it is bounded by
//     that of the primary image. jpeg.DecodeConfig stops at the frame
//     header, so the program keeps the bytes it reads and gives them to
//     DecodeAll rather than reading the input twice.
//   - It bounds how many decodes run at once. Like image/jpeg, DecodeAll
//     takes no context. It reads its input to the end before it decodes
//     anything, so a reader that returns an error, such as one that
//     checks a context, stops DecodeAll before it decodes either image,
//     but not once it is decoding, and HDR runs to its end once called.
//
// image/jpeg sizes the buffers it decodes an image into with int
// arithmetic, and panics on one that an int cannot count, so DecodeAll
// checks the frame header of each image before decoding it, and returns
// an UnsupportedError, for the primary image, or a GainMapError, for the
// gain map, when one of its buffers would be larger than an int counts in
// bytes. Where an int is 64 bits no frame header asks for that much, and
// nothing is rejected; where it is 32 bits, the limit is 2 GiB - 1 for
// each buffer, so that a progressive image, whose coefficients take 4
// bytes per sample, and one of three or four components that image/jpeg
// converts to RGB or CMYK, at 4 bytes per pixel, have fewer than 2^29
// pixels, and other images fewer than 2^31 bytes at 1 to 3 bytes per
// pixel.
//
// HDR, GenerateGainMap, FromPQ and FromHLG size their buffers with int
// arithmetic too: the linear images, of 12 bytes per pixel, the recovery
// values of the gain map, of up to 12 bytes per pixel of the gain map, and
// the accumulators of GenerateGainMap, of 8 bytes per sample of the gain
// map. They return an UnsupportedError, before reading a pixel, for an
// image whose buffers would be larger than an int counts in bytes.
// Nothing is rejected where an int is 64 bits; where it is 32 bits, the
// image has fewer than 2^31/12 pixels, about 1.79 × 10^8, or 13377 × 13377,
// and a multi-channel gain map at a Scale of 1 half as many. A primary
// image that DecodeAll decodes within its limit can therefore be too large
// for HDR: a grayscale one of 20000 × 20000 pixels takes 400 MB, and its
// linear version 4.8 GB.
//
// EncodeAll and GenerateGainMap take their input from the caller, not from
// untrusted bytes, and check it before they write or allocate: the sizes
// of the images, the metadata against the constraints of "HDR Gain map
// metadata", and the samples of the HDR rendition. GenerateGainMap
// allocates 12 bytes per pixel of the base image for its linear version,
// and as much again for the HDR rendition when it converts its primaries,
// besides the gain map and its accumulators; EncodeAll keeps the whole
// file in memory before writing it, and so returns an UnsupportedError,
// where an int is 32 bits, for a file of 2 GiB or more, which a byte
// slice cannot hold. The metadata can come from untrusted files, as the
// decoders of other formats return it: EncodeAll merges XMP of up to 16
// MiB into the packet of the primary image with up to as much again and
// a few MiB, and returns a FormatError for XMP whose merged packet its
// segment does not hold without writing the whole packet.
//
// The package keeps no mutable state, so DecodeAll and EncodeAll may be
// called from any number of goroutines at once, each with its own reader
// or writer, and HDR, GenerateGainMap and EncodeAll from several
// goroutines on the same Image or LinearImage, which they only read, as
// long as none of them changes it. Like DecodeAll and HDR,
// GenerateGainMap takes no context, and EncodeAll compresses both images
// before it writes the file, so an error from its writer does not stop it
// early.
//
// # Patents
//
// This product includes Gain Map technology under license by Adobe.
//
// The notice is the one that Adobe's Gain Map Specification Patent
// License requires; PATENTS.md records why the package relies on it, and
// the other patents that concern decoding and encoding Ultra HDR files.
package ultrahdr
