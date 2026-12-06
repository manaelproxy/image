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
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"math/bits"
	"time"

	"manael.org/x/image/internal/brotli"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// The signatures of a JPEG XL file (Sneyers et al. 2025, Section 2.1.2):
// a naked codestream starts with the codestream signature, and a file in
// the container format with the signature box.
const (
	codestreamSignature = "\xff\x0a"
	containerSignature  = "\x00\x00\x00\x0cJXL \x0d\x0a\x87\x0a"
)

func init() {
	image.RegisterFormat("jxl", codestreamSignature, Decode, DecodeConfig)
	image.RegisterFormat("jxl", containerSignature, Decode, DecodeConfig)
}

// Decode reads a JPEG XL image from r and returns it as an image.Image,
// of the type that the package documentation lists for its samples,
// turned by the orientation of its image header.
//
// It reads the file to its end and keeps its codestream in memory. It
// returns a FormatError for a malformed file, io.ErrUnexpectedEOF for one
// that ends early, and an UnsupportedError for a valid file outside the
// package's scope, which the package documentation lists, such as an
// animation.
func Decode(r io.Reader) (image.Image, error) {
	f, err := read(r, false, false, false)
	if err != nil {
		return nil, err
	}
	return f.decode()
}

// DecodeConfig returns the colour model and the size of a JPEG XL image
// without decoding it: the colour model of the image that Decode returns,
// and its size once the orientation of the image header has turned it.
//
// It reads the file only up to the end of the headers of its codestream,
// the embedded ICC profile included, and returns the errors that Decode
// returns for them. A file whose frames are malformed or use a feature
// outside the package's scope returns its error only from Decode.
func DecodeConfig(r io.Reader) (image.Config, error) {
	z, err := jxlcontainer.NewReader(r, false)
	if err != nil {
		return image.Config{}, convertError(err)
	}
	z.StopAtCodestreamEnd()
	h, _, err := readHeaders(z)
	if err != nil {
		return image.Config{}, err
	}
	l, err := layoutOf(h, false, false)
	if err != nil {
		return image.Config{}, err
	}
	return l.config(), nil
}

// DecodeAll reads a JPEG XL file from r and returns its frames, with the
// ICC profile embedded in the codestream and the Exif and XMP of the
// file's boxes. A still image is an Animation of one frame, as Decode
// returns it. An animation is returned frame by frame as a decoder that
// coalesces frames returns it, as djxl decodes it by default (Sneyers et
// al. 2025, Sections 3.1.3 and 3.2.4): each displayed frame that has a
// duration or is the last, as the canvas once it and the frames of
// duration 0 before it, its layers, are composited, turned by the
// orientation of the image header, with its duration and the loop count
// of the animation header. Each frame is an image of its own, which
// shares no samples with another.
//
// Of several 'Exif' boxes, or several 'xml ' boxes, the first is
// returned and the others are not read. Exif or XMP that the file holds
// in a Brotli-compressed 'brob' box, as cjxl writes them by default, is
// decompressed (RFC 7932), and a Brotli stream that is not valid returns
// a FormatError, so DecodeAll can fail on a file that Decode reads. An
// 'Exif' box whose offset to the TIFF header lies past its end returns a
// FormatError, and an ICC profile, Exif or XMP of more than 16 MiB an
// UnsupportedError, a compressed box once it decompresses to more. A
// loop count that an int cannot hold, which only a 32-bit platform
// meets, and a frame duration that a time.Duration cannot hold return an
// UnsupportedError. It returns the other errors of Decode, but those of
// an animation, which Decode does not return.
func DecodeAll(r io.Reader) (*Animation, error) {
	f, err := read(r, true, false, true)
	if err != nil {
		return nil, err
	}
	exif, xmp, err := metadata(f.boxes)
	if err != nil {
		return nil, err
	}
	anim := f.h.Metadata.Animation
	a := &Animation{
		Config:    f.layout.config(),
		LoopCount: 1,
		Exif:      exif,
		XMP:       xmp,
	}
	if anim != nil {
		// layoutOf checked that an int holds the count.
		a.LoopCount = int(anim.NumLoops)
	}
	if len(f.h.ICC) != 0 {
		a.ICCProfile = f.h.ICC
	}
	err = jxl.DecodeFrames(f.codestream, f.h, f.level, func(m *jxl.Image, ticks uint32) error {
		d, err := frameDuration(ticks, anim)
		if err != nil {
			return err
		}
		a.Frames = append(a.Frames, Frame{Image: f.layout.toImage(m), Duration: d})
		return nil
	})
	if err != nil {
		return nil, convertError(err)
	}
	return a, nil
}

