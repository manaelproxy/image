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

package heif

import "fmt"

// FormatError reports that the input is not a valid AVIF file, or that a
// File given to Write could not be read back.
type FormatError string

func (e FormatError) Error() string { return "heif: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid file that uses a
// feature outside the package's scope.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "heif: unsupported feature: " + string(e) }

// fourCC is a box type, item type, brand or other four-character code.
type fourCC [4]byte

func (c fourCC) String() string { return "'" + string(c[:]) + "'" }

func cc(s string) fourCC { return fourCC([]byte(s)) }

// AlphaAuxType is the aux_type of an alpha auxiliary image, AVIF Section
// 4.1.
const AlphaAuxType = "urn:mpeg:mpegB:cicp:systems:auxiliary:alpha"

// MaxMetadataSize is the largest ICC profile, Exif or XMP that Read
// returns, 16 MiB, the bound that the public codecs apply to each item of
// metadata.
const MaxMetadataSize = 1 << 24

// XMPContentType is the content_type of the 'mime' item that holds XMP
// (AVIF Section 2.3, which refers to HEIF Annex A for metadata items).
const XMPContentType = "application/rdf+xml"

// Detail is how much of a file Read reads.
type Detail uint8

const (
	// HeadersOnly reads the boxes up to and including the 'meta' box,
	// and returns Images whose Data is nil and no Metadata.
	HeadersOnly Detail = iota
	// WithData reads the file to its end and returns the item data of
	// the Images, but no Metadata.
	WithData
	// WithMetadata reads what WithData reads and returns the Metadata of
	// the primary item too.
	WithMetadata
	// WithGainMap reads what WithMetadata reads, and the gain map of the
	// primary item besides: its GainMap, or in GainMapError the reason
	// that a gain map the file signals cannot be used. Nothing about the
	// gain map makes Read fail, so it returns the primary item whenever
	// WithMetadata would.
	WithGainMap
	// WithSequence reads what WithMetadata reads, and reads an image
	// sequence too, which the other levels reject: a file with a 'moov'
	// box is returned as its Sequence, with the Metadata of the
	// sequence, and a File without a Primary item.
	WithSequence
)

// MaxSamples is the most samples of an image sequence track that Read
// returns, the most frames that the public codecs decode in an
// animation. A track of more returns an UnsupportedError.
const MaxSamples = 1 << 16

// File is a still AVIF image: its primary item and, if it has one, the
// alpha auxiliary image of that item.
type File struct {
	Primary Image
	Alpha   *Image
	// Premultiplied reports a 'prem' item reference from the primary
	// item to the alpha image: the colour values have been multiplied
	// by alpha. It is false when there is no alpha image.
	Premultiplied bool
	// Uncropped reports that the primary item has a 'clap' property and
	// that the file holds another image item, not hidden, not an
	// auxiliary image and with an 'ispe' property of the primary item's
	// size: the un-cropped image that AVIF Section 2.2.3 requires a file
	// to include when its clean aperture is not anchored at the top left
	// of the image. Read does not check that the item holds the same
	// image, which it does not decode. Write writes no such item and
	// ignores the field.
	Uncropped bool
	// Metadata is the metadata of the primary item, which Read returns
	// only WithMetadata, and which Write writes. For a Sequence, the ICC
	// profile is that of the colour track's sample entry, and the Exif
	// and XMP those of the primary item, when the file has one.
	Metadata Metadata
	// Sequence is the image sequence of a file with a 'moov' box, which
	// Read returns only WithSequence, and then in place of Primary,
	// Alpha, Premultiplied and Uncropped, which are left unset. Write
	// writes it with the image items, which must then be its first
	// frame, as Write describes.
	Sequence *Sequence
	// GainMap is the gain map of the primary item, which Read returns
	// only WithGainMap, and only when the file signals one, as GainMap
	// describes, that it can read. Write writes it as Write describes.
	GainMap *GainMap
	// GainMapError is the reason why a file that signals a gain map is
	// returned without one: a FormatError for a malformed 'tmap' item,
	// gain map image or entity group, an UnsupportedError for one that
	// Read does not read, or io.ErrUnexpectedEOF for item data past the
	// end of the file. It is nil when GainMap is set, and when the file
	// signals no gain map.
	GainMapError error
}

// GainMap is the gain map of the primary item: a tone map derived image
// item ('tmap', AVIF Section 4.2.2) whose inputs are the primary item and
// the gain map image, and the properties of the 'tmap' item, which
// describe the alternate rendition that the gain map makes of the
// primary image.
//
// AVIF leaves the syntax of the item to HEIF, whose text is not used
// here, so Read finds and reads it as libavif v1.4.2 does
// (avifDecoderFindGainMapItem in src/read.c): a file signals a gain map
// when its 'ftyp' box lists the 'tmap' brand and an 'altr' entity group
// (Section 5.1) lists a 'tmap' item before the primary item, in the first
// such group that lists the primary item, the 'tmap' item being the first
// in the order of the 'iinf' box whose first 'dimg' input is the primary
// item.
type GainMap struct {
	// Image is the gain map image, the second input of the 'tmap' item:
	// an AV1 image item or a grid of them, read as Read reads the primary
	// item, with its data. AVIF Section 4.2.2 says that it should be
	// hidden, which Read does not check.
	Image Image
	// Metadata is the item data of the 'tmap' item after its 8-bit
	// version, which must be 0: the gain map metadata, which Read does
	// not parse. It is a copy, of at most MaxMetadataSize bytes.
	Metadata []byte
	// Color is the 'nclx' colour information of the 'tmap' item, and
	// ICCProfile the profile of its 'colr' property of colour_type
	// 'prof' or 'rICC', a copy of at most MaxMetadataSize bytes, each nil
	// when it has none: the colour space of the alternate rendition.
	Color      *NCLX
	ICCProfile []byte
	// MasteringDisplay and ContentLightLevel are the 'mdcv' and 'clli'
	// properties of the 'tmap' item, each nil when it has none: the HDR
	// metadata of the alternate rendition.
	MasteringDisplay  *MasteringDisplay
	ContentLightLevel *ContentLightLevel
}

// Sequence is an AV1 image sequence (AVIF Section 3): the track of its
// colour frames and, if it has one, the track of its alpha frames, an
// auxiliary image sequence of the alpha type (Section 4.1).
type Sequence struct {
	Color Track
	Alpha *Track
	// Premultiplied reports a 'prem' track reference from the colour
	// track to the alpha track: the colour values have been multiplied
	// by alpha. It is false when there is no alpha track.
	Premultiplied bool
	// LoopCount is the number of times the sequence is played, from the
	// edit list of the colour track, whose one edit spans the whole
	// media, 0 meaning without end: 1 for a track without an edit list
	// or whose edit is not repeated, and for a repeated edit the number
	// of times its segment fits in the track duration, rounded up, or 0
	// for an indefinite track duration. An edit list of the alpha track,
	// if it has one, gives the same.
	LoopCount int
}

// Track is an AV1 image sequence track, as its 'av01' sample entry
// (AV1-ISOBMFF, Section 2.2) and sample table describe it.
type Track struct {
	// Width and Height are those of the sample entry, which AV1-ISOBMFF
	// Section 2.2.4 requires to be max_frame_width_minus_1 + 1 and
	// max_frame_height_minus_1 + 1 of the sequence header.
	Width, Height uint32
	Config        AV1Config
	// Color is the 'nclx' colour information of the sample entry, or nil
	// if there is none. It is always nil for an alpha track.
	Color *NCLX
	// Timescale is the timescale of the track's media, the units of a
	// second that Sample.Duration counts.
	Timescale uint32
	// Samples are the samples in decoding order, each a temporal unit
	// (AV1-ISOBMFF, Section 2.4). A track has at least one and at most
	// MaxSamples.
	Samples []Sample
}

// Sample is one sample of a Track.
type Sample struct {
	// Data is the sample, which aliases the file.
	Data []byte
	// Duration is the sample's duration in the timescale of the track
	// ('stts' sample_delta).
	Duration uint32
	// Sync reports a sync sample, which AV1-ISOBMFF Section 2.4 requires
	// to start with a shown key frame after a sequence header.
	Sync bool
}

// Metadata is the ICC profile, Exif and XMP of the primary item, each nil
// when the file holds none or holds it empty. They are returned as the
// file codes them, and not parsed, in slices that Read allocates for
// them rather than in the file.
type Metadata struct {
	// ICCProfile is the ICC profile of the item's 'colr' property of
	// colour_type 'prof' or 'rICC' (ISO/IEC 14496-12,
	// ColourInformationBox).
	ICCProfile []byte
	// Exif is the data of the first 'Exif' item, in the order of the
	// 'iinf' box, that describes the primary item by a 'cdsc' reference,
	// from its exif_tiff_header_offset on, where the TIFF header starts
	// (ISO/IEC 23008-12, Annex A, ExifDataBlock). It is returned whatever
	// the bytes there are. MaxMetadataSize bounds the item data after the
	// 4-byte exif_tiff_header_offset field, the bytes before the TIFF
	// header included.
	Exif []byte
	// XMP is the data of the first 'mime' item of content_type
	// XMPContentType that describes the primary item by a 'cdsc'
	// reference (ISO/IEC 23008-12, Annex A).
	XMP []byte
}

// Image is an AV1 image item (AVIF Section 2.1) and the properties
// associated with it that the package processes.
type Image struct {
	// Width and Height are from the 'ispe' property, before any
	// transformative property is applied.
	Width, Height uint32
	Config        AV1Config
	// Color is the 'nclx' colour information, or nil if there is none.
	// It is always nil for an alpha image.
	Color *NCLX
	// MasteringDisplay is the 'mdcv' property and ContentLightLevel the
	// 'clli' property, each nil if there is none. Both are always nil for
	// an alpha image, whose HDR metadata Read ignores as it ignores its
	// colour information.
	MasteringDisplay  *MasteringDisplay
	ContentLightLevel *ContentLightLevel
	// Transforms are the transformative properties in the order of
	// their association, which is the order they are applied in.
	Transforms []Transform
	// Data is the AV1 image item data, or nil when Read was told not to
	// read it. It is nil for a grid.
	Data []byte
	// Grid is the grid of a 'grid' derived image item, and nil for an AV1
	// image item. Width and Height are then the output_width and
	// output_height of the grid, which its 'ispe' property must match,
	// Config is the configuration that its tiles share, and Color,
	// MasteringDisplay, ContentLightLevel and Transforms are the grid
	// item's own, which apply to the image the tiles make up.
	Grid *Grid
}

// MaxGridSize is the largest output_width and output_height of a grid that
// Read returns, the largest image that the public codecs convert. A grid
// larger in either direction returns an UnsupportedError.
const MaxGridSize = 1 << 16

// Grid is the ImageGrid of a 'grid' derived image item (ISO/IEC 23008-12,
// Section 6.6.2.3), which AVIF Section 4.2.1 allows: its input images,
// the tiles, are laid out row by row from the top left without gap or
// overlap, and the image they make up is cropped on the right and at the
// bottom to the output size of the grid.
type Grid struct {
	// Rows and Columns are the numbers of rows and columns of tiles, 1 to
	// 256 each, or 0 with HeadersOnly when the ImageGrid is not in the
	// 'idat' box, which Read then does not read.
	Rows, Columns int
	// Tiles are the input images, AV1 image items, in the order of the
	// grid item's 'dimg' reference, which is row by row: Rows × Columns
	// of them, of one size and one Config but for its ConfigOBUs, each
	// without Transforms or a Grid. They cover the output of the grid,
	// whose last row and column they overlap.
	Tiles []Image
}

// AV1Config is an AV1CodecConfigurationRecord (AV1-ISOBMFF, Section 2.3),
// the payload of an 'av1C' property (AVIF Section 2.2.1). Its fields
// match those of the sequence header OBU in the item data.
type AV1Config struct {
	SeqProfile                       uint8 // 0 to 2
	SeqLevelIdx0                     uint8 // 0 to 31
	SeqTier0                         bool
	HighBitdepth                     bool
	TwelveBit                        bool
	Monochrome                       bool
	ChromaSubsamplingX               bool
	ChromaSubsamplingY               bool
	ChromaSamplePosition             uint8 // 0 to 3
	InitialPresentationDelayPresent  bool
	InitialPresentationDelayMinusOne uint8 // 0 to 15
	// ConfigOBUs are the OBUs that follow the record, which AVIF Section
	// 2.2.1 says should be absent.
	ConfigOBUs []byte
}

// BitDepth returns the bit depth of the samples, as the AV1 color_config
// syntax derives it (AV1 specification, Section 5.5.2).
func (c *AV1Config) BitDepth() int {
	switch {
	case c.TwelveBit:
		return 12
	case c.HighBitdepth:
		return 10
	}
	return 8
}

// NumPlanes returns the number of colour planes, 1 for a monochrome image
// and 3 otherwise (AV1 specification, Section 5.5.2).
func (c *AV1Config) NumPlanes() int {
	if c.Monochrome {
		return 1
	}
	return 3
}

// check reports a combination of fields that no sequence header can
// have. The fields follow from the color_config syntax of the AV1
// specification, Section 5.5.2: twelve_bit is read only for seq_profile 2
// with high_bitdepth, mono_chrome only outside seq_profile 1, and
// chroma_sample_position only for subsampling in both directions. A
// monochrome image is subsampled in both directions, and otherwise the
// subsampling is 0 and 0 for the identity matrix with sRGB, or as the
// profile sets it: both for seq_profile 0, neither for 1, and for 2 only
// horizontally, or, at 12 bits, as coded, with subsampling_y read only
// when subsampling_x is 1.
func (c *AV1Config) check() error {
	if c.SeqProfile > 2 {
		return UnsupportedError("reserved AV1 seq_profile")
	}
	if c.SeqLevelIdx0 > 31 || c.ChromaSamplePosition > 3 || c.InitialPresentationDelayMinusOne > 15 {
		return FormatError("'av1C' field out of range")
	}
	if !c.InitialPresentationDelayPresent && c.InitialPresentationDelayMinusOne != 0 {
		return FormatError("'av1C' presentation delay without initial_presentation_delay_present")
	}
	if c.TwelveBit && (c.SeqProfile != 2 || !c.HighBitdepth) {
		return FormatError("'av1C' twelve_bit outside seq_profile 2 with high_bitdepth")
	}
	x, y := c.ChromaSubsamplingX, c.ChromaSubsamplingY
	if c.Monochrome {
		if c.SeqProfile == 1 {
			return FormatError("'av1C' monochrome in seq_profile 1")
		}
		if !x || !y || c.ChromaSamplePosition != 0 {
			return FormatError("'av1C' monochrome with chroma subsampling or sample position")
		}
		return nil
	}
	var valid bool
	switch {
	case !x && !y:
		valid = true
	case c.SeqProfile == 0:
		valid = x && y
	case c.SeqProfile == 2:
		valid = x && (!y || c.TwelveBit)
	}
	if !valid {
		return FormatError("'av1C' chroma subsampling not allowed by seq_profile")
	}
	if c.ChromaSamplePosition != 0 && (!x || !y) {
		return FormatError("'av1C' chroma_sample_position without 4:2:0 subsampling")
	}
	return nil
}

// NCLX is the colour information of a 'colr' box of colour_type 'nclx'
// (ISO/IEC 14496-12, ColourInformationBox): the code points of
// Recommendation ITU-T H.273.
type NCLX struct {
	ColourPrimaries         uint16
	TransferCharacteristics uint16
	MatrixCoefficients      uint16
	FullRange               bool
}

// MasteringDisplay is the payload of an 'mdcv' property (ISO/IEC
// 14496-12, MasteringDisplayColourVolumeBox): the colour volume of the
// display that the content was mastered on, in the fields and units of
// the mastering display colour volume SEI message of ITU-T H.265, Annex
// D, from SMPTE ST 2086.
type MasteringDisplay struct {
	// Primaries are display_primaries_x and display_primaries_y of each
	// primary, in the order coded, in units of 0.00002.
	Primaries [3][2]uint16
	// WhitePoint is white_point_x and white_point_y, in units of
	// 0.00002.
	WhitePoint [2]uint16
	// MaxLuminance and MinLuminance are
	// max_display_mastering_luminance and
	// min_display_mastering_luminance, in units of 0.0001 cd/m².
	MaxLuminance, MinLuminance uint32
}

// mdcvSize is the size of the payload of an 'mdcv' property.
const mdcvSize = 3*2*2 + 2*2 + 2*4

// ContentLightLevel is the payload of a 'clli' property (ISO/IEC
// 14496-12, ContentLightLevelBox), in the fields and units of the
// content light level information SEI message of ITU-T H.265, Annex D.
type ContentLightLevel struct {
	// MaxCLL is max_content_light_level and MaxFALL
	// max_pic_average_light_level, in cd/m².
	MaxCLL, MaxFALL uint16
}

// clliSize is the size of the payload of a 'clli' property.
const clliSize = 2 * 2

// TransformKind identifies a transformative property.
type TransformKind uint8

const (
	// CleanApertureTransform is a 'clap' property (ISO/IEC 14496-12,
	// CleanApertureBox), which crops the image.
	CleanApertureTransform TransformKind = iota + 1
	// RotationTransform is an 'irot' property (ISO/IEC 23008-12,
	// ImageRotation).
	RotationTransform
	// MirrorTransform is an 'imir' property (ISO/IEC 23008-12,
	// ImageMirror).
	MirrorTransform
)

// Transform is a transformative property. Only the fields of its Kind
// are set.
type Transform struct {
	Kind TransformKind
	// Aperture is the clean aperture of a CleanApertureTransform.
	Aperture CleanAperture
	// Angle is the anticlockwise rotation of a RotationTransform, in
	// units of 90 degrees, 0 to 3.
	Angle uint8
	// Axis is the axis of a MirrorTransform, as ISO/IEC 23008-12:2022,
	// Section 6.5.12, defines it: 0 exchanges the top and bottom of the
	// image, and 1 its left and right.
	Axis uint8
}

// CleanAperture is the payload of a 'clap' property: the width and
// height of the clean aperture and the offset of its centre from the
// centre of the image, as fractions. The offsets are signed, as
// readers commonly interpret them.
type CleanAperture struct {
	WidthN, WidthD   uint32
	HeightN, HeightD uint32
	HorizOffN        int32
	HorizOffD        uint32
	VertOffN         int32
	VertOffD         uint32
}

// check reports a clean aperture whose fractions are undefined or empty.
// Whether it lies inside the image is left to the code that applies it.
func (a *CleanAperture) check() error {
	if a.WidthD == 0 || a.HeightD == 0 || a.HorizOffD == 0 || a.VertOffD == 0 {
		return FormatError("'clap' with a zero denominator")
	}
	if a.WidthN == 0 || a.HeightN == 0 {
		return FormatError("'clap' with an empty aperture")
	}
	return nil
}

// check reports a transform whose fields are out of range.
func (t *Transform) check() error {
	switch t.Kind {
	case CleanApertureTransform:
		return t.Aperture.check()
	case RotationTransform:
		if t.Angle > 3 {
			return FormatError("'irot' angle out of range")
		}
	case MirrorTransform:
		if t.Axis > 1 {
			return FormatError("'imir' axis out of range")
		}
	default:
		return FormatError("unknown transform")
	}
	return nil
}

// checkImage reports an Image that Read would not return: one without
// size, with a configuration no sequence header can have, or with more
// than one transform of a kind. alpha checks it as an alpha image.
func checkImage(m *Image, alpha bool) error {
	if m.Width == 0 || m.Height == 0 {
		return FormatError("'ispe' with a zero dimension")
	}
	if err := m.Config.check(); err != nil {
		return err
	}
	var seen [MirrorTransform + 1]bool
	for i := range m.Transforms {
		t := &m.Transforms[i]
		if err := t.check(); err != nil {
			return err
		}
		if seen[t.Kind] {
			return FormatError("more than one transformative property of a kind")
		}
		seen[t.Kind] = true
	}
	if alpha {
		if !m.Config.Monochrome {
			return FormatError("alpha image is not monochrome")
		}
		if m.Color != nil {
			return FormatError("alpha image with colour information")
		}
		if m.MasteringDisplay != nil || m.ContentLightLevel != nil {
			return FormatError("alpha image with HDR metadata")
		}
	}
	return nil
}

// Check reports metadata that Read would not return, which Write
// rejects: an item of more than MaxMetadataSize bytes, for which it
// returns an UnsupportedError. Read returns any bytes within that bound,
// so that Write writes what it reads; checking the form of the metadata
// is left to the caller.
func (md *Metadata) Check() error {
	for _, item := range []struct {
		name string
		data []byte
	}{{"ICC profile", md.ICCProfile}, {"Exif", md.Exif}, {"XMP", md.XMP}} {
		if len(item.data) > MaxMetadataSize {
			return UnsupportedError(fmt.Sprintf("%s of %d bytes, more than %d", item.name, len(item.data), MaxMetadataSize))
		}
	}
	return nil
}

// checkFile reports a File that Read would not return.
func checkFile(f *File) error {
	if err := checkImage(&f.Primary, false); err != nil {
		return err
	}
	if f.Alpha == nil {
		if f.Premultiplied {
			return FormatError("premultiplied without an alpha image")
		}
		return nil
	}
	a := f.Alpha
	if err := checkImage(a, true); err != nil {
		return err
	}
	if a.Config.BitDepth() != f.Primary.Config.BitDepth() {
		return FormatError("alpha image bit depth differs from the primary item's")
	}
	if a.Width != f.Primary.Width || a.Height != f.Primary.Height {
		return UnsupportedError("alpha image size differs from the primary item's")
	}
	return nil
}
