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
// DecodeAll returns the frames of an animation, or a still image as an
// Animation of one frame, with its ICC profile, Exif and XMP, as
// webp.DecodeAll and avif.DecodeAll do, and EncodeAll writes an
// Animation, as webp.EncodeAll and avif.EncodeAll do.
// DecodeAllConfig reports, from the headers of the codestream and of its
// frames, what Decode and DecodeAll decode, so that a caller can check it
// against its budget, as webp.DecodeAllConfig and avif.DecodeAllConfig
// let it. DecodeHDR returns high bit depth and HDR images, which Decode
// rejects, with their colour encoding, as avif.DecodeHDR and
// png.DecodeHDR do.
//
// DecodeGainMap reads a still image and the gain map of its 'jhgm' box,
// as avif.DecodeGainMap reads a tone map item, and GainMapImage.HDR
// applies it.
//
// RecompressJPEG writes a JPEG file as a JPEG XL file that holds it
// losslessly, beside Encode, which encodes pixels, and ReconstructJPEG
// writes that JPEG file again, beside Decode, which decodes pixels.
// Importing the package registers the "jxl" format with
// image.RegisterFormat, for a naked codestream and for a file in the
// container format, by their signatures (Sneyers et al. 2025, Section
// 2.1.2). See docs/formats/jpegxl.md for the scope and limitations,
// docs/api.md for the shared API conventions, and PATENTS.md for the
// patent terms.
//
// # Decoding
//
// Decode decodes a still image, in a naked codestream or a file in the
// container format, of level 5 or 10: a codestream of one frame, Modular
// or VarDCT, or of several that it composites into one image as libjxl's
// decoder does by default, besides a preview frame, which it skips, and
// the LF frames that code the LF images of VarDCT frames. Frames are
// layers blended onto each other by the blend mode of each channel, or
// reference frames that are kept and not displayed; they may be cropped,
// larger than the image or at negative offsets, and are kept in four
// reference slots, before or after their colour transform (Sections
// 3.2.4 and 9.3.2). A frame may code its colour and extra channels at a
// half, a quarter or an eighth of its resolution, as cjxl --resampling
// and --ec_resampling write them, which Decode upsamples to it (Sections
// 3.2.3 and 7.3), and may draw patches, rectangles of the frames kept in
// the reference slots, blended onto it at the positions that it lists
// (Section 7.1.2), as cjxl codes repeated content such as text.
//
// A frame may also draw splines, curves through control points, whose
// colour and thickness vary along them (Section 7.1.1). Decode draws
// them onto the colour channels after the patches and before upsampling,
// where libjxl's decoder draws them. It returns an UnsupportedError when
// the estimated area of the curves exceeds the point at which that
// decoder warns, which it still draws.
//
// It returns the image turned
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
//   - CMYK, an image of a CMYK ICC profile whose colour channels are C,
//     M and Y and whose black extra channel is K: an *image.CMYK, as
//     image/jpeg returns an Adobe CMYK JPEG file, of 8 bits whatever the
//     bit depth. JPEG XL codes the most ink as 0 (libjxl's
//     lib/include/jxl/cms_interface.h), so each sample is inverted, from
//     v to 255 − v once scaled, into the convention of image.CMYK. The
//     profile is recognised by the colour space of its header, CMYK, and
//     is not applied; DecodeAll returns it.
//
// Integer samples of other bit depths, from 1 to 16 bits, are scaled to
// 8 bits, or to 16 when a channel has more than 8 and the image is not
// CMYK, by v · (2^n − 1) / (2^b − 1), rounded to the nearest. The alpha
// is that of the first alpha channel, and K that of the first black
// channel; other extra channels, such as depth, are not returned.
// Colour premultiplied by alpha is clamped to the alpha, which lossy
// coding or scaling may make it exceed.
//
// Spot colour channels are rendered into the colour channels, as
// libjxl's decoder renders them by default, and are not returned
// (Section 4.3.6): each, in the order of the image header, is the alpha
// of a layer of its colour over the image, times its solidity, so that
// a colour sample v becomes m · c + (1 − m) · v, where c is the
// component of the colour of the channel and m its sample times the
// solidity; a greyscale image takes the first component, red. They are
// rendered once the frames are composited, into the samples of the
// colour space of the image; into an XYB frame that replaces the whole
// canvas and is not kept for a later frame after its colour transform,
// as the one frame of a lossy image is, libjxl renders them into the
// linear light of the primaries of the image, before its transfer
// function, and so does Decode.
//
// The samples that a lossless frame codes at the resolution of the image
// are returned as they are, unless a spot colour is rendered into them.
// Where libjxl's decoder computes in floating point, to reconstruct a
// VarDCT frame, filter it, convert XYB to the colour encoding of the
// image, upsample the colour or an extra channel that a frame codes at a
// lower resolution, blend a frame or render a spot colour, the samples
// are its results within the rounding of float32, rounded to the nearest
// integer; libjxl dithers those of 8-bit output, which the package does
// not.
//
// # Animation
//
// DecodeAll decodes an animation as libjxl's decoder does by default,
// with coalescing: each displayed frame that has a duration or is the
// last is returned as a Frame whose image is the whole image, once that
// frame and the frames of no duration before it, which are its layers,
// are composited as the frames of a still image are, turned by the
// orientation as Decode turns a still image. Frame.Duration is the ticks
// of the frame times the denominator over the numerator of the ticks per
// second of the animation header (Section 3.1.3), rounded to the nearest
// nanosecond, and Animation.LoopCount is the loop count of that header,
// 0 meaning without end, or 1 for a still image. A loop count that an int
// cannot hold, and a duration that a time.Duration cannot hold, return an
// UnsupportedError; timecodes and the names of frames are not returned.
// Decode and DecodeConfig return an UnsupportedError for an animation, as
// webp.Decode and avif.Decode do, so that a caller can tell it from a
// still image.
//
// EncodeAll writes an animation as one frame for each Frame, coded as
// Encode codes an image, lossy by default and lossless with
// Options.Lossless, but for the reversible colour transforms below. The
// first frame covers the whole image, and each frame after it the
// bounding rectangle of the pixels that differ from the frame before it,
// or the pixel at the top left when none does, and replaces that region
// of the canvas that the frame before leaves, so that frames given whole
// are written smaller where their pixels stay the same, as cjxl writes
// the cropped frames of GIF and APNG files. The rule is fixed, for the
// reason PATENTS.md gives: no region is chosen by the size that it codes
// to, and no frame refers to anything but the canvas before it or draws
// a patch. The
// animation header has 1000 ticks per second, so that each duration is
// written rounded to the nearest millisecond, as DecodeAll returns it,
// and the loop count of the Animation. The frames share the colour form
// of the image header, which they choose together as one image chooses
// it for Encode.
//
// A lossless frame of an animation is coded without the reversible colour
// transforms (RCT, Section 5.1.1) that Encode tries for each group, for
// the reason that PATENTS.md gives, so that its files are about 1.2 times
// the size that they would be with them; docs/benchmarks.md gives the
// figures measured against cjxl.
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
// decode:
//
//   - More than 65536 frames, and, from Decode and DecodeConfig, an
//     animation, which DecodeAll decodes.
//   - Noise, and splines whose estimated area exceeds the point at which
//     libjxl's decoder warns, which it still draws.
//   - Patches that draw more than 16 times the pixels of their frame or
//     hold more blendings than the bound that libjxl's decoder checks as
//     they grow, both of which it decodes.
//   - Floating-point samples and integers of more than 16 bits, in the
//     colour channels or the alpha channel, and the PQ and HLG transfer
//     functions, of high bit depth and HDR images, which DecodeHDR
//     returns.
//   - A colour space other than RGB and greyscale, and an XYB image of
//     an ICC profile or of another colour encoding that libjxl's decoder
//     converts to only with a colour management system.
//   - A CMYK image with an alpha channel, which image.CMYK does not hold,
//     or of floating-point samples or integers of more than 16 bits,
//     which DecodeHDR does not return either; a CMYK profile without a
//     black channel, which libjxl's decoder rejects too, or of a
//     greyscale image; and a black channel without a CMYK profile.
//   - More than one LF frame of a level before the frame that uses it,
//     which cjxl does not write.
//   - A file whose 'jxlp' boxes are out of order.
//
// DecodeConfig reads only the headers, and returns the errors that Decode
// returns for them; a file whose frames are malformed or use a feature
// above returns its error only from Decode. DecodeAllConfig reads the
// headers of the frames besides, and returns the errors that Decode and
// DecodeAll return for them, those of the frames above included, but not
// those of the sections of the frames, which it skips, or of the boxes
// after the codestream.
//
// # HDR and linear light
//
// A high bit depth is not what makes an image HDR: its transfer function
// does. Decode returns an UnsupportedError for the PQ and HLG transfer
// functions, rather than signal values that a caller would read as SDR
// pixels, and for samples that no type of image/color holds:
// floating-point samples and integers of more than 16 bits. DecodeHDR
// returns those images, and those that Decode returns, as an HDRImage:
// the Pixels, the colour encoding of the image header in Color, and the
// Exif and XMP that DecodeAll returns. DecodeHDRConfig returns the size,
// the colour model and the Color, and the pixels of the frames as
// DecodeAllConfig counts them, without decoding the image.
//
// The Pixels of an image of floating-point samples, or of integers of
// more than 16 bits in its colour or alpha channel, are a *FloatImage:
// four float32 samples for each pixel, red, green, blue and alpha, grey
// in the first three for a greyscale image and an alpha of 1 for an
// opaque one, premultiplied when the alpha channel is associated. Its
// samples are the floating-point samples that libjxl's decoder returns,
// of every channel, which lie outside [0, 1] where the image codes them
// so, such as HDR values of linear light or colours outside the gamut of
// the primaries: an integer of n bits that a lossless frame codes is
// v / (2^n − 1), as libjxl converts it, and a channel of integers that a
// lossy frame reconstructs in floating point, such as 8-bit colour with
// a floating-point alpha channel, is not rounded to n bits. Every other
// image, PQ and HLG of 16 bits or fewer among them, is in the types and
// with the samples that Decode returns: their non-linear signal.
//
// Color holds the colour encoding of the image header as it codes it:
// the colour space, white point, primaries and transfer function, or the
// ICC profile embedded in their place, the rendering intent, and the
// tone mapping fields, such as the intensity target, the upper bound of
// the luminance of the image in cd/m². Color.Space returns the colour
// space of the samples, and Transfer.HDR reports whether it is PQ or
// HLG. HDRImage.Linear converts the Pixels to a LinearImage of linear
// light, relative to SDR white, from sRGB, PQ, HLG or linear light with
// the BT.709, Display P3 or BT.2100 primaries and the D65 white point;
// an ICC profile, and any other colour encoding, are an UnsupportedError
// rather than taken for sRGB. The linear and sRGB samples of a
// FloatImage are converted without clamping, so its out-of-gamut colours
// and values above 1 are kept, and its PQ and HLG signals are clamped to
// [0, 1], the domain of their functions. Nothing is
// clipped or tone-mapped implicitly: LinearImage.ToneMap,
// ConvertPrimaries and SRGB make the SDR rendition of an HDR image, step
// by step, and PQ and HLG encode it again. The colour handling is that of
// the avif and png packages, and is written from ITU-R BT.2100, BT.709,
// Report ITU-R BT.2408, CSS Color Module Level 4 and, for the tone curve,
// Reinhard et al. (2002). The package does not apply the tone mapping
// fields: it returns them, and a caller that tone-maps can take the
// headroom from them, such as the intensity target divided by the
// luminance of SDR white.
//
// An XYB image of the PQ or HLG transfer function, which cjxl writes of
// an HDR image unless it is lossless, is converted from XYB to the PQ or
// HLG signal as libjxl's decoder converts it: linear light of 1 at the
// intensity target of the image, encoded by the inverse of the PQ EOTF
// of ITU-R BT.2100, or taken to scene light by the inverse of the HLG
// OOTF for a display of the intensity target and encoded by the HLG
// OETF. Nothing else is tone-mapped. A pixel whose luminance is at most
// 0, which only the ringing of lossy coding gives, is black, where libjxl
// below an intensity target of about 300 cd/m² multiplies it by a
// meaningless ratio. The package does not encode high bit depth and HDR
// images.
//
// # Gain maps
//
// DecodeGainMap reads a still image and the gain map that its 'jhgm' box
// holds, as JxlGainMapReadBundle in libjxl's lib/extras/gain_map.cc reads
// that bundle: a version byte, gain map metadata, a colour-encoding
// bundle, a compressed ICC profile and a naked codestream. A 'brob' box
// whose inner type is 'jhgm' is the same bundle, compressed. The primary
// image is the base image, which Decode returns. The codestream is the
// gain map image, greyscale or RGB, and its samples are the gain map
// rather than a colour-managed photograph.
//
// GainMapMetadata has the fields and units of avif.GainMapMetadata, so
// that metadata is copied between a JPEG XL file, an AVIF file and an
// Ultra HDR JPEG file field by field. The fractions of the bundle are
// converted as internal/gainmap converts ISO 21496-1 metadata, as
// libultrahdr converts them. The text of that specification is not used
// here.
//
// With no 'jhgm' box, DecodeGainMap returns the base image, a nil gain
// map and a nil error. A gain map that cannot be used does the same, and
// GainMapError says why: a version other than 0, metadata whose base
// rendition is the HDR one or whose alternate headroom is not greater
// than the base one, a colour encoding that Color.Space cannot convert
// when the metadata does not say to use the colour space of the base
// image, a second box, or a gain map codestream that the still-image
// decoder does not support. An animation, or a still image of several
// frames, is an UnsupportedError from DecodeGainMap, before a gain map
// is decoded. Decode, DecodeConfig, DecodeHDR, DecodeHDRConfig,
// DecodeAll, DecodeAllConfig and image.Decode ignore the box.
//
// GainMapImage.HDR applies the gain map as avif.GainMapImage.HDR does,
// with internal/gainmap, after converting the base image to linear light
// as HDRImage.Linear does. It returns ErrNoGainMap when the image has no
// gain map. The result has the primaries of the colour space the gain
// map is applied in: that of the base image, or, when the metadata says
// so, that of the alternate rendition, to which the base image is
// converted first.
//
// GenerateGainMap computes the gain map that turns an SDR rendition
// into an HDR one, as avif.GenerateGainMap does, with the same options
// and defaults, and describes the alternate rendition by the primaries
// of the base image and the PQ transfer function. The base image is the
// SDR rendition only.
//
// EncodeGainMap writes that image. The base image is coded as Encode
// codes one, lossily at Options.Quality or losslessly, and its Exif and
// XMP are those of the GainMapImage. A lossy base is converted to XYB
// as sRGB, so its colour encoding must be the sRGB one Encode writes,
// in BT.709 primaries. A lossless base may name other primaries: the
// colour encoding then replaces the one Encode writes, when it matches
// the channels of the image. The tone mapping stays an intensity target
// of 255.
//
// The gain map is coded by the lossless path of the still-image
// encoder, so its samples come back exactly, as one naked codestream
// of level 5. A single-channel gain map is greyscale and a
// multi-channel one is RGB, except that an image whose red, green and
// blue are equal in every pixel is greyscale, as that encoder codes
// it. The codestream uses the tools that encoder already uses, and no
// others. It is not lossy, and there is no gain map on an animation.
//
// The bundle is version 0, the metadata that internal/gainmap
// serializes, the colour encoding of Alternate when the header writer
// can write it, AlternateICC compressed with the ICC writer of
// internal/jxl, and the naked codestream. The box is not
// Brotli-compressed. The backward direction, which would make the base
// image the HDR rendition, is never written. A gain map whose alternate
// headroom is not greater than the base one, an alpha channel on the
// gain map, and a base image whose transfer function is not sRGB are
// an UnsupportedError, before anything is written.
//
// This product includes Gain Map technology under license by Adobe.
//
// The notice is the one that Adobe's Gain Map Specification Patent
// License requires; PATENTS.md records why the package relies on it, and
// the other patents that concern reading, applying, generating and
// writing gain maps.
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
// Repeated content of a still image is also stored once, in a
// reference-only frame, and drawn back onto the displayed frame by
// adding, as PATENTS.md records, in a lossy frame and a lossless one
// alike. An image with none is the single frame above. EncodeAll writes
// no patches.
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
// side and 2^28 in all, are not encoded. Nor are previews, progressive
// passes, and high bit depth and HDR images. EncodeAll encodes
// animations, as the section on them describes.
//
// # JPEG recompression
//
// RecompressJPEG recompresses a JPEG file losslessly (Sneyers et al.
// 2025, Sections 1.1.13 and 2.4.3): it does not decode the pixels, but
// codes the quantised DCT coefficients of the JPEG file as one VarDCT
// frame, and what else the file holds in a 'jbrd' box of reconstruction
// data, from which a decoder such as djxl writes the JPEG file again
// byte for byte. Decode decodes the file as it decodes any VarDCT frame,
// to the samples that djxl decodes. The JPEG file is parsed from ITU-T
// T.81 (1992), and the frame and the reconstruction data are laid out as
// libjxl's encoder lays them out, so that its decoder writes the JPEG
// file again:
//
//   - The frame is in the colour space of the JPEG file, YCbCr, RGB or
//     greyscale, without XYB, with the chroma subsampling of the file, and
//     every block a DCT of 8 × 8 coded with the quantisation tables of the
//     file, so that its coefficients are those of the JPEG file. It
//     neither predicts the chroma from luma nor has restoration filters.
//   - The ICC profile of the APP2 segments of the JPEG file is the colour
//     encoding of the image, which is otherwise sRGB. The first Exif and
//     the first XMP of APP1 segments go in an 'Exif' and an 'xml ' box,
//     uncompressed, so that DecodeAll returns them, and the orientation of
//     the Exif is that of the image header, so that Decode turns the
//     image by it.
//   - The reconstruction data hold the Huffman tables and the scans, and
//     the other segments and the bytes between segments and after EOI,
//     which are not compressed.
//
// The files are about 86% of the size of the JPEG files, a little larger
// than those of cjxl --lossless_jpeg=1, which chooses more of the coding
// from the statistics of the file, such as the prediction of the chroma
// from luma; docs/benchmarks.md gives the figures measured on the JPEG
// files of the tests.
//
// RecompressJPEG returns a FormatError for a file that is not a JPEG
// file, io.ErrUnexpectedEOF for one that ends early, and an
// UnsupportedError for one that it does not recompress, which JPEG XL
// cannot hold or libjxl's encoder rejects:
//
//   - A lossless, hierarchical or arithmetic-coded JPEG file, samples of
//     12 bits, a DNL marker, and a second DRI segment.
//   - Other than 1 or 3 components, such as CMYK, sampling factors that no
//     chroma subsampling of JPEG XL gives, such as 4:1:1, and an RGB file
//     of subsampled components.
//   - A quantisation table that no component uses, which a file that
//     image/jpeg writes of a greyscale image holds, a ratio of the
//     quantisation of luma to that of chroma of 256 or more, and DC
//     coefficients beyond ±2047.
//   - An ICC profile in chunks out of order, empty, or of a colour space
//     other than RGB and greyscale.
//   - A file that is not written again byte for byte from what the
//     reconstruction data hold, or beyond the limits of their fields.
//
// # JPEG reconstruction
//
// ReconstructJPEG writes the JPEG file that a JPEG XL file holds
// losslessly, byte for byte as djxl writes it, whether RecompressJPEG or
// cjxl --lossless_jpeg=1 wrote the file. It does not decode the pixels:
// it reads the reconstruction data of the 'jbrd' box, which hold the
// segments, the Huffman tables and the scans of the JPEG file, and
// completes them with the quantised DCT coefficients and the
// quantisation tables of the one VarDCT frame of the codestream, taking
// back the prediction of the chroma from luma that cjxl makes, with the
// ICC profile of the codestream, and with the Exif and the XMP of the
// first 'Exif' and 'xml ' boxes, decompressed from a 'brob' box as cjxl
// writes them by default. libjxl's decoder uses the 'jbrd' box only
// before the first frame, after the image headers, where cjxl puts it
// between two 'jxlp' boxes.
//
// ReconstructJPEG returns an UnsupportedError for a file without a
// 'jbrd' box, a naked codestream among them, for one whose 'jbrd' box
// comes after the start of the first frame, and for reconstruction data
// of an ICC profile in an image that has none, from which libjxl's
// decoder writes a profile that it makes of the colour encoding. It
// returns a FormatError for reconstruction data that libjxl's reader
// rejects, and for a file whose codestream or metadata cannot complete
// the JPEG file that they describe:
//
//   - A codestream of other than one frame, besides a preview, or a frame
//     that is not VarDCT, that is XYB, upsampled or cropped, that uses an
//     LF frame, or that is larger than 65535 pixels on a side, the most
//     that a JPEG file holds.
//   - A colour correlation other than the factors of the tiles, a
//     quantisation table of DCT8 that is not a RAW table of the
//     denominator 1/2040 and of weights below 65536, as cjxl writes those
//     of the JPEG file, a varblock other than DCT8, two channels that
//     give one quantisation table different values, and a DCT
//     coefficient beyond ±4095.
//   - Missing 'Exif' or 'xml ' boxes for the segments that the
//     reconstruction data mark as theirs, boxes or segments of sizes that
//     differ, and more than one Exif or XMP.
//
// # Untrusted input
//
// Decode, DecodeConfig, DecodeAll, DecodeAllConfig, DecodeHDR,
// DecodeHDRConfig and DecodeGainMap are written to be fed arbitrary
// bytes: malformed input returns an error rather than a panic, and no
// allocation is sized from a
// field of the file before it is checked against the limits of the format
// and the bytes it describes are known to be present.
//
// Decode and DecodeAll read the file to its end and keep its codestream
// in memory, and DecodeAll the boxes of the container besides, which add
// up to no more than the file, and the Exif and XMP that it decompresses
// from 'brob' boxes, of up to 16 MiB each, which a few bytes of Brotli
// can expand to. DecodeHDR reads and keeps what DecodeAll does.
//
// DecodeGainMap reads and keeps what DecodeAll does, and the base image,
// of at most 8 bytes per pixel, while it decodes the gain map
// codestream, which takes what Decode takes for that codestream. The
// pixels of both codestreams count toward the limits Decode documents:
// together they must fit in an int, where an int is 32 bits. A 'brob'
// box of the 'jhgm' box is decompressed to at most 16 MiB plus 64 KiB
// plus 16 bytes per pixel of the base image, and a larger expansion is
// an UnsupportedError in GainMapError before the rest of the bundle is
// read. GainMapImage.HDR allocates two linear images of 12 bytes per
// pixel of the base image and up to 12 bytes per pixel of the gain map,
// at most 36 bytes per pixel of the base image.
//
// DecodeConfig reads past the boxes before
// the codestream without keeping them, and the codestream up to the end
// of its headers, the embedded ICC profile included,
// and at most 1 KiB or twice their bytes, whichever is more, and
// allocates in proportion to what it reads; it decodes the ICC profile,
// of up to 256 bytes for each byte of its stream and up to 16 MiB, the
// bound beyond which it returns an UnsupportedError, but no frame.
// DecodeAllConfig reads what DecodeConfig reads, and then the header and
// the table of contents of each frame up to the last, of which it holds
// at most twice the bytes of one frame header and table of contents, at
// least 1 KiB, besides those of the sections it reads with them, and
// skips the sections by the sizes that the table of contents gives
// without keeping them, so that it allocates in proportion to the
// headers and the tables of contents, whatever the size of the frames.
// DecodeHDRConfig reads what DecodeAllConfig reads.
//
// The size of the image is bounded by the level of the codestream (Section
// 2.4.6): 2^18 pixels on a side and 2^28 in all for level 5, the level of
// a file without a 'jxll' box, and 2^30 and 2^40 for level 10, and so is
// the size of each frame, which may be larger than the image. A still
// image or an animation may be composited from up to 65536 frames, so the
// size that DecodeConfig reports does not bound what Decode and DecodeAll
// do: a file of a few
// bytes for each frame can declare frames of the largest size that the
// level allows, as it can for libjxl's decoder. AnimationConfig.FramePixels
// from DecodeAllConfig bounds it, and the patches of a frame may draw at
// most 16 times its pixels, beyond which Decode returns an
// UnsupportedError. An LF frame, of which there is at most
// one of each level before each frame, is the image scaled down by 8 or
// more on each side. Where an int is 32 bits, an image or a frame of more
// samples than an int counts, or frames of more pixels together, return
// an UnsupportedError, the image from DecodeConfig too, so that the sizes
// reported are ones that Decode counts.
//
// What Decode and DecodeAll allocate grows with the pixels of the frames
// they decode, which AnimationConfig.FramePixels from DecodeAllConfig
// counts: for each frame but the preview frame and LF frames, the larger
// of its upsampled size and the size of the image, onto which it is
// composited. Decoding the files that cjxl and Encode write
// of the images of the corpus of the tests, of 8 and 16 bits, with and
// without alpha, lossy and lossless, takes in all at most 160 bytes for
// each of these pixels and 1 MiB besides about twice the file, with
// Decode and with DecodeAll alike, as the interop tests check, and so
// does decoding the still images of several frames and the animations of
// the conformance suite and of the tests, with frames larger than the image and many
// small ones, and decoding with DecodeHDR the files that cjxl writes of
// the corpus as 32-bit floating-point samples, lossy and lossless, and
// as 16-bit PQ, of whose pixels the *FloatImage holds 16 bytes each.
// HDRImage.Linear allocates 12 bytes for each pixel besides. That is a
// measure of those files, not a bound: the internal/jxl package
// documents the bounds of each part of the decoder for any file.
//
// A file of a few dozen bytes can declare an image of 2^28 pixels, and a
// container a level-10 image of far more, so a program that decodes
// images from untrusted sources bounds the work itself, as the package
// example shows:
//
//   - It limits the bytes it reads, for example with io.LimitReader or
//     http.MaxBytesReader, since Decode keeps the whole file in memory.
//   - It calls DecodeAllConfig first and rejects a file whose
//     FramePixels exceed its memory budget before calling Decode or
//     DecodeAll, giving them the bytes that DecodeAllConfig read rather
//     than reading the input twice. DecodeAllConfig reads the codestream
//     to the end of its last frame, so those bytes are about the file.
//     Before DecodeHDR, whose images DecodeAllConfig may reject, it calls
//     DecodeHDRConfig and checks its FramePixels in the same way.
//   - It bounds how many decodes run at once. Like image/jpeg and
//     image/png, Decode takes no context: a reader that returns an error,
//     such as one that checks a context, stops Decode only while it is
//     reading the file, before it decodes anything, and not once it is
//     decoding.
//
// RecompressJPEG takes untrusted input too. It reads a JPEG file of at
// most 1 GiB, of an image of at most 2^28 pixels, the size that level 5
// allows, and returns an UnsupportedError for a larger file once it has
// read 1 GiB of it, and for a larger image once it has read the frame
// header, before it allocates the coefficients. It keeps the file in
// memory; recompressing a JPEG file of the photograph of the corpus tiled
// to 3000 × 2248 pixels holds at most about 22 bytes per pixel at once
// besides the file, without chroma subsampling, and allocates in all up
// to about 350, most of it short-lived. A program that recompresses JPEG
// files from untrusted sources limits the bytes it reads and checks the
// size that image/jpeg.DecodeConfig reports against its memory budget,
// as the example of RecompressJPEG shows.
//
// ReconstructJPEG takes untrusted input too, and is bounded as Decode is:
// it reads the file to its end and keeps it in memory, with its boxes,
// and returns an UnsupportedError for an ICC profile of more than 16 MiB.
// The frame is no larger than the image whose size DecodeConfig reports,
// and no larger than 65535 pixels on a side. What it allocates grows with
// the size of the image: it keeps the quantised coefficients of the
// frame, 2 bytes for each coefficient of each component, and the JPEG
// file, which it writes only once it has reconstructed it whole, so that
// nothing is written with an error. Reconstructing the JPEG files of the
// tests, from the files that cjxl and RecompressJPEG write, takes in all
// at most 32 bytes per pixel and 1 MiB besides about twice the file, as
// the interop tests check, and about 24 for the photograph of the corpus
// tiled to 3000 × 2248 pixels without chroma subsampling. A program that
// reconstructs JPEG files from untrusted sources limits the bytes it
// reads and checks the size that DecodeConfig reports against its memory
// budget first, as the example of ReconstructJPEG shows.
//
// The package keeps no mutable state, so Decode, DecodeConfig, DecodeAll,
// DecodeAllConfig, DecodeHDR, DecodeHDRConfig, DecodeGainMap, Encode,
// EncodeAll, RecompressJPEG and ReconstructJPEG may be called from any
// number of goroutines at once, each with its own reader or writer, and
// each runs in the goroutine that calls it. GainMapImage.HDR only reads
// the GainMapImage it is given, so several goroutines may call it on the
// same one as long as none of them changes it.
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
//
// EncodeAll checks every frame, its size and the animation before it
// reads a pixel, and takes time in proportion to the pixels of all the
// frames. It reads each frame twice, once to choose the colour form of
// the image header and once to code it, holds the samples of the frame
// it codes, as Encode holds those of an image, and those of the frame
// before it, to which it compares them, and holds the codestream of the
// whole animation until it writes the file.
package jpegxl
