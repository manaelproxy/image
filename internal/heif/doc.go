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

// Package heif reads and writes the HEIF (ISO/IEC 23008-12) structure of
// a still AVIF image: the ISO base media file format (ISO/IEC 14496-12)
// boxes that locate an AV1 image item, its alpha auxiliary image and their
// properties, as the AV1 Image File Format v1.2.0 (AVIF) requires them.
// It also reads and writes the tracks of an AVIF image sequence. It does
// not read or write the AV1 bitstream inside the items and samples.
//
// # Reading
//
// Read parses the boxes AVIF Section 9.1.1 requires, 'ftyp', 'meta' with
// 'hdlr', 'pitm', 'iloc', 'iinf', 'iprp', and optionally 'iref' and
// 'idat', and resolves from them the primary item and the alpha auxiliary
// image that refers to it (Section 4.1). It returns, for each, the
// dimensions from 'ispe', the AV1 configuration from 'av1C', the colour
// description from an 'nclx' 'colr' box, the HDR metadata of the 'mdcv'
// and 'clli' properties, the transformative properties
// 'clap', 'irot' and 'imir' in their order of association, and the item
// data, which is the AV1 image item data of Section 2.1.
//
// The primary item and its alpha image may also be grid derived images
// ('grid', ISO/IEC 23008-12, Section 6.6.2.3), which AVIF Section 4.2.1
// allows. Read returns the ImageGrid of each with its tiles, the AV1
// image items that its 'dimg' reference lists, read as an AV1 image item
// is. The tiles must be of one size and one 'av1C' configuration, cover
// the output of the grid without a row or column of tiles wholly outside
// it, and carry no transformative properties of their own: those equal
// to the grid's, which libavif writes on the tiles as well, are ignored,
// and others return an UnsupportedError. An alpha image only on the
// tiles of a grid, without one of the grid, returns an UnsupportedError.
// Tiles may share their item data, as libavif writes identical tiles
// once.
//
// Read takes untrusted input. A malformed file returns a FormatError, a
// truncated one io.ErrUnexpectedEOF, and a valid file that uses a feature
// outside the scope below an UnsupportedError. Read keeps the 'meta' box,
// and with data the whole file, in memory as it arrives, so no allocation
// is sized from a field before the bytes it describes have been read:
//
//   - Entry counts are checked against the bytes left in their box before
//     anything is built from them, and the extents of an item are parsed
//     only for the items Read returns.
//   - Offsets and lengths are added in 64 bits and checked against the
//     data they address. The extents of one item may not add up to more
//     than that data, so overlapping extents cannot multiply its size.
//   - Boxes nest only where the syntax says they do, so the depth of the
//     parse is fixed.
//
// Properties that Read does not process are skipped unless the item marks
// them essential, in which case it returns an UnsupportedError, as HEIF
// requires of a reader that does not understand an essential property.
// Descriptive properties that AVIF Section 9.1.2 lists and that change no
// pixel, such as 'cclv' and 'amve', are understood to need no processing,
// and are skipped even when essential. The 'mdcv' and 'clli' properties
// are read, whether essential or not: Section 9.1.2 gives them no
// version, so each must be a plain box of the size of its fields, 24 and
// 4 bytes, and an item may have at most one of each, as of every other
// property it reads. A colour description of the alpha image is
// ignored, as Section 4.1 requires, and so are its 'mdcv' and 'clli'
// properties, which describe a colour that it does not have. A 'pixi'
// property, which Section 9.1.1 requires but earlier writers omitted, is
// checked against 'av1C' when it is present.
//
// Read does not apply the transformative properties, does not check the
// AV1 configuration against the sequence header in the item data, and
// does not parse ICC profiles; those are left to the AV1 decoder and its
// caller.
//
// Told to read the metadata, Read returns the ICC profile of the primary
// item's 'colr' property of colour_type 'prof' or 'rICC', and the data of
// the Exif and XMP metadata items of ISO/IEC 23008-12, Annex A, that a
// 'cdsc' reference links to the primary item: an 'Exif' item, from the
// TIFF header that its exif_tiff_header_offset locates, and a 'mime' item
// of content_type application/rdf+xml, the first of each kind in the
// order of the 'iinf' box. Each is checked against MaxMetadataSize before
// anything is allocated for it, the Exif item without its 4-byte
// exif_tiff_header_offset. A protected metadata item and XMP with a
// content_encoding return an UnsupportedError. Otherwise the metadata
// items are not read, so that a file whose metadata Read rejects still
// returns its image.
//
// For a primary item with a 'clap' property, Read reports whether the
// file holds another image item, not hidden, that may be its un-cropped
// image, which AVIF Section 2.2.3 requires when the clean aperture is not
// anchored at the top left of the image, so that its caller can check
// that requirement.
//
// # Scope
//
// The following return an UnsupportedError:
//
//   - A file without the 'avif' brand (Section 6.2), such as a HEIF file
//     of another codec.
//   - Image sequences, below WithSequence: a file with the 'avis' brand
//     or a 'moov' box, so that it is not mistaken for its first frame.
//   - A primary item that is neither an AV1 image item nor a grid
//     ('grid'), such as another derived image, and an alpha image that
//     is not one either.
//   - Layered images, whose 'a1op' and 'lsel' properties are essential.
//   - Item data in another file (a 'dref' entry other than the file
//     itself), at an item offset (construction_method 2), of zero length,
//     or protected ('ipro').
//   - An alpha image whose size differs from the primary item's.
//   - Versions of the boxes above other than those Section 9.1.1 lists.
//
// Other auxiliary images, such as depth maps, thumbnails, metadata items
// and entity groups are ignored.
//
// # Image sequences
//
// WithSequence, Read accepts the 'avis' brand, and returns a file with a
// 'moov' box as a Sequence (AVIF Section 3) read from its tracks: the
// colour track, the first track of the handler type 'pict' with an 'av01'
// sample entry (AV1-ISOBMFF Section 2.2), and the alpha track, a track of
// the handler type 'auxv' whose 'auxl' track reference names the colour
// track and whose 'auxi' box gives the alpha URN (Section 4.1). Other
// tracks are ignored. The 'meta' box that AVIF Section 6.3 expects beside
// the tracks is read for the Exif and XMP of its primary item alone, and
// may be left out.
//
// From each track, Read returns the size, 'av1C' and 'nclx' colour
// information of the sample entry, the media timescale, and each sample
// with its duration from 'stts' and whether 'stss' marks it a sync
// sample, every sample being one without an 'stss' box. The samples are
// located from 'stsc', 'stsz' or 'stz2', and 'stco' or 'co64', and must
// lie in the file without overlapping one another, the data of the image
// items or the ICC profile. The loop count comes from the edit list of
// the colour track, as LoopCount describes.
//
// Read checks each table's entry count against the bytes of its box, and
// the number of samples against MaxSamples, before it builds anything
// from them, so what Read allocates for a sequence besides the file,
// whose samples Sample.Data aliases, follows the number of samples.
// Read returns an
// UnsupportedError for a fragmented movie ('mvex'), more than 4096
// tracks, a sample entry with a 'clap', 'irot' or 'imir' box or a track
// matrix other than the identity, a pixel aspect ratio other than 1:1, an
// edit list other than one edit of the whole media at the normal rate,
// whose segment_duration is the duration of the samples, an alpha track
// that is not AV1, whose samples differ from the colour track's in number
// or in duration, of another size, or with an edit list that repeats it
// another number of times than the colour track, so that the samples of
// the two tracks pair up by their index, and samples in another file. Composition offsets ('ctts'), which AV1-ISOBMFF
// Section 2.4 forbids, and an alpha track whose bit depth differs from
// the colour track's, return a FormatError.
//
// # Writing
//
// Write writes a File as a single primary AV1 image item and an optional
// alpha auxiliary image, with the minimum set of boxes of Section 9.1.1
// and a 'colr' box when the File has a colour description, and 'mdcv'
// and 'clli' properties when it has HDR metadata. The metadata
// of the File is written where Read finds it: the ICC profile in a 'colr'
// box of colour_type 'prof' of the primary item, and the Exif and XMP in
// an 'Exif' item with an exif_tiff_header_offset of 0 and a 'mime' item
// of content_type application/rdf+xml, each linked to the primary item
// by a 'cdsc' reference. Each item's data is written to one extent of an
// 'mdat' box after the 'meta' box, the image items' first.
// Write checks the File as Read would, and returns a FormatError or an
// UnsupportedError before writing anything if Read would not return it
// again.
//
// A File with a Sequence is written as a sequence file of the 'avis'
// brand (AVIF Section 6.3), with 'avio' too when every sample of the
// colour track is a sync sample: its image items are the first frame of
// the sequence, as Section 6.3 expects, and a 'moov' box after the
// 'meta' box holds a track for the colour sequence and one for the alpha
// sequence, each with an edit list that Read takes the loop count from.
// The samples of each track are one chunk in the 'mdat' box, the colour
// track's first, and the image items take their data from the first
// sample of each, so that it is written once. Read returns the Sequence
// that Write writes, with its ICC profile, from the sample entry of the
// colour track, and its Exif and XMP.
package heif
