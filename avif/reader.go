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

package avif

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"reflect"
	"slices"
	"time"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// The "avif" format is registered with the 'ftyp' box of a file whose
// major_brand is 'avif' (AVIF Section 6.2), which is how libavif and
// Encode write a still image. A file that lists the brand only among its
// compatible_brands is read by Decode, but not recognised by
// image.Decode.
func init() {
	image.RegisterFormat("avif", "????ftypavif", Decode, DecodeConfig)
}

// Decode reads an AVIF image from r and returns it as an image.Image,
// whose bounds start at the origin. The type of the image is described
// in the package documentation.
//
// Decode reads r to its end. A file cut short returns
// io.ErrUnexpectedEOF, a malformed file a FormatError, and a file that
// uses a feature outside the package's scope, an image sequence among
// them, an UnsupportedError. An error from r is returned as is.
func Decode(r io.Reader) (image.Image, error) {
	f, err := read(r, heif.WithData, false)
	if err != nil {
		return nil, err
	}
	return decode(f)
}

// decode decodes the image of a file that read has read.
func decode(f *file) (image.Image, error) {
	p, err := f.color.decode()
	if err != nil {
		return nil, convertError(err)
	}
	var a *ycbcr.Planes
	if f.alpha != nil {
		if a, err = f.alpha.decode(); err != nil {
			return nil, convertError(err)
		}
	}
	toImage := ycbcr.ToImage
	if f.hdr {
		toImage = ycbcr.ToHDRImage
	}
	m, err := toImage(p, f.description, a, f.premultiplied)
	if err != nil {
		return nil, convertError(err)
	}
	return f.placement.apply(m), nil
}

// DecodeConfig returns the colour model and dimensions of an AVIF image
// without decoding it. The colour model and dimensions are those of the
// image that Decode returns, after its transformative properties;
// DecodeFrameConfig returns those of the frame that Decode decodes.
//
// DecodeConfig reads r to its end, as Decode does, and parses the
// container and the headers of the AV1 data, but decodes no tile, so it
// allocates in proportion to the file and not to the image. It returns
// the errors that Decode returns for them, and those that Decode returns
// for a colour description or a format that the package does not
// convert.
func DecodeConfig(r io.Reader) (image.Config, error) {
	f, err := read(r, heif.WithData, false)
	if err != nil {
		return image.Config{}, err
	}
	return f.config(), nil
}

// DecodeFrameConfig returns the colour model and dimensions of the
// coded frame of an AVIF image, before its transformative properties,
// without decoding it, or for a grid those of its tiles together, before
// they are cropped to its output size. Where the tiles of an alpha grid
// are together larger in either direction, cropped to the same output
// size, it reports their size in that direction, so that the size covers
// both frames that Decode decodes. Decode decodes and converts the whole frame
// before it crops, rotates or mirrors it, so the time and memory that
// Decode takes follow this size, not the size that DecodeConfig
// reports, which a clean aperture can make far smaller than the frame.
// A caller that decodes untrusted input checks this size against its
// budget, as the example shows.
//
// DecodeFrameConfig reads r to its end and returns the errors that
// DecodeConfig returns, for the same files. The colour model is that of
// the image that Decode returns.
func DecodeFrameConfig(r io.Reader) (image.Config, error) {
	f, err := read(r, heif.WithData, false)
	if err != nil {
		return image.Config{}, err
	}
	w, h := f.frameSize()
	return image.Config{ColorModel: f.model, Width: w, Height: h}, nil
}

// DecodeHDR reads a still AVIF image from r and returns its pixels with
// the colour description and HDR metadata that describe them, whatever
// its transfer characteristics: an image of the PQ or HLG transfer
// characteristics of HDR, which Decode returns an UnsupportedError for
// rather than signal values that would be read as SDR pixels, or of any
// other. The Pixels are those that Decode would return for the samples,
// and HDRImage.Linear converts them to linear light. The Color holds the
// colour description that applies, as Decode takes it, the 'mdcv' and
// 'clli' properties of the primary item, and its ICC profile; the Exif
// and XMP are those that DecodeAll returns.
//
// DecodeHDR returns the errors of Decode, but for the transfer
// characteristics, and those of DecodeAll for the metadata, so that it
// may fail on a file that Decode reads: an 'mdcv' or 'clli' property
// other than the 24 or 4 bytes of its fields, or more than one of either
// for an item, returns a FormatError, as it does for Decode. It returns
// an UnsupportedError for an image sequence, whose frames DecodeAll
// returns.
func DecodeHDR(r io.Reader) (*HDRImage, error) {
	f, err := read(r, heif.WithMetadata, true)
	if err != nil {
		return nil, err
	}
	m, err := decode(f)
	if err != nil {
		return nil, err
	}
	// heif.Read returns the metadata as copies, so that the HDRImage
	// does not keep the whole file in memory.
	return &HDRImage{Pixels: m, Color: f.hdrColor(), Exif: f.metadata.Exif, XMP: f.metadata.XMP}, nil
}

