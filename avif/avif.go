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
	"image"
	"time"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// FormatError reports that the input is not a valid AVIF file, or that
// Encode was given an image that AVIF cannot hold.
type FormatError string

func (e FormatError) Error() string { return "avif: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid AVIF file that
// uses a feature outside the package's scope, such as an image
// sequence, or that Encode was given an image that the package does not
// encode, such as one too large for its memory to be counted.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "avif: unsupported feature: " + string(e) }

// Animation is an AVIF file as DecodeAll returns it: the frames of an
// image sequence, or the image of a still file as an animation of one
// frame, as webp.DecodeAll returns a still WebP file, so that a caller
// reads the metadata of every AVIF file in one way.
type Animation struct {
	// Config is the colour model and size of the frames: those of the
	// image that DecodeConfig returns for a still file, and for a
	// sequence the size of the sample entry of its colour track, which
	// every frame has.
	Config image.Config
	// LoopCount is the number of times the animation is played, 0
	// meaning without end. It is 1 for a still file, and for a sequence
	// whose colour track has no edit list or an edit list that is not
	// repeated (ISO/IEC 14496-12, EditListBox); for a repeated edit, 0
	// if the track's duration is indefinite, and otherwise the number of
	// times the edit fits in the track's duration, rounded up, as
	// libavif reads it.
	LoopCount int
	// Frames are the frames in display order: one, for a still file.
	Frames []Frame

	// ICCProfile is the ICC profile of the primary item's 'colr'
	// property of colour_type 'prof' or 'rICC', Exif the Exif metadata of
	// the 'Exif' item that describes the primary item, from its TIFF
	// header on, and XMP the XMP packet of the 'mime' item of content
	// type application/rdf+xml that describes it, each nil when the file
	// holds none or holds it empty. They are returned as the file holds
	// them, and are not parsed or applied: the pixels are not converted
	// from the ICC profile, nor rotated by an Exif or XMP orientation.
	ICCProfile []byte
	Exif       []byte
	XMP        []byte
}

// Frame is one frame of an Animation.
type Frame struct {
	// Image is the frame as Decode returns it: for a still file after
	// the transformative properties of the primary item, which a
	// sequence does not have.
	Image image.Image
	// Duration is how long the frame is displayed: that of its sample,
	// in the timescale of its track, rounded to the nearest nanosecond,
	// and 0 for a still file.
	Duration time.Duration
}

// av1Config returns the 'av1C' property whose fields are those of the
// sequence header s, as AVIF Section 2.2.1 requires them to be, without
// the initial presentation delay, which the sequence header does not
// fix, and without configuration OBUs.
func av1Config(s *av1.SequenceHeader) heif.AV1Config {
	cc, op := &s.ColorConfig, &s.OperatingPoints[0]
	return heif.AV1Config{
		SeqProfile:           s.Profile,
		SeqLevelIdx0:         op.SeqLevelIdx,
		SeqTier0:             op.SeqTier == 1,
		HighBitdepth:         cc.BitDepth > 8,
		TwelveBit:            cc.BitDepth == 12,
		Monochrome:           cc.MonoChrome,
		ChromaSubsamplingX:   cc.SubsamplingX,
		ChromaSubsamplingY:   cc.SubsamplingY,
		ChromaSamplePosition: cc.ChromaSamplePosition,
	}
}

// convertError returns err as the package's own error type when it is
// one of the internal packages' FormatError or UnsupportedError, and as
// it is otherwise, such as an error from the reader or the writer. In
// encoding, the size and the colour description are checked before the
// internal packages see them, so only the size limits of
// ycbcr.FromImage, av1.CheckSize and heif.Metadata.Check are expected to
// reach the caller this way; in decoding, the errors of the container, the AV1 bitstream
// and the conversion of its samples all do.
func convertError(err error) error {
	var (
		af av1.FormatError
		au av1.UnsupportedError
		hf heif.FormatError
		hu heif.UnsupportedError
		yu ycbcr.UnsupportedError
	)
	switch {
	case errors.As(err, &af):
		return FormatError(af)
	case errors.As(err, &hf):
		return FormatError(hf)
	case errors.As(err, &au):
		return UnsupportedError(au)
	case errors.As(err, &hu):
		return UnsupportedError(hu)
	case errors.As(err, &yu):
		return UnsupportedError(yu)
	}
	return err
}