// frameDuration returns the duration of a frame of ticks ticks of
// animation a, nil for a still image: ticks times the denominator over
// the numerator of the ticks per second of the animation header (Sneyers
// et al. 2025, Section 3.1.3), rounded to the nearest nanosecond, as
// avif.DecodeAll rounds the duration of a sample. A duration of more
// than a time.Duration holds, of up to 2^32 − 1 ticks of 1024 seconds,
// returns an UnsupportedError.
func frameDuration(ticks uint32, a *jxl.AnimationHeader) (time.Duration, error) {
	if a == nil || ticks == 0 {
		return 0, nil
	}
	// The numerator and the denominator are at least 1, and the
	// denominator at most 1024, so that ticks times it fits in 42 bits,
	// and times a second in 72.
	num := uint64(a.TicksPerSecondNumerator)
	hi, lo := bits.Mul64(uint64(ticks)*uint64(a.TicksPerSecondDenominator), uint64(time.Second))
	var carry uint64
	lo, carry = bits.Add64(lo, num/2, 0)
	hi += carry
	if hi < num {
		if q, _ := bits.Div64(hi, lo, num); q <= math.MaxInt64 {
			return time.Duration(q), nil
		}
	}
	return 0, UnsupportedError(fmt.Sprintf("frame duration of %d ticks of %d/%d s, more than a time.Duration holds", ticks, a.TicksPerSecondDenominator, a.TicksPerSecondNumerator))
}

// ReconstructJPEG reads a JPEG XL file from r that holds a JPEG file
// losslessly, as RecompressJPEG and cjxl --lossless_jpeg=1 write one,
// and writes to w that JPEG file, byte for byte as djxl writes it. Unlike
// Decode, it does not decode the pixels: it completes the JPEG file that
// the reconstruction data of the 'jbrd' box describe with the quantised
// DCT coefficients of the one VarDCT frame of the codestream, the ICC
// profile of the codestream and the Exif and XMP of the first 'Exif' and
// 'xml ' boxes, decompressed from a 'brob' box, as the package
// documentation describes.
//
// It reads the file to its end and keeps it in memory, as DecodeAll
// does, and allocates in proportion to the size of the image, which
// DecodeConfig reports. It returns an UnsupportedError for a file
// without a 'jbrd' box, or with one after the start of the first frame,
// which libjxl's decoder does not use, and for an ICC profile of more
// than 16 MiB, as Decode does; a FormatError for a malformed file, for
// reconstruction data that are malformed, and for a file whose
// codestream or metadata cannot complete the JPEG file that they
// describe, which the package documentation lists; and
// io.ErrUnexpectedEOF for one that ends early. Nothing is written to w
// before the whole JPEG file is reconstructed. An error from r or w is
// returned as is.
func ReconstructJPEG(w io.Writer, r io.Reader) error {
	z, err := jxlcontainer.NewReader(r, true)
	if err != nil {
		return convertError(err)
	}
	codestream, err := io.ReadAll(z)
	if err != nil {
		return convertError(err)
	}
	h, err := parseHeaders(codestream, z.Level())
	if err != nil {
		return err
	}
	// libjxl's decoder attaches the reconstruction data to the first
	// frame, which starts where the headers end, and does not use a
	// 'jbrd' box that it reads after that (HandleBoxes and
	// JxlDecoderProcessCodestream in lib/jxl/decode.cc).
	if offset, ok := z.JPEGReconstructionOffset(); ok && offset > uint64(h.Len) {
		return UnsupportedError("'jbrd' box after the start of the first frame")
	}
	if err := jxl.CheckImageSize(h); err != nil {
		return convertError(err)
	}
	// The file is reconstructed in memory, since jxl.ReconstructJPEG may
	// find an error in the reconstruction data once it has written part
	// of the file.
	var buf bytes.Buffer
	if err := jxl.ReconstructJPEG(&buf, codestream, z.Level(), z.Boxes()); err != nil {
		return convertError(err)
	}
	_, err = w.Write(buf.Bytes())
	return err
}

// DecodeAllConfig returns the colour model and size of a JPEG XL image,
// the number of its displayed frames and the pixels of its frames
// together, without decoding any frame, so that a caller can check them
// against its budget before calling Decode or DecodeAll. It reports the
// frames that DecodeAll returns: one for a still image, and for an
// animation each displayed frame that has a duration or is the last.
// Its FramePixels count every frame of the codestream, those composited
// into a frame that DecodeAll returns too.
//
// It reads the headers of the codestream, the embedded ICC profile
// included, and the header and table of contents of each frame up to the
// last, skipping the sections of each by the sizes that its table of
// contents gives, and returns the errors that Decode and DecodeAll return
// for them, such as the UnsupportedError of more than 65536 frames, of a
// loop count that an int cannot hold or of a frame duration that a
// time.Duration cannot hold, and io.ErrUnexpectedEOF for a file that
// ends before the last section of the last frame. It keeps no
// section and decodes none, so it allocates in proportion to the headers
// and the tables of contents, whatever the size of the frames. It reads
// no box after the codestream, so DecodeAll may fail on a file that
// DecodeAllConfig reads, on its metadata as on a section that only
// decoding finds malformed or unsupported.
func DecodeAllConfig(r io.Reader) (AnimationConfig, error) {
	z, err := jxlcontainer.NewReader(r, false)
	if err != nil {
		return AnimationConfig{}, convertError(err)
	}
	// readHeaders and readUntil read ahead of the headers, which would
	// otherwise read every box after a short codestream.
	z.StopAtCodestreamEnd()
	h, buf, err := readHeaders(z)
	if err != nil {
		return AnimationConfig{}, err
	}
	l, err := layoutOf(h, false, true)
	if err != nil {
		return AnimationConfig{}, err
	}
	frames, pixels, err := scanFrames(z, h, buf)
	if err != nil {
		return AnimationConfig{}, err
	}
	return AnimationConfig{Config: l.config(), Frames: frames, FramePixels: pixels}, nil
}

