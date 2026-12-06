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

package jxl

import (
	"fmt"
	"image"
	"io"
	"math/bits"

	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxlcontainer"
)

// ModularOptions are the options of EncodeModular.
type ModularOptions struct {
	// GroupDim is the size of the groups of the frame, 128, 256, 512 or
	// 1024, or 0 for the size that the encoder chooses: a single group of
	// 128 for an image that it holds, and groups of 256 otherwise.
	GroupDim int
}

// EncodeModular returns a codestream of the headers h and a single
// lossless Modular frame of the samples chans, with the options opts,
// which may be nil for the defaults, and the level, 5 or 10, that the
// codestream needs. The channels are those that DecodeModular
// returns for the frame: the colour channels, one for a greyscale image
// and three otherwise, and then each extra channel, of the size of the
// image divided by 2^DimShift, rounded up. Their shifts are ignored.
//
// The headers are written as h gives them, except Modular16BitBuffers,
// which the encoder sets: to true when every channel has 12 bits or
// fewer, which level 5 needs, and to false otherwise. It returns an
// UnsupportedError for headers that it does not write, XYB, floating-point
// samples or more than 16 bits, a preview, an animation or extensions,
// and for an image beyond the size that level 5 allows, and another
// error for headers that do not survive coding, as a field that is out
// of the range of its coding or not the default that a field which is
// not coded takes, and for channels that do not match the headers or
// samples outside the range of the bit depth or options that it does not
// take.
func EncodeModular(h *Headers, chans []Channel, opts *ModularOptions) ([]byte, int, error) {
	o, err := modularEncodeOptions(opts)
	if err != nil {
		return nil, 0, err
	}
	return encodeModular(h, chans, o)
}

// modularEncodeOptions returns the encoder's choices for opts, which may
// be nil for the defaults. GroupDim, when it is set, is 128, 256, 512 or
// 1024.
func modularEncodeOptions(opts *ModularOptions) (encodeOptions, error) {
	o := encodeOptions{groupShift: -1}
	if opts != nil && opts.GroupDim != 0 {
		switch opts.GroupDim {
		case 128, 256, 512, 1024:
			o.groupShift = bits.Len(uint(opts.GroupDim)) - 8
		default:
			return encodeOptions{}, fmt.Errorf("jxl: groups of %d", opts.GroupDim)
		}
	}
	return o, nil
}

// EncodeImage writes m to w as a JPEG XL file of a lossless Modular
// frame, which EncodeModular encodes with the options opts, which
// may be nil for the defaults: the bare codestream when it needs no more
// than level 5, and otherwise the codestream in a container with a 'jxll'
// box of level 10, as cjxl writes a file of that level (Sneyers et al.
// 2025, Section 2.4.6). The image is coded in sRGB, the colour space
// that image/color assumes, with its bounds moved to the origin.
// Repeated content is also stored once, in a reference-only frame, and
// drawn back onto the displayed frame, as patchenc.go describes. An image
// with none is the single frame EncodeModular writes.
//
// m is coded as greyscale when the red, green and blue of every pixel
// are equal, and in RGB otherwise; with an alpha channel only when a
// pixel is not opaque; and in 8 bits when every sample, read in 16 bits,
// is an 8-bit value multiplied by 257, and in 16 bits otherwise, as an
// *image.YCbCr mostly is, whose colours the standard library converts to
// 16 bits. The samples are those of m's pixels, so that a decoder returns
// them as they were:
//
//   - An *image.NRGBA, *image.NRGBA64 or *image.NYCbCrA, or an image of a
//     color.Palette, whose colours are not multiplied by alpha, is coded
//     with an alpha channel that is not associated with the colour
//     channels. The colour of each pixel is coded as the image holds it,
//     that of a fully transparent pixel included; a colour of the palette
//     that is multiplied by alpha is divided by it as
//     color.NRGBA64Model divides it.
//   - Any other image, such as an *image.RGBA or *image.RGBA64, is coded
//     with the colour multiplied by alpha that the RGBA method of its
//     colours returns, and an alpha channel that is associated with the
//     colour channels (Section 4.3.1), so that a fully transparent pixel
//     has the colour 0.
//
// It returns errEmptyImage for an image of no pixels, an UnsupportedError
// for an image beyond the size that level 5 allows or of more samples
// than an int counts the bytes of, which only a 32-bit platform reaches
// within that size, and the errors of EncodeModular and of w.
func EncodeImage(w io.Writer, m image.Image, opts *ModularOptions) error {
	codestream, level, err := EncodeImageCodestream(m, nil, opts)
	if err != nil {
		return err
	}
	return writeFile(w, codestream, level)
}