// DecodeHDRConfig returns the colour model and size of the Pixels that
// DecodeHDR returns, the size of the frame that it decodes, and the
// colour description, without decoding the image, as DecodeConfig and
// DecodeFrameConfig do for Decode. It reads r to its end and returns the
// errors that DecodeHDR returns but for those of decoding the tiles, so
// a caller that decodes untrusted input checks the frame size against
// its budget before calling DecodeHDR, as it checks that of
// DecodeFrameConfig before calling Decode.
func DecodeHDRConfig(r io.Reader) (HDRConfig, error) {
	f, err := read(r, heif.WithMetadata, true)
	if err != nil {
		return HDRConfig{}, err
	}
	w, h := f.frameSize()
	return HDRConfig{Config: f.config(), FrameWidth: w, FrameHeight: h, Color: f.hdrColor()}, nil
}

// DecodeGainMap reads a still AVIF image from r and returns its primary
// image, the base image that Decode returns, and, when the file signals
// one, the gain map that a tone map derived image item ('tmap', AVIF
// Section 4.2.2) applies to it, with the gain map metadata and the
// colour description of the alternate rendition that it makes.
// GainMapImage.HDR applies it. The Exif and XMP are those that DecodeAll
// returns, and the colour description of the base image that which
// DecodeHDR returns.
//
// AVIF leaves the syntax of the 'tmap' item to HEIF, whose text is not
// used here, so DecodeGainMap finds the gain map as libavif v1.4.2 does
// (avifDecoderFindGainMapItem in src/read.c). A file signals one when
// its 'ftyp' box lists the 'tmap' brand and the first 'altr' entity group
// (Section 5.1) that lists the primary item lists a 'tmap' item before
// it, the first 'tmap' item, in the order of the 'iinf' box, whose first
// 'dimg' input is the primary item. Its second input, the gain map
// image, is an AV1 image item or a grid of them, read as Decode reads the
// primary item, and the item data of the 'tmap' item is an 8-bit version,
// 0, and the gain map metadata, which DecodeGainMap reads as libultrahdr
// reads ISO 21496-1 metadata, and of which it rejects bytes after the
// values for writer version 0, as libavif does.
//
// The 'ispe' property of the 'tmap' item must give the size of the
// primary item, and the item may carry no transformative property. The
// gain map image carries those of the primary item, as libavif writes
// and requires them, and is transformed with the base image, so that
// each of its pixels stays with the pixels of the base image it covers;
// it may be smaller than the base image, but must have its aspect ratio,
// and the frame it decodes may be no larger than that of the primary
// item in either direction, so that DecodeFrameConfig bounds both. A
// gain map image with a 'clap' property must be of the size of the
// primary item, whose clean aperture it then shares.
//
// Errors in the primary image are returned as the error, as Decode
// returns them, and so are those of the metadata items, as DecodeAll
// returns them. Errors in the gain map, the 'tmap' item, its metadata or
// the entity group leave the base image usable, so they are returned in
// GainMapError instead, with a nil error. A 'tmap' item of a version
// other than 0, metadata of a minimum version other than 0, metadata
// whose base image is the HDR rendition, by the backward direction flag
// or, as libavif writes it, by a base headroom greater than the
// alternate one, and a gain map image that the package does not decode
// or that is larger than the base image return an UnsupportedError. A
// malformed 'tmap' item, gain map image or metadata returns a
// FormatError, and so does metadata whose two headrooms are equal, which
// libavif writes for an HDR rendition nowhere brighter than SDR white and
// never applies; a gain map image that extends past the end of the file
// returns io.ErrUnexpectedEOF. Nothing about the gain map makes
// DecodeGainMap fail on a file that Decode and DecodeAll read.
func DecodeGainMap(r io.Reader) (*GainMapImage, error) {
	h, err := heif.Read(r, heif.WithGainMap)
	if err != nil {
		return nil, convertError(err)
	}
	return decodeGainMap(h)
}

