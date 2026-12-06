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
	return pixelsOf(b.Dx(), b.Dy())
}

// pixelsOf returns the pixels of a w × h image, or an UnsupportedError
// when the product does not fit in an int. A non-positive side is no
// pixels, which the caller rejects as an empty image.
func pixelsOf(w, h int) (int, error) {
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

// encodeGainMap is EncodeGainMap. It checks m and o before anything is
// written, codes the gain map with the lossless still-image encoder and
// the base image as Encode codes it, and returns that codestream, its
// level and the boxes, the 'jhgm' box among them.
func encodeGainMap(m *GainMapImage, o *Options) (cs []byte, level int, boxes []jxlcontainer.Box, err error) {
	if m == nil {
		return nil, 0, nil, FormatError("nil image")
	}
	if err := checkStillImage(m.Base); err != nil {
		return nil, 0, nil, err
	}
	if o != nil && (len(o.ICCProfile) != 0 || len(o.Exif) != 0 || len(o.XMP) != 0) {
		return nil, 0, nil, FormatError("Options with an ICC profile, Exif or XMP, which EncodeGainMap takes from the GainMapImage")
	}
	if _, tf, err := m.Color.Space(); err != nil || tf != TransferSRGB {
		return nil, 0, nil, UnsupportedError("transfer function of the base image is not sRGB")
	}
	lossless := o != nil && o.Lossless
	p, _, _ := m.Color.Space()
	if !lossless && p != BT709 {
		return nil, 0, nil, UnsupportedError("lossy coding of a base image that is not in BT.709 primaries, which converts the colour to XYB as sRGB")
	}
	if m.Color.ToneMapping != (ToneMapping{}) && m.Color.ToneMapping != (ToneMapping{IntensityTarget: 255}) {
		return nil, 0, nil, UnsupportedError("tone mapping of the base image, which Encode writes as an intensity target of 255")
	}
	boxes, err = (&Options{Exif: m.Exif, XMP: m.XMP}).boxes()
	if err != nil {
		return nil, 0, nil, err
	}
	if m.GainMap != nil || m.Metadata != nil {
		bundle, err := gainMapBundleOf(m)
		if err != nil {
			return nil, 0, nil, err
		}
		boxes = append(boxes, jxlcontainer.Box{Type: typeJHGM, Data: bundle})
	}
	cs, level, err = encodeBaseCodestream(m.Base, m.Color, o)
	if err != nil {
		return nil, 0, nil, err
	}
	return cs, level, boxes, nil
}

// checkStillImage checks m as Encode checks an image, before anything is
// written.
func checkStillImage(m image.Image) error {
	if m == nil {
		return FormatError("nil image")
	}
	b := m.Bounds()
	if b.Empty() {
		return FormatError("image of no pixels")
	}
	if wd, ht := uint64(b.Dx()), uint64(b.Dy()); wd > maxDimension || ht > maxDimension || wd*ht > maxPixels {
		return UnsupportedError(fmt.Sprintf("image size %dx%d beyond the size that level 5 allows", wd, ht))
	}
	return nil
}

// gainMapBundleOf checks the gain map of m and returns the 'jhgm' bundle
// JxlGainMapWriteBundle writes: version 0, the metadata, the colour
// encoding of Alternate when the header writer can write it, the
// compressed AlternateICC, and a naked codestream of the gain map.
func gainMapBundleOf(m *GainMapImage) ([]byte, error) {
	switch {
	case m.GainMap == nil:
		return nil, FormatError("gain map metadata without a gain map")
	case m.Metadata == nil:
		return nil, FormatError("gain map without metadata")
	}
	bb, gb := m.Base.Bounds(), m.GainMap.Bounds()
	if gb.Empty() {
		return nil, FormatError("empty gain map")
	}
	if err := gainmap.CheckDimensions(bb.Dx(), bb.Dy(), gb.Dx(), gb.Dy()); err != nil {
		return nil, gainMapError(err)
	}
	md := m.Metadata.internal()
	if err := headroomError(md.Validate()); err != nil {
		return nil, err
	}
	iso, err := gainmap.ToISO(md)
	if err != nil {
		return nil, gainMapError(err)
	}
	// Rounding to fractions must not make the alternate headroom no
	// longer greater than the base one, or break another constraint.
	rounded := iso.Metadata()
	if err := headroomError(rounded.Validate()); err != nil {
		return nil, err
	}
	if gainMapHasAlpha(m.GainMap) {
		return nil, UnsupportedError("gain map with an alpha channel, which a gain map image has none")
	}
	bp, err := pixelsOf(bb.Dx(), bb.Dy())
	if err != nil {
		return nil, err
	}
	gp, err := pixelsOf(gb.Dx(), gb.Dy())
	if err != nil {
		return nil, err
	}
	if !pixelsFit(uint64(bp), uint64(gp)) {
		return nil, UnsupportedError("frames too large for the address space")
	}
	if len(m.AlternateICC) > maxMetadataSize {
		return nil, UnsupportedError(fmt.Sprintf("alternate ICC profile of %d bytes, more than 16 MiB", len(m.AlternateICC)))
	}
	enc, err := alternateEncoding(m)
	if err != nil {
		return nil, err
	}
	var icc []byte
	if len(m.AlternateICC) != 0 {
		icc, err = jxl.EncodeICC(m.AlternateICC)
		if err != nil {
			return nil, UnsupportedError("alternate ICC profile that cannot be compressed")
		}
	}
	// The gain map is a naked codestream, which DecodeGainMap reads at
	// level 5. The lossless still-image encoder codes it, so its samples
	// come back exactly, and a codestream that level does not hold is
	// rejected before the file is written.
	gm, _, err := jxl.EncodeImageCodestream(m.GainMap, nil, nil)
	if err != nil {
		return nil, convertError(err)
	}
	h, err := parseHeaders(gm, 5)
	if err != nil {
		return nil, UnsupportedError("gain map image that a naked codestream of level 5 does not hold")
	}
	if len(h.Metadata.ExtraChannels) != 0 {
		return nil, UnsupportedError("gain map with an alpha channel, which a gain map image has none")
	}
	meta := gainmap.AppendISO(nil, &iso, m.Metadata.UseBaseColorSpace)
	if len(meta) < 5 || meta[4]&gainmap.ISOBackwardDirection != 0 {
		return nil, UnsupportedError("gain map metadata whose base image is the HDR rendition")
	}
	return writeGainMapBundle(meta, enc, icc, gm)
}

// gainMapHasAlpha reports whether m has a pixel that is not opaque, which
// the still-image encoder would code as an alpha channel.
func gainMapHasAlpha(m image.Image) bool {
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := m.At(x, y).RGBA()
			if a != 0xffff {
				return true
			}
		}
	}
	return false
}