// EncodeImageCodestream returns the codestream that EncodeImage writes of
// m, and the level, 5 or 10, that it needs, with the ICC profile icc
// embedded in it if icc is not empty (Sneyers et al. 2025, Section
// 4.1.3). The colour encoding then wants an ICC profile, and the profile
// gives the colour space of the samples, which are coded as they are.
// With a profile, m is coded as greyscale only when its colour model is
// color.GrayModel or color.Gray16Model, rather than whenever every pixel
// is grey, so that the caller can tell which kind of profile the
// colour encoding takes, as the colour space of the profile must be that
// of the colour channels. The profile is not parsed: it is checked only
// against the size of 1 to 2^28 bytes that the format codes. It returns
// the errors of EncodeImage.
func EncodeImageCodestream(m image.Image, icc []byte, opts *ModularOptions) ([]byte, int, error) {
	if m == nil {
		return nil, 0, errEmptyImage
	}
	h, chans, err := fromImage(m, icc)
	if err != nil {
		return nil, 0, err
	}
	o, err := modularEncodeOptions(opts)
	if err != nil {
		return nil, 0, err
	}
	if cs, level, ok, err := encodeImagePatches(h, chans, o); err != nil || ok {
		return cs, level, err
	}
	return encodeModular(h, chans, o)
}

// DefaultQuality is the quality of EncodeLossyImage with nil options.
const DefaultQuality = 75

// LossyOptions are the options of EncodeLossyImage.
type LossyOptions struct {
	// Quality ranges from 1 to 100, higher is better, as in jpeg.Options;
	// a value outside the range is clamped to it.
	Quality int
}

// EncodeLossyImage writes m to w as a JPEG XL file of a lossy
// VarDCT frame in XYB (Sneyers et al. 2025, Section 6), at the quality
// that opts gives, DefaultQuality if opts is nil, which
// qualityQuantizer maps to the quantisation of the frame. It writes the
// bare codestream when it needs no more than level 5, and otherwise the
// codestream in a container with a 'jxll' box of level 10, as
// EncodeImage does. The frame is coded with the restricted set of coding
// tools that vardctenc.go describes. Repeated content is also stored
// once, in a lossless reference-only frame, and added back onto the
// VarDCT frame, as patchenc.go describes. An image with none is the
// single VarDCT frame.
//
// The image is read as EncodeImage reads it, with its bounds moved to
// the origin: it is coded as greyscale when the red, green and blue of
// every pixel are equal, and as RGB otherwise, in the colour encoding of
// sRGB, with the bit depth, 8 or 16, that EncodeImage would code its
// samples in, which a decoder takes as that of its output. The colour is
// converted to linear RGB by linearRGB and coded lossily, that of fully
// transparent pixels included. An image with a pixel that is not opaque
// has an alpha channel, coded losslessly with the Modular encoder,
// associated with the colour or not as EncodeImage documents, so that
// the alpha decodes exactly; the colour multiplied by an associated
// alpha is what is coded lossily.
//
// It returns the errors that EncodeImage returns for an image of no
// pixels and for one beyond the size that level 5 allows or of more
// samples than an int counts the bytes of, and those of w.
func EncodeLossyImage(w io.Writer, m image.Image, opts *LossyOptions) error {
	codestream, level, err := EncodeLossyImageCodestream(m, opts)
	if err != nil {
		return err
	}
	return writeFile(w, codestream, level)
}

// EncodeLossyImageCodestream returns the codestream that EncodeLossyImage
// writes of m, and the level, 5 or 10, that it needs, with the errors of
// EncodeLossyImage.
func EncodeLossyImageCodestream(m image.Image, opts *LossyOptions) ([]byte, int, error) {
	if m == nil {
		return nil, 0, errEmptyImage
	}
	quality := DefaultQuality
	if opts != nil {
		quality = opts.Quality
	}
	h, chans, err := fromImage(m, nil)
	if err != nil {
		return nil, 0, err
	}
	if cs, level, ok, err := encodeLossyPatches(h, chans, quality); err != nil || ok {
		return cs, level, err
	}
	return encodeXYBFrames(h, []uint32{0}, wholeFrame(chans, h.Size), quality)
}

