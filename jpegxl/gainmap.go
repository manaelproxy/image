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
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"strings"

	"manael.org/x/image/internal/brotli"
	"manael.org/x/image/internal/gainmap"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/internal/jxlcontainer"
)

// typeJHGM is the box that holds a gain map bundle, the 'jhgm' box that
// JxlGainMapReadBundle in libjxl's lib/extras/gain_map.cc reads. The
// container returns it among the boxes it does not know.
var typeJHGM = jxlcontainer.BoxType{'j', 'h', 'g', 'm'}

// jhgmOverhead is what a decompressed 'jhgm' bundle may hold besides 16
// bytes for each pixel of the base image: the ICC profile, at the 16 MiB
// bound of the other metadata, and 64 KiB for the metadata, the colour
// encoding and the start of the codestream.
const jhgmOverhead = maxMetadataSize + 64<<10

// decodeGainMap is DecodeGainMap.
func decodeGainMap(r io.Reader) (*GainMapImage, error) {
	f, err := read(r, true, false, false)
	if err != nil {
		return nil, err
	}
	// An animation is already an UnsupportedError from read. A still
	// image of several frames is one too, before any pixel is decoded
	// and before the gain map is read: the package does not apply a
	// gain map to an image sequence.
	n, basePixels, err := codestreamFrames(f.codestream, f.h, f.level)
	if err != nil {
		return nil, err
	}
	if n > 1 {
		return nil, UnsupportedError("still image of several frames")
	}
	base, err := f.decode()
	if err != nil {
		return nil, err
	}
	exif, xmp, err := metadata(f.boxes)
	if err != nil {
		return nil, err
	}
	g := &GainMapImage{Base: base, Color: colorOf(f.h), Exif: exif, XMP: xmp}
	payloads, compressed := jhgmPayloads(f.boxes)
	switch len(payloads) {
	case 0:
		return g, nil
	case 1:
	default:
		return g.fail(FormatError("more than one 'jhgm' box"))
	}
	bundle := payloads[0]
	if compressed[0] {
		px, err := imagePixels(base)
		if err != nil {
			return g.fail(err)
		}
		limit, err := jhgmLimit(px)
		if err != nil {
			return g.fail(err)
		}
		bundle, err = decompressJHGM(bundle, limit)
		if err != nil {
			return g.fail(err)
		}
	}
	parsed, err := parseGainMapBundle(bundle)
	if err != nil {
		return g.fail(err)
	}
	alt, icc, err := alternateColor(parsed, g.Color)
	if err != nil {
		return g.fail(err)
	}
	gm, err := decodeGainMapImage(parsed.codestream, base, basePixels)
	if err != nil {
		return g.fail(err)
	}
	g.GainMap = gm
	g.Metadata = parsed.metadata
	g.Alternate = alt
	g.AlternateICC = icc
	return g, nil
}

// fail returns g with err in GainMapError and no gain map.
func (g *GainMapImage) fail(err error) (*GainMapImage, error) {
	g.GainMapError = err
	return g, nil
}

// jhgmPayloads returns the payload of each 'jhgm' box, and of each
// 'brob' box whose inner type is 'jhgm', and whether that payload is
// still a Brotli stream. The container rejects a 'brob' box of a 'brob'
// box, so a compressed bundle is not compressed again.
func jhgmPayloads(boxes []jxlcontainer.Box) (payloads [][]byte, compressed []bool) {
	for _, b := range boxes {
		switch {
		case b.Type == typeJHGM:
			payloads = append(payloads, b.Data)
			compressed = append(compressed, false)
		case b.Type == jxlcontainer.TypeBrotli && len(b.Data) >= 4 && jxlcontainer.BoxType(b.Data[:4]) == typeJHGM:
			payloads = append(payloads, b.Data[4:])
			compressed = append(compressed, true)
		}
	}
	return payloads, compressed
}

// jhgmLimit is the most bytes a 'brob' box of a 'jhgm' box may
// decompress to for a base image of pixels pixels: jhgmOverhead plus 16
// bytes per pixel. It returns an UnsupportedError when that does not fit
// in an int, which is where an int is 32 bits and the image is large.
func jhgmLimit(pixels int) (int, error) {
	if pixels < 0 || pixels > (math.MaxInt-jhgmOverhead)/16 {
		return 0, UnsupportedError("gain map bundle too large for the address space")
	}
	return jhgmOverhead + pixels*16, nil
}

// decompressJHGM returns the bundle that stream, the Brotli payload of a
// 'brob' box of type 'jhgm', decompresses to, of at most limit bytes. A
// stream that ends early lies within its box, and so is malformed.
func decompressJHGM(stream []byte, limit int) ([]byte, error) {
	data, err := brotli.Decode(stream, limit)
	if err == nil {
		return data, nil
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, FormatError("Brotli stream of a 'jhgm' box cut short")
	}
	return nil, gainMapError(err)
}

