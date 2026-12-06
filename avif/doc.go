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

// Package avif implements an AVIF image decoder and encoder.
//
// AVIF stores AV1 intra frames in a HEIF (ISO/IEC 23008-12) container and
// is specified by the AV1 Image File Format; the coded image is specified
// by the AV1 Bitstream & Decoding Process Specification. The package
// decodes and encodes still images, and image sequences, whose frames are
// the samples of a track, with DecodeAll and EncodeAll. The decoder and the
// encoder are written from the specifications, for the container, the
// AV1 bitstream and the colour conversion alike, and the package imports
// nothing outside the standard library.
//
// Decode, DecodeConfig and Encode follow image/jpeg and image/png, with
// DecodeFrameConfig besides, which reports the size of the frame that
// Decode decodes, DecodeAll, which returns the frames of an image
// sequence, or a still file as an Animation of one frame, with the ICC
// profile, Exif and XMP metadata, as webp.DecodeAll does, and
// DecodeAllConfig, which reports the frames before DecodeAll decodes
// them, as webp.DecodeAllConfig does, and EncodeAll, which writes an
// Animation as an image sequence, as webp.EncodeAll does. DecodeHDR and DecodeHDRConfig read
// images of the PQ and HLG transfer functions of HDR, which Decode
// rejects, with their colour description, and EncodeHDR writes them,
// which Encode does not, as png.DecodeHDR, png.DecodeHDRConfig and
// png.EncodeHDR read and write PNG images. DecodeGainMap reads the gain
// map of a file whose primary image is SDR, GainMapImage.HDR applies it,
// GenerateGainMap makes one from an SDR and an HDR rendition, and
// EncodeGainMap writes it, as ultrahdr.DecodeAll, ultrahdr.Image.HDR,
// ultrahdr.GenerateGainMap and ultrahdr.EncodeAll do for Ultra HDR JPEG
// files. Importing the
// package registers the "avif" format with image.RegisterFormat, for a
// file whose 'ftyp' box has the major brand 'avif'. The AV1 decoder
// conforms to the Professional profile, and with it to the Main and High
// profiles, which the AOMedia Patent License requires of a decoder it
// covers: it decodes every Main, High and Professional profile stream of
// the Argon conformance suite to its reference output. See
// docs/formats/avif.md for the scope and limitations, docs/api.md for
// the shared API conventions, and PATENTS.md for the patent terms.
//
// A binary that includes the package carries the AOMedia Patent License
// 1.0, in the repository's AOM_PATENT_LICENSE file, in its documentation
// or legal notices, as Section 1.2.1 of that licence requires.
//
// # Decoding
//
// Decode returns the primary image of a still AVIF file, with its alpha
// auxiliary image applied, as the standard library type that matches
// the coded samples, converting them only when none does:
//
//   - 8-bit 4:2:0, 4:2:2 or 4:4:4 samples by the BT.601 matrix, or an
//     unspecified one, in the full range: an *image.YCbCr, or an
//     *image.NYCbCrA with alpha, of the same subsampling ratio, holding
//     the samples as they are.
//   - 8-bit monochrome samples: an *image.Gray, converted from the
//     limited range if they are coded in it.
//   - 10-bit and 12-bit monochrome samples: an *image.Gray16.
//   - Other 8-bit samples, by the BT.709 or BT.2020 matrix, by the
//     identity matrix of 4:4:4 samples in G, B and R, which avifenc
//     writes for a lossless image, or in the limited range, or
//     monochrome with alpha: an *image.NRGBA; other 10-bit and 12-bit
//     samples: an *image.NRGBA64.
//   - Colour premultiplied by alpha, which a 'prem' reference signals:
//     an *image.RGBA, or an *image.RGBA64 for 10-bit and 12-bit samples.
//
// The primary item may be a grid derived image ('grid'), whose image is
// its tiles, AV1 image items of one size and configuration, laid out row
// by row from the top left and cropped to its output size, as HEIF
// defines it, with an alpha image that is a grid of the same size or one
// AV1 image item. Decode decodes the tiles one at a time into the image,
// so that it holds besides the image what decoding one tile allocates,
// and DecodeFrameConfig reports the size of the tiles together, before
// they are cropped, or in a direction in which the tiles of an alpha
// grid are together larger, theirs.
//
// The transformative properties of the primary item, 'clap', 'irot' and
// 'imir', crop, rotate and mirror the image in their order of
// association, as HEIF defines them, and its alpha image with it, whether
// the alpha image carries the same properties, as libavif writes them, or
// none, so that the image and the size that DecodeConfig reports are
// those after them. The image keeps its type, and its chroma stays
// subsampled along the axes of the image that the subsampled axes of the
// frame become, so that 4:2:2 samples rotated by 90 degrees are returned
// with 4:4:0 subsampling. Subsampled samples whose chroma cannot stay
// aligned with the transformed luma, as when the image is rotated or
// mirrored across an odd width or height, are returned as an
// *image.YCbCr or *image.NYCbCrA with 4:4:4 subsampling, each pixel
// taking the chroma sample that covered it, so that every pixel keeps its
// colour.
//
// The colour description that applies is that of the item's 'colr'
// property of type 'nclx', and that of the AV1 sequence header when it
// has none. The colour primaries and transfer characteristics are not
// converted, so the values are those that the file codes, and an ICC
// profile is not applied.
//
// DecodeAll returns the ICC profile of a 'colr' property of type 'prof'
// or 'rICC' of the primary item, and the Exif and XMP of the metadata
// items that a 'cdsc' reference links to it, which Decode and
// DecodeConfig skip. They are returned as the file holds them, but for
// the bytes before the TIFF header that the Exif item's
// exif_tiff_header_offset skips, and are not parsed: no Exif or XMP
// orientation is applied to the pixels.
//
// Decode, DecodeConfig and DecodeFrameConfig return an UnsupportedError
// rather than an image they would misread or misplace: an image sequence
// (a file with the 'avis' brand or a 'moov' box), which DecodeAll
// decodes, so that a caller of Decode can tell it from a still image, a
// derived image other than a grid, a grid whose tiles differ in their
// colour configuration, or with subsampled chroma are of an odd size in
// a direction in which one follows another, a grid with an alpha image
// only on its tiles, a layered image, a
// 'clap' property whose size or edges are not whole pixels, an alpha
// image with transformative properties other than the primary item's,
// the PQ and HLG transfer characteristics, whose images DecodeHDR
// returns, matrices other than BT.709, BT.601, BT.2020 non-constant
// luminance and the identity matrix, and the identity matrix for
// subsampled chroma, which a 'colr' property can claim although AV1
// allows it only for 4:4:4. A file that breaks a requirement of AVIF that
// they check, such as an 'av1C' or 'ispe' property that does not match
// the AV1 data, an alpha image in the limited range, a clean aperture
// outside the image, or one not anchored at the top left of the image
// without the un-cropped image as another item (Section 2.2.3), returns a
// FormatError.
//
// The AV1 data of an image item is a temporal unit whose first frame is
// a shown key frame, and the image is that frame, with film grain added
// if it applies it. The OBUs after that frame and its tiles, which
// cannot change it, are not read.
//
// # HDR and linear light
//
// A 10-bit image is not an HDR one: what makes an image HDR is its
// transfer function. Decode returns an UnsupportedError for the PQ and
// HLG transfer characteristics, rather than signal values that a caller
// would read as SDR pixels. DecodeHDR returns their images, and those of
// any other transfer characteristics, as an HDRImage: the Pixels that
// Decode would return for the samples, the non-linear signal converted
// from Y′CbCr to R′G′B′ at its bit depth, with the alpha auxiliary image
// and the transformative properties applied, and in Color the colour
// description that applies to them, CICP, the 'mdcv' and 'clli'
// properties of the primary item, MasteringDisplay and
// ContentLightLevel, kept in the units that the file codes them in, and
// its ICC profile. DecodeHDRConfig returns the size of the Pixels and of
// the frame, and the Color, without decoding the image.
//
// Color.Space returns the colour space of the samples, and Transfer.HDR
// reports whether it is PQ or HLG. HDRImage.Linear converts the Pixels to
// a LinearImage of linear light, relative to SDR white, from sRGB, PQ or
// HLG with the BT.709, Display P3 or BT.2100 primaries; an ICC profile,
// and any other primaries or transfer characteristics, the unspecified
// ones among them, are an UnsupportedError rather than taken for sRGB.
// The samples of the limited range are converted to the full range by
// DecodeHDR, as Decode converts them, so Linear converts both. Nothing is
// clipped or tone-mapped implicitly: LinearImage.ToneMap,
// ConvertPrimaries and SRGB make the SDR rendition of an HDR image, step
// by step, and PQ and HLG encode it again. The colour handling is that of
// the png and ultrahdr packages, and is written from ITU-R BT.2100,
// BT.709, Report ITU-R BT.2408, CSS Color Module Level 4 and, for the
// tone curve, Reinhard et al. (2002). The package does not apply the
// 'mdcv' and 'clli' metadata: it returns them, and a caller that
// tone-maps can take the headroom from them, such as the MaxCLL of
// ContentLightLevel divided by the luminance of SDR white.
//
// EncodeHDR writes an HDRImage: its Pixels, taken to be the signal that
// Color.CICP describes, converted to Y′CbCr at 10 bits whatever their
// type, since PQ and HLG at 8 bits band visibly, in the full range and by
// the BT.2020 non-constant luminance matrix for the BT.2100 primaries and
// the BT.601 matrix for the others, with the colour primaries and
// transfer characteristics of Color.CICP, the 'mdcv' and 'clli'
// properties of MasteringDisplay and ContentLightLevel, and its ICC
// profile, Exif and XMP. The matrix and range are those of its own
// conversion, so it writes them whatever Color.CICP says, and DecodeHDR
// returns the same Color for the file but for them. It returns an
// UnsupportedError for colour primaries and transfer characteristics
// that Color.Space does not convert, before anything is written.
// LinearImage.PQImage and LinearImage.HLGImage encode linear light as an
// HDRImage that EncodeHDR writes, whose Color describes its samples, with
// the matrix coefficients that EncodeHDR codes them by, so that an HDR
// image made from linear light and one that DecodeHDR returns are written
// alike.
//
// # Gain maps
//
// A file can carry, with an SDR primary image, a gain map that turns it
// into an HDR rendition: a tone map derived image item ('tmap', AVIF
// Section 4.2.2) whose inputs are the primary item, the base image, and a
// hidden image item, the gain map, and whose item data is the gain map
// metadata. A decoder that does not know the item shows the primary
// image, and so do Decode, DecodeConfig, DecodeFrameConfig, DecodeAll,
// DecodeAllConfig and DecodeHDR, which ignore it. DecodeGainMap returns
// the base image as Decode returns it, with the gain map, its metadata
// and the colour description of the alternate rendition, in a
// GainMapImage, or, for a gain map that it does not apply, the base image
// alone and the reason in GainMapError.
//
// GainMapImage.HDR applies the gain map for a display of a given max
// display boost, as ultrahdr.Image.HDR does, with the same code, and
// returns a LinearImage, which LinearImage.PQImage encodes for EncodeHDR
// and LinearImage.ToneMap fits to a display. GainMapMetadata has the
// fields and units of ultrahdr.Metadata, and UseBaseColorSpace besides.
//
// GenerateGainMap makes the gain map and its metadata from an SDR
// rendition and an HDR one in linear light, as ultrahdr.GenerateGainMap
// does, with the same code and GainMapOptions of the same defaults, and
// EncodeGainMap writes a GainMapImage, the one that DecodeGainMap or
// GenerateGainMap returns, with the base image as the primary image, so
// that a decoder that does not know the 'tmap' item shows the SDR
// rendition. Both images are coded with the AV1 encoder of Encode at 8
// bits, the base image at Options.Quality and the gain map at
// Options.GainMapQuality.
//
// AVIF leaves the syntax of the 'tmap' item, and of the entity group
// that makes it the preferred alternative to the primary item, to HEIF,
// whose text on them is not used here; DecodeGainMap and EncodeGainMap
// read and write them as libavif v1.4.2 reads and writes them, and the
// metadata as libultrahdr reads and writes ISO 21496-1 metadata, whose
// text is not used either. The repository's CONTRIBUTING.md lists the
// sources.
//
// This product includes Gain Map technology under license by Adobe.
//
// The notice is the one that Adobe's Gain Map Specification Patent
// License requires; PATENTS.md records why the package relies on it, and
// the other patents that concern decoding, generating and encoding gain
// maps.
//
// # Image sequences
//
// DecodeAll decodes an image sequence (AVIF Section 3) from its colour
// track, the first track of the handler type 'pict' whose samples are
// AV1, and the alpha track that refers to it, an auxiliary track of the
// alpha type (Section 4.1). Each sample is a temporal unit, decoded with
// the reference frames that the samples before it leave, inter frames
// among them, and is returned as a frame of the image type that Decode
// would return for its samples, with the duration of the sample. The
// loop count comes from the edit list of the colour track: 1 without
// one or without repetition, 0 for an edit repeated for an indefinite
// duration, as avifenc writes infinite repetition, and otherwise the
// number of times the edit fits in the track's duration, rounded up.
// The ICC profile is that of the sample entry of the colour track, and
// the Exif and XMP those of the primary item, which AVIF Section 6.3
// expects a sequence file to hold besides its tracks.
//
// DecodeAll returns an UnsupportedError for what it would otherwise
// misread: more than 65536 samples, as webp.DecodeAll allows frames, a
// 'clap', 'irot' or 'imir' box in the sample entry or a track matrix
// other than the identity, which no reference encoder writes, an edit
// list other than one edit of the whole media at the normal rate, a
// sample that shows more than one frame or a frame of another size
// than its sample entry, and an alpha track whose samples differ from
// the colour track's in number or in duration, or whose edit list does. It returns a FormatError
// for a sequence that breaks what AV1-ISOBMFF requires of an AV1 track:
// a first sample that is not a sync sample, a sync sample without a
// sequence header and a shown key frame, a sequence header that differs
// from the first or from the 'av1C' box, a sample that shows no frame,
// and composition offsets ('ctts').
//
// # Encoding
//
// Encode writes an image as an AV1 intra frame of the Main profile:
// Y′CbCr with 4:2:0 chroma subsampling, by the BT.601 matrix in the full
// range, or a monochrome frame for a greyscale image. The bit depth
// follows the type of the image, as image/png writes 16-bit images at 16
// bits: an *image.Gray16, *image.NRGBA64 or *image.RGBA64 is coded at 10
// bits, which Decode returns as an *image.Gray16 or *image.NRGBA64, so
// that its precision beyond 8 bits is kept, and any other image at 8
// bits. The colour values are taken to be sRGB, as the file says in its
// colour description, or to be in the colour space of the ICC profile
// that Options gives, at either bit depth: a 10-bit image is not HDR. An
// image that is not opaque gets an alpha auxiliary image of the same bit
// depth, coded losslessly, so that its alpha is kept exactly.
// Options.Quality sets the quantizer of the colour image, from 1 to 100
// as in image/jpeg; at 100 the frame is lossless, so that only the
// conversion to Y′CbCr rounds the colour.
//
// The frame is coded at the maximum parameters level of AV1, which
// constrains nothing, so the file declares no AVIF profile brand, such
// as the 'MA1B' of the Baseline profile, which requires level 5.1 or
// lower.
//
// Options.ICCProfile, Options.Exif and Options.XMP are written as they
// are given, where DecodeAll reads them: the ICC profile in a 'colr'
// property of type 'prof' of the colour image, beside its 'nclx'
// property, whose colour primaries and transfer characteristics, like
// those of the sequence header, are then unspecified, so that the file
// does not claim sRGB for the profile's colour space; the Exif in an
// 'Exif' item and the XMP in a 'mime' item that a 'cdsc' reference links
// to the colour image. They are not parsed: the pixels are not converted
// to the ICC profile, and an Exif or XMP orientation is not reset.
//
// The file holds none of the transformative properties, such as rotation
// or cropping. Nor does the package write 12-bit samples. Encode writes
// no HDR image with the PQ or HLG transfer functions, which EncodeHDR
// writes, as HDR and linear light describes.
//
// EncodeAll writes an Animation as an image sequence of the 'avis' brand
// (AVIF Sections 3 and 6.3): a colour track and, when a frame is not
// opaque, an alpha track, whose samples are the frames coded as Encode
// codes an image, each an AV1 key frame that is a sync sample, so that
// the file also has the 'avio' brand of sequences of intra frames alone.
// No frame is predicted from another, so a sequence takes about as many
// bytes as its frames as still images. Every frame has the size of the
// first, up to 65535x65535, and the frames share one colour form and bit
// depth, as every sample of a track has the same sequence header: colour
// unless every frame is greyscale, and 10 bits when any frame is an
// *image.Gray16, *image.NRGBA64 or *image.RGBA64. The durations are
// written in milliseconds, and the loop count in the edit list of each
// track, as DecodeAll reads it. The first frame is also the primary image
// item, with its alpha image, sharing their data with the first samples,
// as Section 6.3 expects, and the ICC profile, Exif and XMP of the
// Animation are written as Encode writes those of Options, the ICC
// profile in the sample entry of the colour track too.
//
// # Untrusted input
//
// Decode, DecodeConfig, DecodeFrameConfig, DecodeAll, DecodeAllConfig,
// DecodeHDR, DecodeHDRConfig and DecodeGainMap are written to be fed
// arbitrary bytes: malformed input returns an error rather than a panic,
// and no allocation is sized from a field of the file before the bytes it
// describes have been read. All of them read the file to its end and keep
// it in memory. DecodeConfig, DecodeFrameConfig, DecodeAllConfig and
// DecodeHDRConfig parse the container and the headers of the AV1 data but
// decode no tile, so they allocate in proportion to the file and to the
// number of samples of an image sequence, whatever the size of the image.
// DecodeAll and DecodeHDR allocate what Decode does for a still file, and
// copy the metadata, each item of which they check against a bound of
// 16 MiB before they allocate anything for it, as DecodeHDRConfig does.
// The 'mdcv' and 'clli' properties are of a fixed size.
//
// All of them copy the data of an image item that the file splits into
// several extents into one, and DecodeAll copies the metadata out of
// the file. The data of the items they read, and the ICC profile, may not
// overlap, so that the copies add up to no more than the file, and a
// file whose data does returns a FormatError. Parsing the container takes
// at most 4 MiB besides the file, however large its 'meta' box: they
// return an UnsupportedError for more than 4096 items, item references
// of the kinds they read, or extents of an item they read, or for a
// property association past the 4096th property, and they skip the
// entries of items that the file does not declare.
//
// They return an UnsupportedError for a frame of more than 2²⁶ luma
// samples, such as 8192x8192 or 65536x1024, more than the levels of AV1
// allow but its unconstrained level 31, so DecodeFrameConfig never
// reports a larger frame. The alpha auxiliary image is a second frame,
// for which they return an UnsupportedError unless it is of the size of
// the colour frame, so that size bounds it too. Decode checks the size of
// each frame against the 'ispe' property before it allocates the frame.
//
// Decode decodes and converts the whole frame before it applies the
// transformative properties, so what it allocates follows the size of
// the frame that DecodeFrameConfig reports, not the size of the image
// that DecodeConfig reports, which a clean aperture can make as small as
// one pixel, and so does DecodeHDR, the size of whose frame
// DecodeHDRConfig reports. Decode allocates, besides the file and the copies of its
// data, at most 88 bytes for each pixel of the frame with its sides
// rounded up to multiples of 128, the largest AV1 superblock, and 5 MiB
// more, whatever coding tools the file uses: of each pixel's 88 bytes, up
// to 48 for the colour frame, of which a monochrome or 4:2:0 frame takes
// no more than 24 and a 4:2:2 frame 32, 24 for the alpha frame, which is
// monochrome, 8 for the conversion to an *image.NRGBA64 or
// *image.RGBA64 at most, and 8 for the copy that a rotation, a mirror or
// a crop at an odd origin of subsampled samples makes, so 64 for a file
// without 4:2:2 or 4:4:4 samples, and of the 5 MiB, 512 KiB for each frame's tables and
// buffers of a row or a column of superblocks and 4 MiB for the
// container. Decoding the photograph of 750x562 pixels that avifenc writes
// at quality 75 takes about 9 bytes per pixel for an 8-bit opaque image
// and 18 for a 10-bit one with alpha. The tiles of a frame are decoded
// in up to GOMAXPROCS goroutines, and in no more than the frame has
// tiles; each goroutine beyond the first holds about 90 KiB of scratch
// space more, and the image is the same whatever their number.
//
// A file of a few hundred bytes can declare a frame of 2²⁶ luma
// samples, which Decode would take up to 5.5 GiB to decode. A program
// that decodes images from untrusted sources therefore bounds the work
// itself, as the package example shows:
//
//   - It limits the bytes it reads, for example with io.LimitReader or
//     http.MaxBytesReader, since Decode keeps the whole file in memory,
//     and counts that limit twice, for the file and the copies of its
//     data.
//   - It calls DecodeFrameConfig first and rejects a file whose frame,
//     with its sides rounded up, exceeds its memory budget at 88 bytes
//     per pixel and 5 MiB before calling Decode, since DecodeFrameConfig
//     does not report the subsampling. DecodeFrameConfig reads
//     the file to its end, so the program keeps the bytes it reads and
//     gives them to Decode, rather than reading the input twice. Before
//     DecodeHDR, it calls DecodeHDRConfig in the same way, and checks the
//     frame that it reports by the same bound, which DecodeHDR keeps, the
//     copies of its ICC profile, Exif and XMP counting among those that
//     add up to no more than the file; and before HDRImage.Linear, the 12
//     bytes per pixel of the image that DecodeHDRConfig reports, which
//     Linear allocates for the LinearImage and checks against what an
//     int counts before it reads a pixel.
//   - It bounds how many decodes run at once. Like image/jpeg and
//     image/png, Decode takes no context: a reader that returns an error,
//     such as one that checks a context, stops Decode only while it is
//     reading the file, before it decodes anything, and not once it is
//     decoding.
//
// DecodeAll decodes the frames of an image sequence one by one and holds
// every frame it returns: 8 bytes per pixel at most, for an
// *image.NRGBA64 or *image.RGBA64, the largest types it returns, and with
// what Go's allocator rounds them up to and the entries of the sample
// tables, at most 10 bytes per pixel of the frames together and 512 bytes
// for each frame. While it decodes, the decoder of the colour track and that
// of the alpha track each keep up to eight reference frames, of at most
// 4 bytes for each pixel of the frame with its sides rounded up to
// multiples of 128, 5 for 4:2:2 samples and 7 for 4:4:4 samples, and
// 32 KiB each, and decoding the sample of each track allocates what
// Decode allocates for one frame, at most 24 bytes per such pixel, 32 for
// 4:2:2 samples and 48 for 4:4:4 samples, and 512 KiB. The alpha track
// is monochrome. What DecodeAll holds at once is therefore at most 10
// bytes per pixel of the frames and 512 bytes per frame, 160 bytes for
// each pixel of one frame rounded up, or 112 without 4:2:2 or 4:4:4
// samples, and 5.5 MiB with the container, besides the file and the
// copies of its data. For a still file, which Decode would decode in 88
// bytes per rounded pixel and 5 MiB, these rates hold too.
//
// DecodeAll reads the sample tables before it decodes a frame, checks
// every sample against the file, and returns an UnsupportedError for more
// than 65536 samples, and samples that overlap a FormatError, so that a
// file cannot make it decode the same bytes more than once. It checks the
// sequence headers of each sample against the first, and that its frame
// headers show one frame, before it decodes the sample, so that no frame
// is larger than the sample entry and a sample adds one frame at most. A
// sample of a few bytes can still show a frame again, so a small file can
// make DecodeAll return up to 65536 frames of 2²⁶ pixels each. Where an
// int is 32 bits, DecodeAll and DecodeAllConfig return an UnsupportedError
// for a sequence whose frames hold more pixels together than an int
// counts.
//
// DecodeGainMap reads and checks what DecodeAll reads and checks for a
// still file, the gain map besides, and decodes the primary item and then
// the gain map image one after the other, keeping the base image while
// it decodes the gain map. It returns an UnsupportedError in
// GainMapError, before it decodes the gain map image, for a gain map whose
// frame is larger than that of the primary item in either direction, so
// that the frame that DecodeFrameConfig reports bounds both, and the
// data of the gain map image and the metadata of the 'tmap' item count
// among the copies that add up to no more than the file. It allocates,
// besides the file and those copies, what Decode allocates for the frame,
// at most 64 bytes for each of its pixels with its sides rounded up and
// 5 MiB, and 8 bytes per such pixel more for the base image it keeps, so
// a program that budgets Decode with DecodeFrameConfig budgets
// DecodeGainMap at 72 bytes per pixel in the same way. GainMapImage.HDR
// allocates two linear images of 12 bytes for each pixel of the base
// image, and up to 12 bytes for each pixel of the gain map, which is no
// larger, and checks each against what an int counts before it reads a
// pixel: at most 36 bytes per pixel of the image that DecodeConfig
// reports.
//
// A program that decodes image sequences from untrusted sources therefore
// calls DecodeAllConfig first, as the example for sequences shows. It
// reads and checks what DecodeAll reads and checks before it decodes a
// frame, returns the same errors for it, and reports the colour model
// and size of the frames, their number and their pixels together. The
// program rejects a file whose frames exceed its budget at the rates
// above before calling DecodeAll, taking the size of one frame from
// Config for a sequence and from DecodeFrameConfig for a still file,
// whose frame may be larger than its image. DecodeAllConfig reads the
// file to its end, so the program keeps the bytes it reads and gives them
// to DecodeAll, rather than reading the input twice.
//
// The package keeps no mutable state, so Decode, DecodeConfig,
// DecodeFrameConfig, DecodeAll, DecodeAllConfig, DecodeHDR,
// DecodeHDRConfig, DecodeGainMap, Encode, EncodeAll, EncodeHDR and
// EncodeGainMap may be called from any number of goroutines at once, each
// with its own reader or writer, and the methods of HDRImage and
// LinearImage on different images. GainMapImage.HDR, GenerateGainMap and
// EncodeGainMap only read the GainMapImage and LinearImage they are
// given, so they may be called from several goroutines on the same ones,
// as long as none of them changes them.
//
// Encode takes time and memory in proportion to the number of pixels of
// the image, which the caller controls, and like Decode runs to its end
// once called. On one goroutine it allocates about 13 bytes per pixel in
// all for an opaque image, at 8 or 10 bits, and 21 for one with alpha,
// or 24 at 10 bits, and the AV1
// encoder's search runs in up to GOMAXPROCS goroutines besides the
// caller's, or up to Options.MaxGoroutines if that is fewer, each of
// which allocates about 2 MiB of scratch space more. The output does not
// depend on how many goroutines the search runs in. A program that runs
// many encodes at once bounds how many run, and can set MaxGoroutines to
// keep each to fewer goroutines, and so to fewer cores and less scratch
// space, without lowering GOMAXPROCS for the whole program: when every
// core is busy with other encodes, searching one image in several
// goroutines adds no throughput. Encode rejects a nil image, or one of a size
// outside 1x1 to 65536x65536, with a FormatError before anything is
// allocated or written. Where an int is 32 bits it also rejects, with an
// UnsupportedError, an image whose frame, rounded up to whole superblocks
// of 128x128 samples, holds 2³⁰ samples or more, since its memory could
// not be counted. EncodeHDR checks its Pixels by the same bounds, and
// takes the time and memory of Encode for a 10-bit image, which it codes
// whatever the type of the Pixels.
//
// EncodeAll codes the frames one after another, each as Encode codes an
// image, with its search in as many goroutines, so that what it holds
// besides the frames it is given is the coded frames, which are written
// once all are coded, and what coding one frame allocates. It checks the
// animation before it codes any frame, and rejects with a FormatError
// what Encode rejects of a frame and an animation that the file cannot
// hold as its documentation lists, and with an UnsupportedError more
// than 65536 frames, which DecodeAll does not decode.
//
// EncodeGainMap checks the GainMapImage before it codes anything, codes
// the gain map and then the base image as Encode codes an 8-bit image,
// each with its search in as many goroutines, and holds the coded gain
// map while it codes the base image. The gain map is no larger than the
// base image, so EncodeGainMap takes at most twice the time and memory
// of Encode for the base image, and about 1.5 times for a gain map of a
// quarter of its width and height. GenerateGainMap allocates what
// ultrahdr.GenerateGainMap does: about 30 bytes per pixel of the base
// image with the default options, up to 80 for a multi-channel gain map
// of its full size, and 12 more when it converts the HDR rendition to
// the primaries of the SDR one.
package avif