// decodeGainMap decodes what heif.Read read with heif.WithGainMap as
// DecodeGainMap returns it.
func decodeGainMap(h *heif.File) (*GainMapImage, error) {
	f, err := parse(h, false)
	if err != nil {
		return nil, err
	}
	var gm *file
	var md *GainMapMetadata
	gmErr := convertError(h.GainMapError)
	if h.GainMap != nil {
		gm, md, gmErr = parseGainMap(h, f)
	}
	m, err := decode(f)
	if err != nil {
		return nil, err
	}
	// heif.Read returns the metadata as copies, so that the GainMapImage
	// does not keep the whole file in memory.
	g := &GainMapImage{Base: m, Color: f.hdrColor(), Exif: h.Metadata.Exif, XMP: h.Metadata.XMP, GainMapError: gmErr}
	if gm == nil {
		return g, nil
	}
	if g.GainMap, err = decode(gm); err != nil {
		g.GainMapError = err
		return g, nil
	}
	g.Metadata, g.Alternate = md, alternateColor(h.GainMap)
	return g, nil
}

// parseGainMap parses the gain map of h, whose primary image base is,
// and its metadata, checking everything that DecodeGainMap checks before
// it decodes the gain map image.
func parseGainMap(h *heif.File, base *file) (*file, *GainMapMetadata, error) {
	g := h.GainMap
	iso, n, err := gainmap.ParseISO(g.Metadata)
	if err != nil {
		// libavif marks a base image that is the HDR rendition by a base
		// headroom greater than the alternate one, for which it applies
		// the gain map with a negative weight (avifGetGainMapWeight in
		// src/gainmap.c), and does not set the backward direction flag
		// (avifWriteGainmapMetadata in src/write.c). ParseISO has read
		// the headrooms when Metadata.Validate rejects them.
		if md := &iso.Metadata; md.HDRCapacityMin > md.HDRCapacityMax {
			return nil, nil, UnsupportedError("gain map metadata whose base image is the HDR rendition")
		}
		return nil, nil, convertError(err)
	}
	// libavif reads no bytes after the metadata of a writer version it
	// knows, 0, and rejects them (avifParseToneMappedImageBox in
	// src/read.c); a later writer version may add fields.
	if _, writer, _ := gainmap.ISOVersion(g.Metadata); writer == 0 && n != len(g.Metadata) {
		return nil, nil, FormatError("bytes after the gain map metadata of writer version 0")
	}
	p, m := &h.Primary, &g.Image
	if !slices.Equal(m.Transforms, p.Transforms) {
		return nil, nil, UnsupportedError("gain map image with transformative properties other than the primary item's")
	}
	if err := gainmap.CheckDimensions(int(p.Width), int(p.Height), int(m.Width), int(m.Height)); err != nil {
		return nil, nil, convertError(err)
	}
	if m.Width != p.Width || m.Height != p.Height {
		for _, t := range m.Transforms {
			if t.Kind == heif.CleanApertureTransform {
				return nil, nil, UnsupportedError("clean aperture of a gain map image of another size than the primary item")
			}
		}
	}
	// The transfer characteristics of the gain map image describe no
	// light, so the image is read whatever they are, as DecodeHDR reads
	// an image.
	gm, err := parse(&heif.File{Primary: *m, Uncropped: h.Uncropped}, true)
	if err != nil {
		return nil, nil, err
	}
	bw, bh := base.color.frameSize()
	if gw, gh := gm.frameSize(); gw > bw || gh > bh {
		return nil, nil, UnsupportedError(fmt.Sprintf("gain map frame of %dx%d, larger than the %dx%d frame of the primary item", gw, gh, bw, bh))
	}
	md := &iso.Metadata
	return gm, &GainMapMetadata{
		GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
		OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
		HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
		UseBaseColorSpace: iso.UseBaseColorSpace,
	}, nil
}

// alternateColor returns the colour description of the alternate
// rendition of g, as GainMapImage.Alternate holds it.
func alternateColor(g *heif.GainMap) Color {
	c := Color{
		CICP:              CICP{ColorPrimaries: 2, TransferCharacteristics: 2, MatrixCoefficients: 2, FullRange: true},
		MasteringDisplay:  masteringDisplay(g.MasteringDisplay),
		ContentLightLevel: contentLightLevel(g.ContentLightLevel),
		ICCProfile:        g.ICCProfile,
	}
	if n := g.Color; n != nil {
		c.CICP = CICP{ColorPrimaries: n.ColourPrimaries, TransferCharacteristics: n.TransferCharacteristics, MatrixCoefficients: n.MatrixCoefficients, FullRange: n.FullRange}
	}
	return c
}