// gainBundle is one 'jhgm' bundle after its lengths have been checked.
type gainBundle struct {
	metadata   *GainMapMetadata
	encoding   []byte
	icc        []byte
	codestream []byte
}

// parseGainMapBundle reads a bundle as JxlGainMapReadBundle reads it:
// a version byte, which must be 0; a big-endian uint16 length and that
// many bytes of metadata; a uint8 length and that many bytes of colour
// encoding, absent when the length is 0; a big-endian uint32 length and
// that many bytes of compressed ICC, absent when the length is 0; and
// the remaining bytes, a naked codestream. Each length is checked
// against the bytes left before any of it is kept.
func parseGainMapBundle(b []byte) (*gainBundle, error) {
	if len(b) < 1 {
		return nil, FormatError("gain map bundle has no version")
	}
	if b[0] != 0 {
		return nil, UnsupportedError(fmt.Sprintf("gain map bundle of version %d", b[0]))
	}
	b = b[1:]
	meta, b, err := takeCounted(b, 2, "metadata")
	if err != nil {
		return nil, err
	}
	md, err := parseGainMapMetadata(meta)
	if err != nil {
		return nil, err
	}
	enc, b, err := takeCounted(b, 1, "colour encoding")
	if err != nil {
		return nil, err
	}
	icc, b, err := takeCounted(b, 4, "ICC profile")
	if err != nil {
		return nil, err
	}
	return &gainBundle{metadata: md, encoding: enc, icc: icc, codestream: b}, nil
}

// takeCounted reads a big-endian length of width bytes and that many
// bytes after it. A length the bytes do not hold is a FormatError, and
// nothing is kept from it.
func takeCounted(b []byte, width int, what string) (payload, rest []byte, err error) {
	if len(b) < width {
		return nil, nil, FormatError("gain map bundle too short for the " + what + " length")
	}
	var n uint64
	switch width {
	case 1:
		n = uint64(b[0])
	case 2:
		n = uint64(binary.BigEndian.Uint16(b))
	default:
		n = uint64(binary.BigEndian.Uint32(b))
	}
	b = b[width:]
	if n > uint64(len(b)) {
		return nil, nil, FormatError("gain map bundle " + what + " longer than the bundle")
	}
	return b[:n], b[n:], nil
}

// parseGainMapMetadata reads the metadata of a bundle. A minimum version
// other than 0, the backward direction, or an alternate headroom that is
// not greater than the base one is an UnsupportedError. Bytes after the
// values of writer version 0 are a FormatError, as libultrahdr rejects
// them.
func parseGainMapMetadata(b []byte) (*GainMapMetadata, error) {
	iso, n, err := gainmap.ParseISO(b)
	if err != nil {
		return nil, headroomError(err)
	}
	_, writer, err := gainmap.ISOVersion(b)
	if err != nil {
		return nil, gainMapError(err)
	}
	if writer == 0 && n != len(b) {
		return nil, FormatError("bytes after the gain map metadata of writer version 0")
	}
	return metadataFrom(iso.Metadata, iso.UseBaseColorSpace), nil
}

// headroomError returns err, and an UnsupportedError when it is the
// report that the alternate headroom is not greater than the base one.
// ParseISO reports that as a FormatError; a JPEG XL gain map does not
// use either rendition then.
func headroomError(err error) error {
	var ge gainmap.FormatError
	if errors.As(err, &ge) && strings.Contains(string(ge), "HDRCapacityMax") && strings.Contains(string(ge), "not greater") {
		return UnsupportedError("gain map metadata whose alternate headroom is not greater than the base headroom")
	}
	return gainMapError(err)
}

// metadataFrom returns md as GainMapMetadata, with useBase as
// UseBaseColorSpace.
func metadataFrom(md gainmap.Metadata, useBase bool) *GainMapMetadata {
	return &GainMapMetadata{
		GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
		OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
		HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
		UseBaseColorSpace: useBase,
	}
}

// internal returns md as internal/gainmap takes it.
func (md *GainMapMetadata) internal() *gainmap.Metadata {
	return &gainmap.Metadata{
		GainMapMin: md.GainMapMin, GainMapMax: md.GainMapMax, Gamma: md.Gamma,
		OffsetSDR: md.OffsetSDR, OffsetHDR: md.OffsetHDR,
		HDRCapacityMin: md.HDRCapacityMin, HDRCapacityMax: md.HDRCapacityMax,
	}
}