// scanFrames reads the header and the table of contents of each frame
// of the codestream of z, whose headers h buf begins with, up to the
// last, checks them with a FrameScan and skips the sections by the sizes
// that the table of contents gives, and returns the displayed frames and
// the pixels of the frames that FrameScan counts. It checks the duration
// of each frame of an animation as DecodeAll converts it. It holds at
// most twice the bytes of one frame header and table of contents, at
// least 1 KiB, besides those of the sections it reads with them, and
// keeps none of them.
func scanFrames(z *jxlcontainer.Reader, h *jxl.Headers, buf []byte) (frames, pixels int, err error) {
	s := jxl.NewFrameScan(h)
	preview := h.Metadata.Preview != nil
	for {
		var (
			fr          *jxl.Frame
			headerLen   int
			sectionsLen uint64
		)
		var err error
		buf, err = readUntil(z, buf, func(buf []byte) error {
			var err error
			fr, headerLen, sectionsLen, err = jxl.ParseFrameHeader(buf, preview, h, z.Level())
			return convertError(err)
		})
		if err != nil {
			return 0, 0, err
		}
		if !fr.Preview {
			if _, err := frameDuration(fr.Header.Duration, h.Metadata.Animation); err != nil {
				return 0, 0, err
			}
		}
		preview = false
		done, err := s.Next(fr)
		if err != nil {
			return 0, 0, convertError(err)
		}
		// The sections that buf holds are dropped, and the rest skipped.
		buf = buf[headerLen:]
		if sectionsLen <= uint64(len(buf)) {
			buf = buf[sectionsLen:]
		} else {
			if err := skip(z, sectionsLen-uint64(len(buf))); err != nil {
				return 0, 0, err
			}
			buf = nil
		}
		if done {
			// FrameScan returns an UnsupportedError for frames of more
			// pixels than an int counts.
			return s.Frames(), int(s.FramePixels()), nil
		}
	}
}

// DecodeHDR reads a still JPEG XL image from r and returns it as an
// HDRImage: its samples at the precision that the codestream decodes
// them to, the colour encoding of its image header and its Exif and XMP,
// as the package documentation describes. Unlike Decode, it returns the
// images of floating-point samples and of integers of more than 16 bits,
// as a *FloatImage, and those of the PQ and HLG transfer functions, as
// their signal; it returns those of 16 bits or fewer and of any other
// colour encoding in the types that Decode returns, with the same samples.
//
// It returns the errors that DecodeAll returns, and an UnsupportedError
// for what neither decodes, such as an animation.
func DecodeHDR(r io.Reader) (*HDRImage, error) {
	f, err := read(r, true, true, false)
	if err != nil {
		return nil, err
	}
	exif, xmp, err := metadata(f.boxes)
	if err != nil {
		return nil, err
	}
	m, err := f.decode()
	if err != nil {
		return nil, err
	}
	return &HDRImage{Pixels: m, Color: colorOf(f.h), Exif: exif, XMP: xmp}, nil
}

// DecodeHDRConfig returns the colour model and size of the Pixels that
// DecodeHDR returns for a JPEG XL image, whether they are a *FloatImage,
// the colour encoding and the pixels of its frames together, without
// decoding any frame, so that a caller can check them against its budget
// before calling DecodeHDR. It reads the headers of the codestream and
// the header and table of contents of each frame, skipping the sections,
// as DecodeAllConfig does, and returns the errors that DecodeHDR returns
// for them, and io.ErrUnexpectedEOF for a file that ends before the last
// section of the last frame. It allocates in proportion to the headers
// and the tables of contents, whatever the size of the frames. It reads
// no box after the codestream, so it returns no Exif or XMP, and
// DecodeHDR may fail on a file that it reads, on its metadata as on a
// section that only decoding finds malformed or unsupported.
func DecodeHDRConfig(r io.Reader) (HDRConfig, error) {
	z, err := jxlcontainer.NewReader(r, false)
	if err != nil {
		return HDRConfig{}, convertError(err)
	}
	z.StopAtCodestreamEnd()
	h, buf, err := readHeaders(z)
	if err != nil {
		return HDRConfig{}, err
	}
	l, err := layoutOf(h, true, false)
	if err != nil {
		return HDRConfig{}, err
	}
	_, pixels, err := scanFrames(z, h, buf)
	if err != nil {
		return HDRConfig{}, err
	}
	return HDRConfig{Config: l.config(), Float: l.float, Color: colorOf(h), FramePixels: pixels}, nil
}