// DecodeAll reads an AVIF file from r and returns it as an Animation:
// the frames of an image sequence, a file with a 'moov' box or the
// 'avis' brand (AVIF Section 6.3), with their durations and loop count,
// or, for a still file, one frame, the image that Decode returns, played
// once. The Animation holds the ICC profile, Exif and XMP metadata
// besides, which Decode skips.
//
// Each frame of a sequence is a sample of its colour track, the first
// track of the handler type 'pict' whose samples are AV1, decoded with
// the frames before it, and returned as Decode returns a still image,
// with the alpha of the sample of the same index of the alpha track, an
// auxiliary track of the alpha type that refers to the colour track
// (AVIF Section 4.1). Its duration is that of the sample, rounded to the
// nearest nanosecond. The loop count is that of the edit list of the
// colour track, as Animation.LoopCount describes it.
//
// The ICC profile is that of the 'colr' property of colour_type 'prof' or
// 'rICC' of the primary item, or of the 'colr' box of the sample entry of
// the colour track for a sequence. The Exif and XMP are the data of the
// metadata items that a 'cdsc' reference links to the primary item, in a
// sequence file too: an 'Exif' item, from the TIFF header that its
// exif_tiff_header_offset locates, returned whatever the bytes there
// are, and a 'mime' item of content type application/rdf+xml. Of several
// items of a kind, the first in the order of the 'iinf' box is returned
// and the others are not read.
//
// DecodeAll returns the errors that Decode returns, and checks the
// metadata besides, so that it may fail on a file that Decode reads. Each
// item is checked against a bound of 16 MiB before anything is allocated
// for it, and one larger returns an UnsupportedError, as do a protected
// metadata item and XMP with a content encoding, which DecodeAll does not
// undo. An exif_tiff_header_offset past the end of its item returns a
// FormatError.
//
// A sequence returns an UnsupportedError for more than 65536 samples, or
// where an int is 32 bits for frames of more pixels together than it
// counts, for a sample entry with a 'clap', 'irot' or 'imir' box or a
// track header with a matrix other than the identity, for an edit list
// other than one edit of the whole media at the normal rate, for a sample
// that shows more than one frame or a frame of another size than its
// sample entry, and for an alpha track whose samples differ in number or
// in duration from the colour track's, or whose edit list does. It returns
// a FormatError for a first sample that is not a sync sample, a sync
// sample that does not start with a sequence header and a shown key frame,
// a sequence header that differs from the first or from the 'av1C' box, a
// sample that shows no frame, and a 'ctts' box, which AV1-ISOBMFF
// Section 2.4 forbids.
//
// DecodeAll holds every frame it returns, besides the reference frames of
// a sequence, and a small file can declare many large frames;
// DecodeAllConfig reports their number and their pixels, so that a
// caller can check them against its budget first, as the package
// documentation describes.
func DecodeAll(r io.Reader) (*Animation, error) {
	h, err := heif.Read(r, heif.WithSequence)
	if err != nil {
		return nil, convertError(err)
	}
	if h.Sequence != nil {
		return decodeSequence(h)
	}
	f, err := parse(h, false)
	if err != nil {
		return nil, err
	}
	m, err := decode(f)
	if err != nil {
		return nil, err
	}
	// heif.Read returns the metadata as copies, so that the Animation
	// does not keep the whole file in memory.
	return &Animation{
		Config:     f.config(),
		LoopCount:  1,
		Frames:     []Frame{{Image: m}},
		ICCProfile: f.metadata.ICCProfile,
		Exif:       f.metadata.Exif,
		XMP:        f.metadata.XMP,
	}, nil
}

// DecodeAllConfig returns the colour model and size of the frames of an
// AVIF file, their number and their pixels together without decoding
// any of them, so that a caller can check them against its budget
// before calling DecodeAll, as DecodeFrameConfig lets it before Decode.
// A still file is reported as the one frame that DecodeAll returns for
// it.
//
// DecodeAllConfig reads r to its end, as DecodeAll does, and reads and
// checks the container, the sample tables and the metadata, and the
// headers of the AV1 data of a still file or of the first sample of each
// track of a sequence, as DecodeAll does before it decodes a frame. It
// returns the errors that DecodeAll returns for them, the
// UnsupportedError for more than 65536 samples among them, but decodes
// no tile, so it allocates in proportion to the file and to the number
// of samples, whatever the size of the frames. DecodeAll may still fail
// on a file that DecodeAllConfig reads, on a frame that only decoding
// finds malformed or unsupported, such as a sample after the first that
// shows no frame or one of another size.
func DecodeAllConfig(r io.Reader) (AnimationConfig, error) {
	h, err := heif.Read(r, heif.WithSequence)
	if err != nil {
		return AnimationConfig{}, convertError(err)
	}
	if h.Sequence != nil {
		s, err := openSequence(h.Sequence)
		if err != nil {
			return AnimationConfig{}, err
		}
		n := len(h.Sequence.Color.Samples)
		// openSequence has checked that the product fits in an int.
		return AnimationConfig{Config: s.config, Frames: n, FramePixels: n * s.config.Width * s.config.Height}, nil
	}
	f, err := parse(h, false)
	if err != nil {
		return AnimationConfig{}, err
	}
	fw, fh := f.frameSize()
	return AnimationConfig{Config: f.config(), Frames: 1, FramePixels: fw * fh}, nil
}