// alternateEncoding returns the colour-encoding bundle of Alternate, or
// nil when the header writer cannot write it and the metadata says to use
// the colour space of the base image. Otherwise that is an
// UnsupportedError, because DecodeGainMap needs the encoding then.
func alternateEncoding(m *GainMapImage) ([]byte, error) {
	enc, ok := colorEncodingOf(m.Alternate)
	if ok && !m.Metadata.UseBaseColorSpace && !alternateApplicable(enc) {
		ok = false
	}
	if !ok {
		if m.Metadata.UseBaseColorSpace {
			return nil, nil
		}
		return nil, UnsupportedError("colour encoding of the alternate rendition")
	}
	b := jxl.WriteColorEncoding(enc)
	if len(b) > 255 {
		if m.Metadata.UseBaseColorSpace {
			return nil, nil
		}
		return nil, UnsupportedError("colour encoding of the alternate rendition")
	}
	return b, nil
}

// alternateApplicable reports whether the colour encoding e is one
// Color.Space converts. A bundle does not carry an ICC profile inside
// the encoding, so an encoding that wants one is not.
func alternateApplicable(e jxl.ColorEncoding) bool {
	c := colorFromEncoding(e)
	_, _, err := c.Space()
	return err == nil
}

// writeGainMapBundle lays out a bundle as JxlGainMapWriteBundle in
// libjxl's lib/extras/gain_map.cc writes it: version 0, a big-endian
// uint16 length and the metadata, a uint8 length and the colour encoding,
// a big-endian uint32 length and the compressed ICC profile, and the
// naked codestream. The box is not Brotli-compressed.
func writeGainMapBundle(meta, color, icc, cs []byte) ([]byte, error) {
	if len(meta) > 0xffff {
		return nil, UnsupportedError(fmt.Sprintf("gain map metadata of %d bytes", len(meta)))
	}
	if len(color) > 255 {
		return nil, UnsupportedError("colour encoding of the alternate rendition")
	}
	b := make([]byte, 0, 1+2+len(meta)+1+len(color)+4+len(icc)+len(cs))
	b = append(b, 0)
	b = binary.BigEndian.AppendUint16(b, uint16(len(meta)))
	b = append(b, meta...)
	b = append(b, byte(len(color)))
	b = append(b, color...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(icc)))
	b = append(b, icc...)
	return append(b, cs...), nil
}