// skip reads n bytes of the codestream from z and drops them, and returns
// io.ErrUnexpectedEOF when it ends before them.
func skip(z *jxlcontainer.Reader, n uint64) error {
	for n > 0 {
		k := int64(min(n, math.MaxInt64))
		m, err := io.CopyN(io.Discard, z, k)
		n -= uint64(m)
		switch {
		case err == io.EOF:
			return io.ErrUnexpectedEOF
		case err != nil:
			return convertError(err)
		}
	}
	return nil
}

// metadata returns the Exif of the first 'Exif' box of boxes, from its
// TIFF header on, and the XMP of the first 'xml ' box, each nil when it
// is absent or empty. Either may be compressed in a 'brob' box, which is
// decompressed.
func metadata(boxes []jxlcontainer.Box) (exif, xmp []byte, err error) {
	var haveExif, haveXMP bool
	for _, b := range boxes {
		t, payload := b.Type, b.Data
		compressed := t == jxlcontainer.TypeBrotli
		if compressed {
			// Reader checks that a 'brob' box holds the type of the box
			// it compresses.
			t, payload = jxlcontainer.BoxType(b.Data[:4]), b.Data[4:]
		}
		switch {
		case t == jxlcontainer.TypeExif && !haveExif:
			haveExif = true
			if compressed {
				// The payload of an 'Exif' box has a 4-byte offset
				// before the Exif.
				if payload, err = decompress(payload, 4+maxMetadataSize, "Exif"); err != nil {
					return nil, nil, err
				}
			}
			if exif, err = exifData(payload); err != nil {
				return nil, nil, err
			}
		case t == jxlcontainer.TypeXML && !haveXMP:
			haveXMP = true
			if compressed {
				if payload, err = decompress(payload, maxMetadataSize, "XMP"); err != nil {
					return nil, nil, err
				}
			}
			if len(payload) > maxMetadataSize {
				return nil, nil, UnsupportedError(fmt.Sprintf("XMP of %d bytes, more than 16 MiB", len(payload)))
			}
			if len(payload) != 0 {
				xmp = payload
			}
		}
	}
	return exif, xmp, nil
}

// decompress returns the payload of the box that the Brotli stream of a
// 'brob' box holds (Sneyers et al. 2025, Section 2.4.2), of at most limit
// bytes; what names the metadata in errors. A stream that ends early
// lies within its box, and so is malformed.
func decompress(stream []byte, limit int, what string) ([]byte, error) {
	data, err := brotli.Decode(stream, limit)
	var (
		bf brotli.FormatError
		bu brotli.UnsupportedError
	)
	switch {
	case err == nil:
		return data, nil
	case errors.As(err, &bu):
		return nil, UnsupportedError(fmt.Sprintf("%s of more than 16 MiB in a 'brob' box", what))
	case errors.As(err, &bf):
		return nil, FormatError(fmt.Sprintf("Brotli stream of %s in its 'brob' box: %s", what, string(bf)))
	case errors.Is(err, io.ErrUnexpectedEOF):
		return nil, FormatError(fmt.Sprintf("Brotli stream of %s cut short in its 'brob' box", what))
	}
	return nil, err
}

// exifData returns the Exif of the payload of an 'Exif' box: a 4-byte
// big-endian offset to the TIFF header, which libjxl's encoder writes
// before the Exif data (JxlEncoderAddBox in lib/jxl/encode.cc and
// jxl::FindExifTagPosition in lib/jxl/exif.h read it), and the data, of
// which the bytes from the TIFF header on are returned, as avif.DecodeAll
// returns those of an HEIF 'Exif' item.
func exifData(payload []byte) ([]byte, error) {
	if len(payload) < 4 {
		return nil, FormatError("'Exif' box too short for its offset")
	}
	offset := uint64(binary.BigEndian.Uint32(payload))
	data := payload[4:]
	if offset > uint64(len(data)) {
		return nil, FormatError("'Exif' box offset past its end")
	}
	data = data[offset:]
	if len(data) > maxMetadataSize {
		return nil, UnsupportedError(fmt.Sprintf("Exif of %d bytes, more than 16 MiB", len(data)))
	}
	if len(data) == 0 {
		return nil, nil
	}
	return data, nil
}

// file is a JPEG XL file read into memory: its codestream, of the level
// that the file declares, with the headers parsed and checked, and,
// when they are kept, the boxes besides those that structure the file.
type file struct {
	codestream []byte
	level      int
	h          *jxl.Headers
	layout     layout
	boxes      []jxlcontainer.Box
}

// read reads the file from r to its end, keeping its boxes if keep is
// set, and parses and checks the headers of its codestream, for DecodeHDR
// if hdr is set and for DecodeAll if anim is set, as layoutOf checks
// them.
func read(r io.Reader, keep, hdr, anim bool) (*file, error) {
	z, err := jxlcontainer.NewReader(r, keep)
	if err != nil {
		return nil, convertError(err)
	}
	codestream, err := io.ReadAll(z)
	if err != nil {
		return nil, convertError(err)
	}
	h, err := parseHeaders(codestream, z.Level())
	if err != nil {
		return nil, err
	}
	l, err := layoutOf(h, hdr, anim)
	if err != nil {
		return nil, err
	}
	return &file{codestream: codestream, level: z.Level(), h: h, layout: l, boxes: z.Boxes()}, nil
}