// sequence is what openSequence makes of an image sequence before any of
// its frames is decoded: the decoders of its tracks, the colour
// description that applies to the colour track, and the colour model and
// size of the frames.
type sequence struct {
	color, alpha *track
	description  ycbcr.Description
	config       image.Config
}

// openSequence checks the first sample of each track of s, which
// heif.Read has read, and the colour model of the frames, everything
// that DecodeAll checks before it decodes a frame.
func openSequence(s *heif.Sequence) (*sequence, error) {
	// The frames of an Animation hold more pixels together than an int
	// counts only where it is 32 bits, where they could not be held.
	if uint64(len(s.Color.Samples))*uint64(s.Color.Width)*uint64(s.Color.Height) > math.MaxInt {
		return nil, UnsupportedError("image sequence of more pixels than an int counts")
	}
	color, err := openTrack(&s.Color)
	if err != nil {
		return nil, err
	}
	var alpha *track
	if s.Alpha != nil {
		if alpha, err = openTrack(s.Alpha); err != nil {
			return nil, err
		}
		// AVIF Section 4.1 requires an alpha sequence to be in the
		// full range; heif.Read checks that it is monochrome and of the
		// bit depth and size of the colour sequence.
		if !alpha.first.Sequence.ColorConfig.ColorRange {
			return nil, FormatError("alpha sequence in the limited range")
		}
	}
	cc := &color.first.Sequence.ColorConfig
	var colr *ycbcr.Description
	if n := s.Color.Color; n != nil {
		colr = &ycbcr.Description{
			ColourPrimaries:         n.ColourPrimaries,
			TransferCharacteristics: n.TransferCharacteristics,
			MatrixCoefficients:      n.MatrixCoefficients,
			FullRange:               n.FullRange,
		}
	}
	desc := ycbcr.Describe(ycbcr.Description{
		ColourPrimaries:         uint16(cc.ColorPrimaries),
		TransferCharacteristics: uint16(cc.TransferCharacteristics),
		MatrixCoefficients:      uint16(cc.MatrixCoefficients),
		FullRange:               cc.ColorRange,
	}, colr)
	var alphaFormat *ycbcr.Planes
	if alpha != nil {
		alphaFormat = format(alpha.first)
	}
	model, err := ycbcr.ColorModel(format(color.first), desc, alphaFormat, s.Premultiplied)
	if err != nil {
		return nil, convertError(err)
	}
	return &sequence{
		color: color, alpha: alpha, description: desc,
		config: image.Config{ColorModel: model, Width: int(s.Color.Width), Height: int(s.Color.Height)},
	}, nil
}

// decodeSequence decodes the image sequence of h, which heif.Read has
// read with its metadata.
func decodeSequence(h *heif.File) (*Animation, error) {
	sq, err := openSequence(h.Sequence)
	if err != nil {
		return nil, err
	}
	s := h.Sequence
	a := &Animation{
		Config:     sq.config,
		LoopCount:  s.LoopCount,
		Frames:     make([]Frame, len(s.Color.Samples)),
		ICCProfile: h.Metadata.ICCProfile,
		Exif:       h.Metadata.Exif,
		XMP:        h.Metadata.XMP,
	}
	for i := range a.Frames {
		p, err := sq.color.next(i)
		if err != nil {
			return nil, err
		}
		var ap *ycbcr.Planes
		if sq.alpha != nil {
			if ap, err = sq.alpha.next(i); err != nil {
				return nil, err
			}
		}
		m, err := ycbcr.ToImage(p, sq.description, ap, s.Premultiplied)
		if err != nil {
			return nil, convertError(err)
		}
		a.Frames[i] = Frame{Image: m, Duration: duration(s.Color.Samples[i].Duration, s.Color.Timescale)}
	}
	return a, nil
}