// alternateColor returns the colour encoding of the alternate rendition
// and its decompressed ICC profile. The encoding and the profile are
// read whenever the bundle holds them. When the metadata says to use the
// colour space of the base image, the encoding is base and need not be
// one Color.Space converts. Otherwise the bundle must hold an encoding
// that Color.Space converts, or the error is an UnsupportedError.
func alternateColor(b *gainBundle, base Color) (Color, []byte, error) {
	var enc *jxl.ColorEncoding
	if len(b.encoding) > 0 {
		e, err := jxl.ReadColorEncoding(b.encoding)
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return Color{}, nil, FormatError("colour encoding of the gain map bundle is truncated")
			}
			return Color{}, nil, gainMapError(err)
		}
		enc = &e
	}
	var profile []byte
	if len(b.icc) > 0 {
		if len(b.icc) > maxMetadataSize {
			return Color{}, nil, UnsupportedError(fmt.Sprintf("alternate ICC profile of %d bytes, more than 16 MiB", len(b.icc)))
		}
		p, err := jxl.ReadICCProfile(b.icc, uint64(maxMetadataSize))
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return Color{}, nil, FormatError("alternate ICC profile of the gain map bundle is truncated")
			}
			return Color{}, nil, gainMapError(err)
		}
		profile = p
	}
	if b.metadata.UseBaseColorSpace {
		return base, profile, nil
	}
	if enc == nil {
		return Color{}, nil, FormatError("gain map bundle has no colour encoding for the alternate rendition")
	}
	alt := colorFromEncoding(*enc)
	if enc.WantICC && len(profile) != 0 {
		alt.ICCProfile = profile
	}
	if _, _, err := alt.Space(); err != nil {
		return Color{}, nil, err
	}
	return alt, profile, nil
}

// colorFromEncoding returns the colour encoding of a bundle as Color
// holds that of an image header. A bundle does not carry tone mapping.
func colorFromEncoding(e jxl.ColorEncoding) Color {
	c := Color{ColorSpace: ColorSpace(e.ColorSpace)}
	if e.WantICC {
		return c
	}
	c.WhitePoint = WhitePoint(e.WhitePoint)
	if e.WhitePoint == jxl.CustomWhitePoint {
		c.White = Chromaticity(e.White)
	}
	if e.ColorSpace != jxl.Gray && e.ColorSpace != jxl.XYB {
		c.ColorPrimaries = ColorPrimaries(e.Primaries)
		if e.Primaries == jxl.CustomPrimaries {
			c.Red, c.Green, c.Blue = Chromaticity(e.Red), Chromaticity(e.Green), Chromaticity(e.Blue)
		}
	}
	if e.HaveGamma {
		c.Gamma = e.Gamma
	} else {
		c.TransferFunction = TransferFunction(e.TransferFunction)
	}
	c.RenderingIntent = RenderingIntent(e.RenderingIntent)
	return c
}

// codestreamFrames counts the frames of codestream that are neither the
// preview frame nor an LF frame, and the pixels that Decode would decode,
// as FrameScan counts them. The scan ends when Next reports that the
// frame is the last one Decode reads. A preview frame and an LF frame
// are not that frame even when their header says they are the last, so
// the frames after them are still read. A frame that does not advance is
// a FormatError, so a codestream cannot make the scan loop.
func codestreamFrames(cs []byte, h *jxl.Headers, level int) (int, uint64, error) {
	scan := jxl.NewFrameScan(h)
	off := h.Len
	content := 0
	for {
		fr, err := jxl.ParseFrame(cs, off, h, level)
		if err != nil {
			return 0, 0, convertError(err)
		}
		done, err := scan.Next(fr)
		if err != nil {
			return 0, 0, convertError(err)
		}
		if !fr.Preview && fr.Header.Type != jxl.LFFrame {
			content++
		}
		if done {
			return content, scan.FramePixels(), nil
		}
		if fr.End <= off || fr.End > len(cs) {
			return 0, 0, FormatError("frame that does not advance")
		}
		off = fr.End
	}
}

// decodeGainMapImage decodes the naked codestream of a gain map with the
// still-image decoder, after checking that it is greyscale or RGB, no
// larger than base and of the same aspect ratio, and that its pixels and
// those of the base together fit in an int. The level of a naked
// codestream is 5.
func decodeGainMapImage(cs []byte, base image.Image, basePixels uint64) (image.Image, error) {
	if len(cs) == 0 {
		return nil, FormatError("gain map bundle has no codestream")
	}
	const level = 5
	h, err := parseHeaders(cs, level)
	if err != nil {
		return nil, gainMapStreamError(err)
	}
	if len(h.Metadata.ExtraChannels) != 0 {
		return nil, UnsupportedError("gain map image with an extra channel")
	}
	l, err := layoutOf(h, false, false)
	if err != nil {
		return nil, err
	}
	gw, gh := l.orientedSize()
	b := base.Bounds()
	if err := gainmap.CheckDimensions(b.Dx(), b.Dy(), gw, gh); err != nil {
		return nil, gainMapError(err)
	}
	_, pixels, err := codestreamFrames(cs, h, level)
	if err != nil {
		return nil, gainMapStreamError(err)
	}
	if !pixelsFit(basePixels, pixels) {
		return nil, UnsupportedError("frames too large for the address space")
	}
	img, err := (&file{codestream: cs, level: level, h: h, layout: l}).decode()
	if err != nil {
		return nil, gainMapStreamError(err)
	}
	return img, nil
}

