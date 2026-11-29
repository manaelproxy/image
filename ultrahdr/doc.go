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

// Package ultrahdr implements an Ultra HDR JPEG decoder.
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
// map and its metadata; Image.HDR applies them for a given display. The
// package reads and checks the container itself, the JPEG marker
// segments, the MPF segment, the GContainer directory and both kinds of
// metadata, and decodes both images with image/jpeg, so that the primary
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
// primary image from the size in its frame header, as jpeg.Decode does: a
// file of a few hundred bytes can declare an image of 65535 × 65535
// pixels, which takes 6 GiB as YCbCr 4:2:0 and 12 GiB at 4:4:4. The gain
// map image is decoded only once its frame header shows that it is no
// larger than the primary image and has its aspect ratio, so it at most
// doubles that. HDR then allocates 12 bytes per pixel of the primary
// image, twice, and up to 12 per pixel of the gain map, and takes time in
// proportion to the size of the primary image. A program that decodes
// Ultra HDR files from untrusted sources therefore bounds the work
// itself, as the package example shows:
//
//   - It limits the bytes it reads, for example with io.LimitReader or
//     http.MaxBytesReader, since DecodeAll reads its input to the end.
//   - It reads the size of the primary image with jpeg.DecodeConfig
//     first, which reads only the headers of the primary image, and
//     rejects an image too large for its budget before calling DecodeAll,
//     counting the gain map as a second image of that size and, if it
//     calls HDR, 36 bytes per pixel more. jpeg.DecodeConfig stops at the
//     frame header, so the program keeps the bytes it reads and gives
//     them to DecodeAll rather than reading the input twice.
//   - It bounds how many decodes run at once. Like image/jpeg, DecodeAll
//     takes no context: a reader that returns an error stops DecodeAll
//     only while it is still reading, not once it is decoding.
//
// The package keeps no mutable state, so DecodeAll may be called from any
// number of goroutines at once, each with its own reader, and HDR from
// several goroutines on the same Image, which it only reads, as long as
// none of them changes it.
//
// # Patents
//
// This product includes Gain Map technology under license by Adobe.
//
// The notice is the one that Adobe's Gain Map Specification Patent
// License requires; PATENTS.md records why the package relies on it, and
// the other patents that concern decoding Ultra HDR files.
package ultrahdr