// duration returns d units of a second of timescale ts, which is not 0,
// as a time.Duration rounded to the nearest nanosecond. The product of
// a 32-bit d and 10⁹ fits in a uint64, and the quotient in an int64.
func duration(d, ts uint32) time.Duration {
	return time.Duration((uint64(d)*uint64(time.Second) + uint64(ts)/2) / uint64(ts))
}

// track decodes the samples of an image sequence track in order.
type track struct {
	tr *heif.Track
	// first is the sequence header and the first frame of the first
	// sample, which every sync sample must repeat the sequence header
	// of.
	first  *av1.Image
	stream av1.Stream
}

// openTrack checks the first sample of tr, which must be a sync sample,
// against its sample entry, and returns a track that decodes its
// samples.
func openTrack(tr *heif.Track) (*track, error) {
	if !tr.Samples[0].Sync {
		return nil, FormatError("image sequence whose first sample is not a sync sample")
	}
	img, err := parseSyncSample(tr.Samples[0].Data)
	if err != nil {
		return nil, err
	}
	// AV1-ISOBMFF Section 2.3.4 requires the fields of 'av1C' to match
	// the sequence header of the samples, and Section 2.2.4 the size of
	// the sample entry to be its largest frame size.
	got := tr.Config
	got.InitialPresentationDelayPresent, got.InitialPresentationDelayMinusOne, got.ConfigOBUs = false, 0, nil
	if !reflect.DeepEqual(got, av1Config(img.Sequence)) {
		return nil, FormatError("'av1C' box that does not match the sequence header")
	}
	if uint64(img.Sequence.MaxFrameWidth) != uint64(tr.Width) || uint64(img.Sequence.MaxFrameHeight) != uint64(tr.Height) {
		return nil, FormatError("sample entry size other than the largest frame size of the sequence header")
	}
	if err := checkFrameSize(tr, img.Header.UpscaledWidth, img.Header.FrameHeight); err != nil {
		return nil, err
	}
	return &track{tr: tr, first: img}, nil
}

// parseSyncSample parses the start of a sync sample, which AV1-ISOBMFF
// Section 2.4 requires to be a temporal unit with a sequence header
// before its first frame, a shown key frame, as av1.ParseImage requires
// of the data of an image item.
func parseSyncSample(data []byte) (*av1.Image, error) {
	img, err := av1.ParseImage(data)
	if err != nil {
		return nil, sampleError(err)
	}
	return img, nil
}

// sampleError returns the error of the AV1 decoder for a sample as the
// package's own: a sample is complete, as heif.Read has checked that it
// lies in the file, so an OBU that does not fit in it is malformed
// rather than cut short.
func sampleError(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return FormatError("OBU past the end of an AV1 sample")
	}
	return convertError(err)
}

// checkFrameSize returns the UnsupportedError of a frame of w × h
// samples in a track whose sample entry gives another size: AV1 allows a
// frame smaller than the largest size of its sequence header, but the
// frames of an Animation share its size.
func checkFrameSize(tr *heif.Track, w, h int) error {
	if uint64(w) != uint64(tr.Width) || uint64(h) != uint64(tr.Height) {
		return UnsupportedError("frame of another size than its sample entry")
	}
	return nil
}

// checkSequenceHeaders returns a FormatError for a sample, data, with a
// sequence header OBU that differs from that of the first sample: AVIF
// Section 3 requires the sequence headers of a track to be identical. It
// runs before the sample is decoded, since no frame is larger than the
// maximum size of its sequence header (frame_size(), AV1 Section 5.9.5),
// and that of the first sample is the size of the sample entry, which
// DecodeAllConfig reports: a sample with a larger one would make the
// decoder allocate for a larger frame before the frame could be
// rejected. The OBUs are read as the decoder reads them, and the scan
// stops at one it cannot read, where decoding fails too.
func (t *track) checkSequenceHeaders(data []byte) error {
	for len(data) > 0 {
		o, n, err := av1.ReadOBU(data)
		if err != nil {
			return nil
		}
		if o.Header.Type == av1.OBUSequenceHeader {
			seq, err := av1.ParseSequenceHeader(o.Payload)
			if err != nil {
				return sampleError(err)
			}
			if !reflect.DeepEqual(seq, t.first.Sequence) {
				return FormatError("sequence header that differs from that of the first sample")
			}
		}
		data = data[n:]
	}
	return nil
}