// gainMapStreamError returns err as a FormatError when the codestream
// ends early, which means the bundle does not hold the image it
// describes, and as gainMapError otherwise.
func gainMapStreamError(err error) error {
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return FormatError("gain map codestream is truncated")
	}
	return gainMapError(err)
}

// pixelsFit reports whether a and b, the pixels of two codestreams, each
// fit in an int and so does their sum.
func pixelsFit(a, b uint64) bool {
	return a <= uint64(math.MaxInt) && b <= uint64(math.MaxInt)-a
}

// imagePixels returns the pixels of m, or an UnsupportedError when the
// product does not fit in an int.
func imagePixels(m image.Image) (int, error) {
	b := m.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return 0, nil
	}
	if w > math.MaxInt/h {
		return 0, UnsupportedError("frames too large for the address space")
	}
	return w * h, nil
}

// HDR reconstructs the rendition of m for a display whose max display
// boost, the ratio of its HDR white point to its SDR white point, is
// maxDisplayBoost, as ultrahdr.Image.HDR and avif.GainMapImage.HDR do:
// Ultra HDR v1.1, "Use the gain map to create the adapted HDR rendition".
// The gain map is applied in full on a display whose boost reaches
// 2^HDRCapacityMax, not at all at or below 2^HDRCapacityMin, which shows
// the base image, and in proportion to log2(maxDisplayBoost) in between.
// maxDisplayBoost is at least 1, and math.Inf(1) gives the alternate
// rendition in full.
//
// The base image is converted to linear light as HDRImage.Linear converts
// it, with ReferenceWhite and DefaultHLGPeak, so that an ICC profile, or
// colour primaries or transfer characteristics that Color.Space does not
// convert, return its UnsupportedError. The gain map is sampled at each
// pixel of the base image with bilinear interpolation and applied in the
// colour space of the base image, or, when Metadata.UseBaseColorSpace is
// false, in that of the alternate rendition, to which the base image is
// converted first. The result has the primaries of the colour space the
// gain map is applied in, and is not clipped or tone-mapped.
//
// HDR returns ErrNoGainMap when m has no gain map. It allocates two
// linear images of 12 bytes per pixel of the base image, and up to 12
// bytes per pixel of the gain map, and does a fixed amount of work for
// each pixel.
func (m *GainMapImage) HDR(maxDisplayBoost float64) (*LinearImage, error) {
	if m == nil || m.GainMap == nil || m.Metadata == nil {
		return nil, ErrNoGainMap
	}
	var alt Primaries
	if !m.Metadata.UseBaseColorSpace {
		p, _, err := m.Alternate.Space()
		if err != nil {
			return nil, err
		}
		alt = p
	}
	base, err := (&HDRImage{Pixels: m.Base, Color: m.Color}).Linear(ReferenceWhite, DefaultHLGPeak)
	if err != nil {
		return nil, err
	}
	if alt != 0 && alt != base.Primaries {
		if err := base.ConvertPrimaries(alt); err != nil {
			return nil, err
		}
	}
	out, err := gainmap.Apply(base.internal(), m.GainMap, m.Metadata.internal(), maxDisplayBoost)
	if err != nil {
		return nil, gainMapError(err)
	}
	return &LinearImage{Pix: out.Pix, Stride: out.Stride, Rect: out.Rect, Primaries: base.Primaries}, nil
}

// gainMapError returns err as an error of this package when it is a
// FormatError or an UnsupportedError of internal/gainmap, internal/jxl
// or internal/brotli, and as publicError returns it otherwise.
func gainMapError(err error) error {
	if err == nil {
		return nil
	}
	var (
		gf gainmap.FormatError
		gu gainmap.UnsupportedError
		jf jxl.FormatError
		ju jxl.UnsupportedError
		bf brotli.FormatError
		bu brotli.UnsupportedError
	)
	switch {
	case errors.As(err, &gf):
		return FormatError(gf)
	case errors.As(err, &gu):
		return UnsupportedError(gu)
	case errors.As(err, &jf):
		return FormatError(jf)
	case errors.As(err, &ju):
		return UnsupportedError(ju)
	case errors.As(err, &bf):
		return FormatError(bf)
	case errors.As(err, &bu):
		return UnsupportedError(bu)
	}
	return publicError(err)
}
