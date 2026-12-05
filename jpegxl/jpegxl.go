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

package jpegxl

import (
	"errors"
	"image"
	"time"

	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// FormatError reports that the input is not a valid JPEG XL file, or
// for RecompressJPEG not a valid JPEG file, or that Encode was given an
// image or metadata that JPEG XL cannot hold.
type FormatError string

func (e FormatError) Error() string { return "jpegxl: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid JPEG XL file that
// uses a feature outside the package's scope, such as an animation, that
// Encode was given an image or options that the package does not
// encode, such as an ICC profile with lossy coding, that RecompressJPEG
// was given a JPEG file that it does not recompress, or that
// ReconstructJPEG was given a JPEG XL file that holds no JPEG file.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "jpegxl: unsupported feature: " + string(e) }

// maxMetadataSize is the most bytes of an ICC profile, Exif or XMP that
// the package reads or writes, the bound of 16 MiB that every package of
// the module applies to metadata.
const maxMetadataSize = 16 << 20

// Animation is a JPEG XL file as DecodeAll returns it: the image of a
// still file as an animation of one frame, as webp.DecodeAll and
// avif.DecodeAll return a still file, so that a caller reads the
// metadata of every JPEG XL file in one way, and so that the animations
// that the package does not decode yet can be returned in the same form.
type Animation struct {
	// Config is the colour model and size of the image, as DecodeConfig
	// returns them.
	Config image.Config
	// LoopCount is the number of times the animation is played, 0
	// meaning without end. It is 1 for a still file.
	LoopCount int
	// Frames are the frames in display order: one, for a still file.
	Frames []Frame

	// ICCProfile is the ICC profile embedded in the codestream, which
	// describes the colour space of the samples in place of the colour
	// encoding of the image header (Sneyers et al. 2025, Section 4.1.3),
	// Exif the Exif metadata of the 'Exif' box, from its TIFF header on,
	// and XMP the XMP packet of the 'xml ' box (Section 2.4.1), each nil
	// when the file holds none or holds it empty. They are returned as
	// the file holds them, and are not parsed or applied: the pixels are
	// not converted from the ICC profile, nor rotated by an Exif or XMP
	// orientation.
	ICCProfile []byte
	Exif       []byte
	XMP        []byte
}

// AnimationConfig is what the headers of a JPEG XL file and of its frames
// say about the Animation that DecodeAll returns for it. DecodeAllConfig
// returns one.
type AnimationConfig struct {
	// Config is the colour model and size of the image, as
	// Animation.Config holds it.
	Config image.Config
	// Frames is the number of displayed frames, 1 for a still image.
	Frames int
	// FramePixels is the number of pixels of the frames that Decode and
	// DecodeAll decode, all of them together: the sum, over every frame
	// of the codestream but the preview frame and LF frames, of the
	// larger of the frame's upsampled size and the size of the image,
	// so that it bounds compositing a frame onto the image as well as
	// decoding it. For the still images that the package decodes it is
	// the size of the image. Decoding the files of the corpus of the
	// tests, with Decode or DecodeAll, takes at most 160 bytes for each
	// of these pixels and 1 MiB besides about twice the file, which the
	// package documentation describes as a measure rather than a bound.
	FramePixels int
}

// Frame is one frame of an Animation.
type Frame struct {
	// Image is the frame as Decode returns it, turned by the orientation
	// of the image header.
	Image image.Image
	// Duration is how long the frame is displayed, 0 for a still file.
	Duration time.Duration
}

// convertError returns err as the package's own error type when it is
// one of the internal packages' FormatError or UnsupportedError, and as
// it is otherwise, such as io.ErrUnexpectedEOF or an error from the
// reader or the writer.
func convertError(err error) error {
	var (
		jf jxl.FormatError
		ju jxl.UnsupportedError
		cf jxlcontainer.FormatError
		cu jxlcontainer.UnsupportedError
		df jpegdata.FormatError
		du jpegdata.UnsupportedError
	)
	switch {
	case errors.As(err, &df):
		return FormatError(df)
	case errors.As(err, &du):
		return UnsupportedError(du)
	case errors.As(err, &jf):
		return FormatError(jf)
	case errors.As(err, &ju):
		return UnsupportedError(ju)
	case errors.As(err, &cf):
		return FormatError(cf)
	case errors.As(err, &cu):
		return UnsupportedError(cu)
	}
	return err
}