// next decodes sample i, the sample after the one decoded before, and
// returns the frame it outputs.
func (t *track) next(i int) (*ycbcr.Planes, error) {
	sm := &t.tr.Samples[i]
	if err := t.checkSequenceHeaders(sm.Data); err != nil {
		return nil, err
	}
	if sm.Sync && i > 0 {
		if _, err := parseSyncSample(sm.Data); err != nil {
			return nil, err
		}
	}
	// AV1-ISOBMFF Section 2.4: a sample is a temporal unit, of which
	// one frame is presented. DecodeSample rejects a sample that shows
	// another number before it decodes a frame, so that a sample that
	// repeats a frame header cannot make it hold many frames.
	p, err := t.stream.DecodeSample(sm.Data)
	if err != nil {
		return nil, sampleError(err)
	}
	if err := checkFrameSize(t.tr, p.Width, p.Height); err != nil {
		return nil, err
	}
	return p, nil
}

// file is what read makes of an AVIF file: the parsed AV1 data of its
// colour image and of its alpha image, nil when it has none, the colour
// description that applies, whether the colour is premultiplied by
// alpha, the placement of the decoded frame in the image that Decode
// returns, that image's colour model and size, the HDR metadata of the
// colour image and the metadata when read is told to read it, and
// whether the file is read for DecodeHDR.
type file struct {
	color, alpha      *imageItem
	description       ycbcr.Description
	premultiplied     bool
	placement         placement
	model             color.Model
	width, height     int
	masteringDisplay  *heif.MasteringDisplay
	contentLightLevel *heif.ContentLightLevel
	metadata          heif.Metadata
	hdr               bool
}

// frameSize returns the size of what Decode decodes: the frame of the
// colour image, or for a grid its tiles together, and where an alpha
// image decodes more in either direction, as the tiles of an alpha grid
// cropped to the same output size may, that of the alpha image, so that
// a caller's budget covers both.
func (f *file) frameSize() (int, int) {
	w, h := f.color.frameSize()
	if f.alpha != nil {
		aw, ah := f.alpha.frameSize()
		w, h = max(w, aw), max(h, ah)
	}
	return w, h
}

// hdrColor returns the colour description of the colour image, as an
// HDRImage holds it.
func (f *file) hdrColor() Color {
	d := &f.description
	return Color{
		CICP: CICP{
			ColorPrimaries:          d.ColourPrimaries,
			TransferCharacteristics: d.TransferCharacteristics,
			MatrixCoefficients:      d.MatrixCoefficients,
			FullRange:               d.FullRange,
		},
		MasteringDisplay:  masteringDisplay(f.masteringDisplay),
		ContentLightLevel: contentLightLevel(f.contentLightLevel),
		ICCProfile:        f.metadata.ICCProfile,
	}
}

// masteringDisplay returns an 'mdcv' property as a Color holds it, nil
// for none.
func masteringDisplay(m *heif.MasteringDisplay) *MasteringDisplay {
	if m == nil {
		return nil
	}
	return &MasteringDisplay{Primaries: m.Primaries, WhitePoint: m.WhitePoint, MaxLuminance: m.MaxLuminance, MinLuminance: m.MinLuminance}
}

// contentLightLevel returns a 'clli' property as a Color holds it, nil
// for none.
func contentLightLevel(l *heif.ContentLightLevel) *ContentLightLevel {
	if l == nil {
		return nil
	}
	return &ContentLightLevel{MaxCLL: l.MaxCLL, MaxFALL: l.MaxFALL}
}

// config returns the colour model and size of the image that Decode
// returns.
func (f *file) config() image.Config {
	return image.Config{ColorModel: f.model, Width: f.width, Height: f.height}
}

// read reads the container from r, as much of it as d says, and parses
// the headers of the AV1 data of its items, checking everything that
// Decode, or DecodeHDR if hdr is set, checks before it decodes a tile.
func read(r io.Reader, d heif.Detail, hdr bool) (*file, error) {
	h, err := heif.Read(r, d)
	if err != nil {
		return nil, convertError(err)
	}
	return parse(h, hdr)
}