// encodeXYBFrames returns a bare codestream of the headers h, set to
// those of an XYB image, and of a lossy VarDCT frame for each of
// durations, placed by placeFrame: frame i codes the channels that
// frame(i) returns of the region of the image that it returns, those
// that fromImage returns of an image of the headers h cut to that
// region, at quality, clamped to 1 to 100, as EncodeLossyImage codes
// them. It returns the level, 5 or 10, that the codestream needs, and
// the errors of writeVarDCTFrame.
func encodeXYBFrames(h *Headers, durations []uint32, frame frameSource, quality int) ([]byte, int, error) {
	md := &h.Metadata
	numColor := numColorChannels(md)
	md.XYBEncoded = true
	// The LF image is coded in Modular buffers of 16 bits, and the extra
	// channels need them for 12 bits or fewer, as EncodeModular sets them.
	md.Modular16BitBuffers = true
	for _, e := range md.ExtraChannels {
		md.Modular16BitBuffers = md.Modular16BitBuffers && e.BitDepth.BitsPerSample <= max16BitBufferBits
	}
	q, quant := qualityQuantizer(min(max(quality, 1), 100))
	var w bitWriter
	writeXYBHeaders(&w, h)
	for i, d := range durations {
		chans, rect := frame(i)
		rgb := linearRGB(md, chans[:numColor])
		f := vardctFrameHeader(md, rectDimensions(rect))
		placeFrame(&f, md, rect, h.Size, d, i == len(durations)-1)
		if err := writeXYBFrame(&w, h, &f, &rgb, chans[numColor:], q, quant); err != nil {
			return nil, 0, err
		}
	}
	return w.b, encodedLevel(h), nil
}

// The ticks per second of the animation header of the animations that
// EncodeAnimationCodestream writes: the durations of their frames are in
// milliseconds.
const (
	animationTicksPerSecond   = 1000
	animationTicksDenominator = 1
)

// AnimationOptions are the options of EncodeAnimationCodestream.
type AnimationOptions struct {
	// Lossless codes every frame as a lossless Modular frame, and
	// Quality is otherwise the quality of the lossy VarDCT frames, from
	// 1 to 100, as in LossyOptions.
	Lossless bool
	Quality  int
	// NumLoops is the number of times the animation plays, 0 for ever.
	NumLoops uint32
	// ICC is the ICC profile of the image, nil or empty for sRGB, which
	// only Lossless writes.
	ICC []byte
}

// EncodeAnimationCodestream returns a bare codestream of an animation of
// frames, frame i shown for durations[i] milliseconds, and the level, 5 or
// 10, that it needs, with the options opts, which may be nil for lossy
// frames at DefaultQuality played for ever. The animation header has
// 1000 ticks per second, one for each millisecond, and the loop count of
// opts (Sneyers et al. 2025, Section 3.1.3), and every frame has its
// duration in ticks, and the last is flagged as the last (Section 3.2). A
// duration of 0 makes a frame a layer of the next rather than a frame of
// its own, which the caller avoids.
//
// The first frame covers the whole image, and each frame after it the
// region that changedRect returns of its samples and those of the frame
// before it, as they are coded: the bounding rectangle of the pixels
// whose colour or alpha differs, or the pixel at the top left when none
// does. Each is blended by replacing onto the canvas that the frame
// before leaves, which placeFrame keeps in animationSlot, so that the
// pixels outside the region are those of the frames before, as a decoder
// reconstructs them. The region is chosen by this rule alone, for the
// reason PATENTS.md gives: never by the size that a frame codes to, nor
// by a count of the pixels that change, and a frame has one region and
// no other blend mode or reference.
//
// Every frame has the size of the first, and its bounds are moved to the
// origin. The image header holds one colour form for all of them, which
// animationForm chooses as EncodeImage chooses that of one image: in
// greyscale only when every frame would be, with an alpha channel and in
// 16 bits when any frame would be, and with an associated alpha channel
// only when no frame's colour model is one of those that EncodeImage
// codes with straight colour, whose frames then have the colour of the
// others divided by alpha as color.NRGBA64Model divides it.
//
// With Lossless, each frame is coded as EncodeModular codes the channels
// of an image, with the ICC profile of opts, but with no RCT in any of
// its streams and with no patches, so that no colour transform switches
// from one frame or group to the next and no frame draws from another,
// for the reason PATENTS.md gives. Otherwise each is coded as
// encodeXYBFrames codes an image, at the quality of opts, again with no
// patches.
//
// It returns errEmptyImage for no frames, a nil frame or a first frame
// of no pixels, an error for a number of durations other than that of
// the frames and for a frame of another size than the first, an
// UnsupportedError for an ICC profile without Lossless, and the other
// errors of EncodeImageCodestream and EncodeLossyImageCodestream.
func EncodeAnimationCodestream(frames []image.Image, durations []uint32, opts *AnimationOptions) ([]byte, int, error) {
	if opts == nil {
		opts = &AnimationOptions{Quality: DefaultQuality}
	}
	switch {
	case len(frames) == 0:
		return nil, 0, errEmptyImage
	case len(durations) != len(frames):
		return nil, 0, fmt.Errorf("jxl: %d durations for %d frames", len(durations), len(frames))
	case len(opts.ICC) != 0 && !opts.Lossless:
		return nil, 0, UnsupportedError("ICC profile with lossy coding")
	}
	var size image.Point
	for i, m := range frames {
		if m == nil {
			return nil, 0, errEmptyImage
		}
		switch s := m.Bounds().Size(); {
		case i == 0:
			size = s
		case s != size:
			return nil, 0, fmt.Errorf("jxl: frame %d of %dx%d, not the size of the first, %dx%d", i, s.X, s.Y, size.X, size.Y)
		}
	}
	if err := checkImageSize(size); err != nil {
		return nil, 0, err
	}
	form := animationForm(frames, opts.ICC)
	h := form.headers(size, opts.ICC)
	h.Metadata.Animation = &AnimationHeader{
		TicksPerSecondNumerator:   animationTicksPerSecond,
		TicksPerSecondDenominator: animationTicksDenominator,
		NumLoops:                  opts.NumLoops,
	}
	var prev []Channel
	frame := func(i int) ([]Channel, image.Rectangle) {
		chans := form.channels(frameSamples(frames[i], form.straight), size)
		rect := image.Rectangle{Max: size}
		if i > 0 {
			rect = changedRect(prev, chans)
		}
		prev = chans
		return cropChannels(chans, rect), rect
	}
	if opts.Lossless {
		return encodeModularFrames(h, true, durations, frame, encodeOptions{groupShift: -1, noRCT: true})
	}
	return encodeXYBFrames(h, durations, frame, opts.Quality)
}