// parseHeaders parses the headers of codestream, of the given level,
// with an embedded ICC profile of at most 16 MiB.
func parseHeaders(codestream []byte, level int) (*jxl.Headers, error) {
	h, err := jxl.ParseHeadersMaxICC(codestream, level, maxMetadataSize)
	return h, convertError(err)
}

// headerChunk is the most bytes that readHeaders reads before it first
// parses the headers. The headers of most files take a few dozen bytes,
// and those with an ICC profile a few hundred to a few thousand.
const headerChunk = 1 << 10

// readHeaders reads the codestream from z up to the end of its headers,
// and parses them. It reads as many bytes again as it holds each time the
// headers end past them, so that it reads at most twice the bytes of the
// headers, and parses them as many times as the bytes double. It returns
// the bytes that it read past the headers besides them.
func readHeaders(z *jxlcontainer.Reader) (*jxl.Headers, []byte, error) {
	var h *jxl.Headers
	buf, err := readUntil(z, nil, func(buf []byte) error {
		var err error
		h, err = parseHeaders(buf, z.Level())
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return h, buf[h.Len:], nil
}

// readUntil reads the codestream from z after the bytes of buf, which it
// has read already, until parse, given every byte read so far, returns
// anything but io.ErrUnexpectedEOF, and returns those bytes and its
// error. It reads at least headerChunk bytes and as many again as it
// holds each time parse asks for more, so that it holds at most twice the
// bytes that parse needs, besides those of buf, and a stream that ends
// before parse has what it needs returns io.ErrUnexpectedEOF.
func readUntil(z *jxlcontainer.Reader, buf []byte, parse func([]byte) error) ([]byte, error) {
	if len(buf) > 0 {
		if err := parse(buf); !errors.Is(err, io.ErrUnexpectedEOF) {
			return buf, err
		}
	}
	for {
		n := max(len(buf), headerChunk)
		buf = append(buf, make([]byte, n)...)
		start := len(buf) - n
		m, rerr := io.ReadFull(z, buf[start:])
		buf = buf[:start+m]
		err := parse(buf)
		if !errors.Is(err, io.ErrUnexpectedEOF) {
			return buf, err
		}
		switch rerr {
		case nil:
		case io.EOF, io.ErrUnexpectedEOF:
			return nil, io.ErrUnexpectedEOF
		default:
			return nil, convertError(rerr)
		}
	}
}

// decode decodes the image of the codestream: with jxl.DecodeFloat for
// a *FloatImage, so that every sample is the floating-point sample of
// libjxl's decoder, and with jxl.Decode otherwise.
func (f *file) decode() (image.Image, error) {
	dec := jxl.Decode
	if f.layout.float {
		dec = jxl.DecodeFloat
	}
	m, err := dec(f.codestream, f.h, f.level)
	if err != nil {
		return nil, convertError(err)
	}
	return f.layout.toImage(m), nil
}

// A layout is how the channels of an image that the package decodes
// become an image.Image.
type layout struct {
	// width and height are the size of the image before the orientation
	// turns it, which is 1 to 8 as in Exif.
	width, height int
	orientation   uint32
	// numColor is the number of colour channels, 1 for greyscale and 3
	// for RGB.
	numColor int
	// alpha is the index among the channels of the image of the alpha
	// channel, the first extra channel of the type, or -1 when there is
	// none. associated reports whether the colour is premultiplied by it.
	alpha      int
	associated bool
	// black is the index among the channels of the image of the black
	// channel of a CMYK image, the first extra channel of the type, or -1
	// when the image is not CMYK.
	black int
	// colorBits, alphaBits and blackBits are the bit depths of the colour
	// channels, of the alpha channel and of the black channel, from 1 to
	// 16 for integers that toImage returns in the types of image/color.
	colorBits, alphaBits, blackBits uint32
	// deep reports whether the image has 16 bits per sample, because a
	// channel has more than 8, rather than 8. A CMYK image, which
	// image.CMYK holds in 8 bits, never has.
	deep bool
	// float reports whether the image is returned as a *FloatImage,
	// because its colour or alpha samples are floating-point numbers or
	// integers of more than 16 bits, which only DecodeHDR returns.
	float bool
}

// layoutOf returns the layout of the image of headers h, and an
// UnsupportedError for an image whose samples the package does not
// return or that has more samples than jxl.Decode counts. Unless hdr is
// set, for DecodeHDR, the samples that only DecodeHDR returns are
// unsupported too: the PQ and HLG transfer functions, floating-point
// samples and integers of more than 16 bits. Unless anim is set, for
// DecodeAll and DecodeAllConfig, an animation is unsupported, and
// otherwise one of a loop count that an int cannot hold.
//
// A CMYK image is one of a CMYK ICC profile, as cmykProfile recognises
// it, and a black extra channel, which libjxl's ColorSpace::kRGB in
// lib/jxl/cms/color_encoding_cms.h takes to go together: its colour
// channels are C, M and Y and the first black channel K. It is
// unsupported with an alpha channel, which image.CMYK does not hold, and
// with floating-point samples or integers of more than 16 bits, which
// DecodeHDR does not return for it either; so are a CMYK profile without
// a black channel, which libjxl's decoder rejects too
// (PassesDecoderState::PreparePipeline in lib/jxl/dec_cache.cc), or of a
// greyscale image, and a black channel without a CMYK profile.
func layoutOf(h *jxl.Headers, hdr, anim bool) (layout, error) {
	md := &h.Metadata
	c := &md.Color
	l := layout{
		width:       int(h.Size.Width),
		height:      int(h.Size.Height),
		orientation: md.Orientation,
		alpha:       -1,
		black:       -1,
		colorBits:   md.BitDepth.BitsPerSample,
	}
	cmyk := c.WantICC && cmykProfile(h.ICC)
	switch c.ColorSpace {
	case jxl.RGB:
		l.numColor = 3
	case jxl.Gray:
		l.numColor = 1
	default:
		return l, UnsupportedError("colour space other than RGB and greyscale")
	}
	switch {
	case md.Animation != nil && !anim:
		return l, UnsupportedError("animation")
	case md.Animation != nil && uint64(md.Animation.NumLoops) > math.MaxInt:
		return l, UnsupportedError(fmt.Sprintf("loop count %d, more than an int holds", md.Animation.NumLoops))
	case !hdr && !c.WantICC && !c.HaveGamma && (c.TransferFunction == jxl.PQ || c.TransferFunction == jxl.HLG):
		return l, UnsupportedError("PQ or HLG transfer function")
	}
	if err := l.checkBitDepth(md.BitDepth, "colour", hdr && !cmyk); err != nil {
		return l, err
	}
	for i, e := range md.ExtraChannels {
		switch e.Type {
		case jxl.Alpha:
			if l.alpha >= 0 {
				continue
			}
			if err := l.checkBitDepth(e.BitDepth, "alpha", hdr); err != nil {
				return l, err
			}
			l.alpha = l.numColor + i
			l.associated = e.AlphaAssociated
			l.alphaBits = e.BitDepth.BitsPerSample
		case jxl.Black:
			if !cmyk {
				return l, UnsupportedError("black channel without a CMYK ICC profile")
			}
			if l.black >= 0 {
				continue
			}
			if err := l.checkBitDepth(e.BitDepth, "black", false); err != nil {
				return l, err
			}
			l.black = l.numColor + i
			l.blackBits = e.BitDepth.BitsPerSample
		}
	}
	switch {
	case !cmyk:
	case l.numColor == 1:
		return l, UnsupportedError("CMYK ICC profile of a greyscale image")
	case l.black < 0:
		return l, UnsupportedError("CMYK image without a black channel")
	case l.alpha >= 0:
		return l, UnsupportedError("CMYK image with an alpha channel")
	}
	if err := jxl.CheckXYBOutput(h); err != nil {
		return l, convertError(err)
	}
	if err := jxl.CheckImageSize(h); err != nil {
		return l, convertError(err)
	}
	l.deep = l.black < 0 && (l.colorBits > 8 || l.alphaBits > 8)
	// A FloatImage holds 4 samples of 4 bytes for each pixel, which an
	// int counts where CheckImageSize counts 3 samples of the image.
	if l.float && uint64(l.width)*uint64(l.height) > math.MaxInt/16 {
		return l, UnsupportedError("image too large for the address space")
	}
	return l, nil
}

// cmykProfile reports whether icc is an ICC profile of CMYK data: whether
// it holds a whole header, of 128 bytes, whose bytes 16 to 19, the colour
// space of the data, are 'CMYK'. libjxl takes such a profile to be CMYK
// (JxlCmsSetFieldsFromICC in lib/jxl/cms/jxl_cms.cc, which rejects a
// profile shorter than its header), and the header that it predicts
// holds the colour space there (kIccInitialHeaderPrediction in
// lib/jxl/icc_codec_common.cc). The rest of the profile is not read:
// libjxl's decoder returns the channels without reading it.
func cmykProfile(icc []byte) bool {
	return len(icc) >= 128 && string(icc[16:20]) == "CMYK"
}

// checkBitDepth sets l.float for samples of bit depth d that are not
// integers of 1 to 16 bits, and returns an UnsupportedError for them
// unless hdr is set.
func (l *layout) checkBitDepth(d jxl.BitDepth, what string, hdr bool) error {
	switch {
	case !d.FloatingPoint && d.BitsPerSample <= 16:
		return nil
	case hdr:
		l.float = true
		return nil
	case d.FloatingPoint:
		return UnsupportedError("floating-point " + what + " samples")
	}
	return UnsupportedError(fmt.Sprintf("%s samples of %d bits", what, d.BitsPerSample))
}

// config returns the colour model and the size of the image that
// toImage returns.
func (l *layout) config() image.Config {
	w, h := l.orientedSize()
	return image.Config{ColorModel: l.colorModel(), Width: w, Height: h}
}

// orientedSize returns the size of the image once the orientation has
// turned it: that of the image, or its transpose for orientations 5 to
// 8, which turn it by a quarter.
func (l *layout) orientedSize() (int, int) {
	if l.orientation >= 5 {
		return l.height, l.width
	}
	return l.width, l.height
}

// colorModel returns the colour model of the image that toImage returns.
func (l *layout) colorModel() color.Model {
	switch {
	case l.float && l.alpha >= 0 && l.associated:
		return color.RGBA64Model
	case l.float:
		return color.NRGBA64Model
	case l.black >= 0:
		return color.CMYKModel
	case l.numColor == 1 && l.alpha < 0 && l.deep:
		return color.Gray16Model
	case l.numColor == 1 && l.alpha < 0:
		return color.GrayModel
	case (l.alpha < 0 || l.associated) && l.deep:
		return color.RGBA64Model
	case l.alpha < 0 || l.associated:
		return color.RGBAModel
	case l.deep:
		return color.NRGBA64Model
	}
	return color.NRGBAModel
}

// toImage returns the samples of m, which file.decode decoded from an
// image of this layout, as an image.Image of the colour model of the
// layout, turned by its orientation.
func (l *layout) toImage(m *jxl.Image) image.Image {
	if l.float {
		return l.toFloatImage(m)
	}
	if l.black >= 0 {
		return l.toCMYK(m)
	}
	w, h := l.orientedSize()
	r := image.Rect(0, 0, w, h)
	gray := m.Channels[0].Int
	var red, green, blue, alpha []uint16
	if l.numColor == 3 {
		red, green, blue = gray, m.Channels[1].Int, m.Channels[2].Int
	}
	if l.alpha >= 0 {
		alpha = m.Channels[l.alpha].Int
	}
	cs := newScale(l.colorBits, l.deep)
	as := newScale(l.alphaBits, l.deep)

	var out image.Image
	var pix []uint8
	var bpp int
	switch l.colorModel() {
	case color.GrayModel:
		g := image.NewGray(r)
		out, pix, bpp = g, g.Pix, 1
	case color.Gray16Model:
		g := image.NewGray16(r)
		out, pix, bpp = g, g.Pix, 2
	case color.RGBAModel:
		g := image.NewRGBA(r)
		out, pix, bpp = g, g.Pix, 4
	case color.RGBA64Model:
		g := image.NewRGBA64(r)
		out, pix, bpp = g, g.Pix, 8
	case color.NRGBAModel:
		g := image.NewNRGBA(r)
		out, pix, bpp = g, g.Pix, 4
	default:
		g := image.NewNRGBA64(r)
		out, pix, bpp = g, g.Pix, 8
	}

	i := 0
	for y := range h {
		for x := range w {
			sx, sy := orientSource(x, y, l.width, l.height, l.orientation)
			j := sy*l.width + sx
			p := pix[i : i+bpp : i+bpp]
			i += bpp
			if l.numColor == 1 && l.alpha < 0 {
				put(p, 0, cs.of(gray[j]), l.deep)
				continue
			}
			a := as.max
			if alpha != nil {
				a = as.of(alpha[j])
			}
			var rv, gv, bv uint32
			if l.numColor == 1 {
				rv = cs.of(gray[j])
				gv, bv = rv, rv
			} else {
				rv, gv, bv = cs.of(red[j]), cs.of(green[j]), cs.of(blue[j])
			}
			if l.associated {
				// Colour premultiplied by alpha is at most the alpha, which
				// lossy coding and scaling to another bit depth may break.
				rv, gv, bv = min(rv, a), min(gv, a), min(bv, a)
			}
			n := bpp / 4
			put(p, 0, rv, l.deep)
			put(p, n, gv, l.deep)
			put(p, 2*n, bv, l.deep)
			put(p, 3*n, a, l.deep)
		}
	}
	return out
}

// toCMYK returns the samples of m, which jxl.Decode decoded from a CMYK
// image of this layout, as an *image.CMYK turned by the orientation of the
// layout: C, M and Y from the colour channels and K from the black
// channel, each scaled to 8 bits and inverted, since JPEG XL codes the
// most ink as 0 and no ink as the largest sample (the CMYK data of
// libjxl's lib/include/jxl/cms_interface.h) where image.CMYK holds the
// most ink as 255.
func (l *layout) toCMYK(m *jxl.Image) *image.CMYK {
	w, h := l.orientedSize()
	out := image.NewCMYK(image.Rect(0, 0, w, h))
	ink := [4][]uint16{m.Channels[0].Int, m.Channels[1].Int, m.Channels[2].Int, m.Channels[l.black].Int}
	scales := [4]scale{newScale(l.colorBits, false), newScale(l.colorBits, false), newScale(l.colorBits, false), newScale(l.blackBits, false)}
	i := 0
	for y := range h {
		for x := range w {
			sx, sy := orientSource(x, y, l.width, l.height, l.orientation)
			j := sy*l.width + sx
			p := out.Pix[i : i+4 : i+4]
			i += 4
			for c := range p {
				p[c] = uint8(0xff - scales[c].of(ink[c][j]))
			}
		}
	}
	return out
}

// toFloatImage returns the samples of m, which jxl.DecodeFloat decoded
// from an image of this layout, every channel in floating point, as a
// *FloatImage turned by the orientation of the layout.
func (l *layout) toFloatImage(m *jxl.Image) *FloatImage {
	w, h := l.orientedSize()
	out := NewFloatImage(image.Rect(0, 0, w, h))
	out.Premultiplied = l.alpha >= 0 && l.associated
	var ch [4][]float32
	for c := range l.numColor {
		ch[c] = m.Channels[c].Float
	}
	if l.alpha >= 0 {
		ch[3] = m.Channels[l.alpha].Float
	}
	i := 0
	for y := range h {
		for x := range w {
			sx, sy := orientSource(x, y, l.width, l.height, l.orientation)
			j := sy*l.width + sx
			p := out.Pix[i : i+4 : i+4]
			i += 4
			p[0] = ch[0][j]
			if l.numColor == 3 {
				p[1], p[2] = ch[1][j], ch[2][j]
			} else {
				p[1], p[2] = p[0], p[0]
			}
			p[3] = 1
			if ch[3] != nil {
				p[3] = ch[3][j]
			}
		}
	}
	return out
}

// put stores v at byte i of p, in one byte, or in two big-endian bytes,
// as the standard library's 16-bit image types hold their samples, when
// deep is set.
func put(p []uint8, i int, v uint32, deep bool) {
	if deep {
		p[i], p[i+1] = uint8(v>>8), uint8(v)
		return
	}
	p[i] = uint8(v)
}

// A scale converts integer samples of a bit depth to 8 or 16 bits.
type scale struct {
	// in is the largest sample of the bit depth, and max that of the
	// output, 255 or 65535.
	in, max uint32
}

// newScale returns the scale from samples of bits bits, 0 for a channel
// that the image does not have, to 16 bits if deep is set and to 8
// otherwise.
func newScale(bits uint32, deep bool) scale {
	s := scale{in: 1<<bits - 1, max: 0xff}
	if deep {
		s.max = 0xffff
	}
	return s
}

// of returns sample v, from 0 to s.in, scaled to the output, rounded to
// the nearest, as v / s.in · s.max. Samples of the bit depth of the
// output are returned as they are.
func (s scale) of(v uint16) uint32 {
	if s.in == s.max {
		return uint32(v)
	}
	return uint32((uint64(v)*uint64(s.max)*2 + uint64(s.in)) / (2 * uint64(s.in)))
}

// DecodeGainMap reads a still JPEG XL image and the gain map of its
// 'jhgm' box, as JxlGainMapReadBundle in libjxl's lib/extras/gain_map.cc
// reads that bundle. The primary image is the base image, which Decode
// returns and which a decoder that does not know the box shows. The box
// holds a version byte, ISO 21496-1 gain map metadata, a colour-encoding
// bundle, a compressed ICC profile and a naked codestream, the gain map
// image. A 'brob' box whose inner type is 'jhgm' is the same bundle,
// compressed (Sneyers et al. 2025, Section 2.4.2).
//
// With no 'jhgm' box, DecodeGainMap returns the base image, a nil gain
// map and a nil error. A gain map that cannot be used does the same, and
// GainMapError says why, so a caller still shows the base image:
//
//   - a version other than 0, an UnsupportedError;
//   - a length, or a colour encoding or ICC profile, that the bytes of
//     the bundle do not hold, a FormatError;
//   - metadata whose base rendition is the HDR one, or whose alternate
//     headroom is not greater than the base one, an UnsupportedError;
//   - a second 'jhgm' box, a FormatError;
//   - a colour encoding that Color.Space cannot convert, when the
//     metadata does not say to use the colour space of the base image,
//     an UnsupportedError;
//   - a gain map codestream that the still-image decoder does not
//     support, that decoder's error, or one larger than the base image
//     or of another aspect ratio.
//
// Anything that keeps the primary image from being read is returned as
// Decode returns it. An animation, or a still image of several frames,
// is an UnsupportedError from DecodeGainMap, before a gain map is
// decoded: the package does not apply a gain map to video or to an image
// sequence. Decode, DecodeConfig, DecodeHDR, DecodeHDRConfig, DecodeAll,
// DecodeAllConfig and image.Decode ignore the box and return the primary
// image.
//
// The fractions of the metadata are converted as internal/gainmap
// converts ISO 21496-1 metadata, as libultrahdr converts them. The text
// of that specification is not used here; CONTRIBUTING.md lists the
// sources. The gain map image is greyscale or RGB, without an extra
// channel, and its samples are the gain map rather than a
// colour-managed photograph.
func DecodeGainMap(r io.Reader) (*GainMapImage, error) {
	return decodeGainMap(r)
}