// parse parses the headers of the AV1 data of the items of a still file
// that heif.Read has read, as read does, for DecodeHDR if hdr is set,
// which takes any transfer characteristics, and for Decode otherwise.
func parse(h *heif.File, hdr bool) (*file, error) {
	var err error
	f := &file{
		premultiplied: h.Premultiplied, metadata: h.Metadata, hdr: hdr,
		masteringDisplay: h.Primary.MasteringDisplay, contentLightLevel: h.Primary.ContentLightLevel,
	}
	if f.color, err = parseImage(&h.Primary); err != nil {
		return nil, err
	}
	cc := &f.color.first().Sequence.ColorConfig
	if h.Alpha != nil {
		if f.alpha, err = parseImage(h.Alpha); err != nil {
			return nil, err
		}
		// AVIF Section 4.1 requires the alpha image to be monochrome, in
		// the full range and of the bit depth of the colour image.
		// heif.Read checks that its 'av1C' is monochrome and of that bit
		// depth and that its 'ispe' is the colour image's size, and
		// parseItem that the sequence header matches 'av1C' and the
		// frame 'ispe', so only the range is left to check.
		if !f.alpha.first().Sequence.ColorConfig.ColorRange {
			return nil, FormatError("alpha image in the limited range")
		}
		// The tiles of an alpha grid may together be larger than those of
		// the colour image, cropped to the same output size, and frameSize
		// reports the larger of the two in each direction, whose pixels
		// must still be counted in an int as those of either are.
		if w, h := f.frameSize(); uint64(w)*uint64(h) > math.MaxInt/8 {
			return nil, UnsupportedError("grid of more pixels than an int counts")
		}
		// The alpha image is transformed as the colour image is, so
		// that each alpha sample stays with its pixel. libavif
		// associates the colour image's transformative properties with
		// the alpha image too; an alpha image with others would be
		// placed differently from its colour image.
		if t := h.Alpha.Transforms; len(t) > 0 && !slices.Equal(t, h.Primary.Transforms) {
			return nil, UnsupportedError("alpha image with transformative properties other than the primary item's")
		}
	}
	var colr *ycbcr.Description
	if n := h.Primary.Color; n != nil {
		colr = &ycbcr.Description{
			ColourPrimaries:         n.ColourPrimaries,
			TransferCharacteristics: n.TransferCharacteristics,
			MatrixCoefficients:      n.MatrixCoefficients,
			FullRange:               n.FullRange,
		}
	}
	f.description = ycbcr.Describe(ycbcr.Description{
		ColourPrimaries:         uint16(cc.ColorPrimaries),
		TransferCharacteristics: uint16(cc.TransferCharacteristics),
		MatrixCoefficients:      uint16(cc.MatrixCoefficients),
		FullRange:               cc.ColorRange,
	}, colr)
	if f.placement, err = place(f.color.width, f.color.height, h.Primary.Transforms, h.Uncropped); err != nil {
		return nil, err
	}
	f.width, f.height = f.placement.width, f.placement.height
	colorModel := ycbcr.ColorModel
	if hdr {
		colorModel = ycbcr.HDRColorModel
	}
	if f.model, err = colorModel(f.color.format(), f.description, f.alpha.format(), f.premultiplied); err != nil {
		return nil, convertError(err)
	}
	return f, nil
}

// parseItem parses the AV1 data of the image item m and checks it
// against the item's properties.
func parseItem(m *heif.Image) (*av1.Image, error) {
	img, err := av1.ParseImage(m.Data)
	if err != nil {
		// The item data is complete, as heif.Read has read its extents,
		// so an OBU that does not fit in it is malformed rather than cut
		// short.
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, FormatError("OBU past the end of the AV1 image item data")
		}
		return nil, convertError(err)
	}
	// AVIF Section 2.2.1 requires the fields of 'av1C' to match the
	// sequence header in the item data, and Section 2.2.2 the size in
	// 'ispe' to be UpscaledWidth × FrameHeight of the frame.
	want := av1Config(img.Sequence)
	got := m.Config
	got.InitialPresentationDelayPresent, got.InitialPresentationDelayMinusOne, got.ConfigOBUs = false, 0, nil
	if !reflect.DeepEqual(got, want) {
		return nil, FormatError("'av1C' property that does not match the sequence header")
	}
	if uint64(m.Width) != uint64(img.Header.UpscaledWidth) || uint64(m.Height) != uint64(img.Header.FrameHeight) {
		return nil, FormatError("'ispe' property that does not match the size of the frame")
	}
	return img, nil
}

// format returns planes of the size, bit depth and layout of the frame
// of m, without samples, as ycbcr.ColorModel reads them, or nil for a
// nil m.
func format(m *av1.Image) *ycbcr.Planes {
	if m == nil {
		return nil
	}
	cc := &m.Sequence.ColorConfig
	return &ycbcr.Planes{
		Width: m.Header.UpscaledWidth, Height: m.Header.FrameHeight, BitDepth: cc.BitDepth,
		Monochrome: cc.MonoChrome, SubsamplingX: cc.SubsamplingX, SubsamplingY: cc.SubsamplingY,
	}
}