// A frameSource returns the channels that frame i of a codestream codes,
// each of the size of the region of the image that it also returns, as
// fromImage returns those of an image cut to that region. The encoders
// call it once for each frame, in order.
type frameSource func(i int) ([]Channel, image.Rectangle)

// wholeFrame returns the frameSource of a codestream whose every frame
// codes chans, which cover the whole image of the given size.
func wholeFrame(chans []Channel, size Dimensions) frameSource {
	rect := image.Rect(0, 0, int(size.Width), int(size.Height))
	return func(int) ([]Channel, image.Rectangle) { return chans, rect }
}

// rectDimensions returns the size of r.
func rectDimensions(r image.Rectangle) Dimensions {
	return Dimensions{Width: uint32(r.Dx()), Height: uint32(r.Dy())}
}

// animationSlot is the reference slot in which the encoder keeps each
// frame of an animation but the last, once blended, so that the next
// frame is blended onto the canvas that it leaves (Sneyers et al. 2025,
// Section 3.2.4). A frame that has a duration is kept only in a slot
// other than 0, as canBeReferenced decides.
const animationSlot = 1

// placeFrame sets in f, the header of a frame of an image of metadata m
// and the given size whose frame header gives the size of the region
// rect, what places the frame in the codestream: an origin and a size of
// its own when rect is not the whole image, with every channel blended,
// by replacing, onto the canvas that animationSlot keeps (Sneyers et al.
// 2025, Section 3.2.4); its duration d in ticks and whether it is the
// last; and, for a frame of an animation that is not the last,
// animationSlot as the slot in which it is kept once blended.
func placeFrame(f *FrameHeader, m *ImageMetadata, rect image.Rectangle, size Dimensions, d uint32, last bool) {
	if rect != image.Rect(0, 0, int(size.Width), int(size.Height)) {
		f.CustomSizeOrOrigin = true
		f.X0, f.Y0 = int32(rect.Min.X), int32(rect.Min.Y)
		f.Blending.Source = animationSlot
		for i := range f.ExtraChannelBlending {
			f.ExtraChannelBlending[i].Source = animationSlot
		}
	}
	f.Duration, f.IsLast = d, last
	if m.Animation != nil && !last {
		f.SaveAsReference = animationSlot
	}
}