// encodeBaseCodestream returns the codestream Encode writes of m, labelled
// with c when c is not the colour encoding Encode writes and the coding
// is lossless. A lossy frame is converted to XYB as sRGB, so a colour
// encoding other than the one Encode writes is an UnsupportedError.
func encodeBaseCodestream(m image.Image, c Color, o *Options) ([]byte, int, error) {
	lossless := o != nil && o.Lossless
	var (
		cs    []byte
		level int
		err   error
	)
	if lossless {
		cs, level, err = jxl.EncodeImageCodestream(m, nil, nil)
	} else {
		quality := DefaultQuality
		if o != nil {
			quality = o.Quality
		}
		cs, level, err = jxl.EncodeLossyImageCodestream(m, &jxl.LossyOptions{Quality: quality})
	}
	if err != nil {
		return nil, 0, convertError(err)
	}
	h, err := parseHeaders(cs, level)
	if err != nil {
		return nil, 0, err
	}
	if colorCompatible(colorOf(h), c) {
		return cs, level, nil
	}
	if !lossless {
		return nil, 0, UnsupportedError("lossy coding of a base image whose colour encoding is not the sRGB one Encode writes, which converts the colour to XYB")
	}
	if (c.ColorSpace == ColorSpaceGray) != (h.Metadata.Color.ColorSpace == jxl.Gray) {
		return nil, 0, UnsupportedError("colour encoding of the base image does not match its channels")
	}
	enc, ok := colorEncodingOf(c)
	if !ok {
		return nil, 0, UnsupportedError("colour encoding of the base image")
	}
	cs, err = jxl.RewriteHeaders(cs, level, func(hd *jxl.Headers) {
		hd.Metadata.Color = enc
	})
	if err != nil {
		return nil, 0, convertError(err)
	}
	return cs, level, nil
}

// colorCompatible reports whether got, the colour encoding of a
// codestream, is the one want asks EncodeGainMap to write. A greyscale
// sRGB encoding names no primaries and stands for BT.709, which is what
// Encode writes for a grey image.
func colorCompatible(got, want Color) bool {
	if sameColorFields(got, want) {
		return true
	}
	gp, gt, gerr := got.Space()
	wp, wt, werr := want.Space()
	if gerr != nil || werr != nil || gp != wp || gt != wt || gp != BT709 || gt != TransferSRGB {
		return false
	}
	return got.ColorSpace == ColorSpaceGray
}

// sameColorFields reports whether a and b describe the same colour
// encoding, apart from tone mapping, which the base image keeps at the
// default Encode writes, and apart from an ICC profile, which the base
// image does not carry.
func sameColorFields(a, b Color) bool {
	return a.ColorSpace == b.ColorSpace &&
		a.WhitePoint == b.WhitePoint && a.White == b.White &&
		a.ColorPrimaries == b.ColorPrimaries &&
		a.Red == b.Red && a.Green == b.Green && a.Blue == b.Blue &&
		a.Gamma == b.Gamma && a.TransferFunction == b.TransferFunction &&
		a.RenderingIntent == b.RenderingIntent
}

// colorEncodingOf returns c as a colour encoding the header writer can
// write and the header reader reads back as the same fields, apart from
// tone mapping and an ICC profile. The profile is stored beside the
// encoding, and tone mapping is not part of the bundle.
func colorEncodingOf(c Color) (jxl.ColorEncoding, bool) {
	var e jxl.ColorEncoding
	if len(c.ICCProfile) != 0 {
		e = jxl.ColorEncoding{WantICC: true, ColorSpace: jxl.ColorSpace(c.ColorSpace)}
	} else {
		e = jxl.ColorEncoding{
			ColorSpace:       jxl.ColorSpace(c.ColorSpace),
			WhitePoint:       jxl.WhitePoint(c.WhitePoint),
			White:            jxl.Chromaticity(c.White),
			Primaries:        jxl.Primaries(c.ColorPrimaries),
			Red:              jxl.Chromaticity(c.Red),
			Green:            jxl.Chromaticity(c.Green),
			Blue:             jxl.Chromaticity(c.Blue),
			HaveGamma:        c.Gamma != 0,
			Gamma:            c.Gamma,
			TransferFunction: jxl.TransferFunction(c.TransferFunction),
			RenderingIntent:  jxl.RenderingIntent(c.RenderingIntent),
		}
	}
	b := jxl.WriteColorEncoding(e)
	got, err := jxl.ReadColorEncoding(b)
	if err != nil || len(b) > 255 || !sameColorFields(colorFromEncoding(got), c) {
		return jxl.ColorEncoding{}, false
	}
	// got is what the header reader returns, including fields it fills
	// with their defaults, which is what RewriteHeaders writes back.
	return got, true
}