// changedRect returns the region that a frame of an animation whose
// channels are cur codes after the frame whose channels are prev, of the
// same sizes: the bounding rectangle of the pixels at which a sample of
// any channel differs, or the pixel at the top left when none does,
// since a frame codes at least one pixel. Every channel has the size of
// the image.
func changedRect(prev, cur []Channel) image.Rectangle {
	w, h := cur[0].Width, cur[0].Height
	r := image.Rectangle{Min: image.Point{X: w, Y: h}}
	for y := range h {
		for c := range cur {
			p, q := prev[c].Pix[y*w:(y+1)*w], cur[c].Pix[y*w:(y+1)*w]
			x0 := 0
			for x0 < w && p[x0] == q[x0] {
				x0++
			}
			if x0 == w {
				continue
			}
			x1 := w
			for p[x1-1] == q[x1-1] {
				x1--
			}
			r.Min.X, r.Max.X = min(r.Min.X, x0), max(r.Max.X, x1)
			r.Min.Y, r.Max.Y = min(r.Min.Y, y), y+1
		}
	}
	if r.Empty() {
		return image.Rect(0, 0, 1, 1)
	}
	return r
}

// cropChannels returns the channels chans, each of the size of the
// image, cut to the region r of it: chans itself when r is the whole
// image, and copies of their samples in r otherwise.
func cropChannels(chans []Channel, r image.Rectangle) []Channel {
	w, h := chans[0].Width, chans[0].Height
	if r == image.Rect(0, 0, w, h) {
		return chans
	}
	out := make([]Channel, len(chans))
	for c, ch := range chans {
		pix := make([]int32, 0, r.Dx()*r.Dy())
		for y := r.Min.Y; y < r.Max.Y; y++ {
			pix = append(pix, ch.Pix[y*w+r.Min.X:y*w+r.Max.X]...)
		}
		out[c] = Channel{Width: r.Dx(), Height: r.Dy(), Pix: pix}
	}
	return out
}

// RecompressJPEG writes to w the JPEG file j, as jpegdata.Decode parses
// it, recompressed losslessly (Sneyers et al. 2025, Sections 1.1.13 and
// 2.4.3): a file in the container format whose codestream codes the
// quantised DCT coefficients of j as one VarDCT frame, which a decoder
// renders as it would j, and whose 'jbrd' box holds what a decoder needs
// besides to write j again byte for byte. The frame and the box are laid
// out as libjxl's encoder lays them out, so that its decoder writes j
// again, as recompress.go describes, before an 'Exif' box of the Exif of
// j and an 'xml ' box of its XMP, if it has them:
//
//   - An ICC profile in APP2 segments is the colour encoding of the image,
//     and is otherwise sRGB.
//   - The first Exif of an APP1 segment goes in an 'Exif' box, and its
//     orientation is that of the image.
//   - The first XMP of an APP1 segment goes in an 'xml ' box.
//
// The codestream needs level 10 for quantisation values beyond 32767,
// which a JPEG file of 16-bit tables may hold, and for an image beyond
// the size of level 5, and the file then has a 'jxll' box.
//
// It returns an UnsupportedError for a JPEG file that JPEG XL cannot
// recompress, or that libjxl's encoder rejects: one of other than 1 or 3
// components, of sampling factors that no chroma subsampling gives, of
// an RGB file of subsampled components, of quantisation tables whose
// ratios are too large or of which no component uses one, of an ICC
// profile in chunks out of order, or beyond the limits of the fields of
// the reconstruction data. Errors from w are returned as they are.
func RecompressJPEG(w io.Writer, j *jpegdata.JPEG) error {
	return recompressJPEG(w, j, false)
}

// recompressJPEG writes to w what RecompressJPEG writes of j, with the
// colour correlation of the frame its default if defaultCorrelation is
// true, as encodeJPEG writes it.
func recompressJPEG(w io.Writer, j *jpegdata.JPEG, defaultCorrelation bool) error {
	codestream, level, boxes, err := encodeJPEG(j, defaultCorrelation)
	if err != nil {
		return err
	}
	if level == 5 {
		level = 0
	}
	return jxlcontainer.Write(w, codestream, &jxlcontainer.WriteOptions{Level: level, Boxes: boxes})
}

// writeFile writes to w the codestream of the given level: the bare
// codestream for level 5, and otherwise the codestream in a container
// with a 'jxll' box of the level, as cjxl writes a file of level 10
// (Sneyers et al. 2025, Section 2.4.6).
func writeFile(w io.Writer, codestream []byte, level int) error {
	if level == 5 {
		_, err := w.Write(codestream)
		return err
	}
	return jxlcontainer.Write(w, codestream, &jxlcontainer.WriteOptions{Level: level})
}
