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

package apng

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"strconv"

	"manael.org/x/image/internal/pngmeta"
)

// Options are the encoding parameters of EncodeAll.
type Options struct {
	// CompressionLevel is the compression level of the image data of the
	// default image and of every frame, as png.Encoder's CompressionLevel
	// sets it for a still image, and of the ICC profile of an iCCP chunk.
	// The zero value is png.DefaultCompression.
	CompressionLevel png.CompressionLevel
	// ReduceFrames writes each frame over only the part of its region
	// that it changes, rather than over the whole region it is given, so
	// that an animation of frames that each cover the output buffer is
	// written with smaller frames where its pixels stay the same. Each
	// frame keeps its image, delay, blending and disposal, and is reduced
	// to the bounding rectangle of the pixels whose displayed colour
	// differs from the output buffer before the frame, together with,
	// for DisposalBackground, those that its disposal clears from a colour
	// other than transparent black, so that Canvases assembles the same
	// canvases from the datastream as without it. A frame that changes no
	// pixel is written as one pixel at the top left of its region, since
	// APNG has no empty frame. A first frame that is the default image
	// keeps its region, which Section 11.3.6.2 requires to be the whole
	// output buffer.
	ReduceFrames bool
}

// maxChunkData is the most image data EncodeAll puts in one IDAT or fdAT
// chunk. Section 12.8 lets an encoder divide the image data into chunks
// however it wishes; this is far below the limit of Section 5.3, so that a
// decoder that reads a whole chunk at a time needs no more.
const maxChunkData = 1 << 20

// maxWidth is the widest image that EncodeAll writes, in any format:
// image/png counts the bits of a row in an int, at up to 64 bits per pixel
// for 16-bit truecolour with alpha, and EncodeAll counts the bytes of a
// row of up to 8 bytes per pixel. Where an int is 64 bits it is beyond the
// widest output buffer, and where it is 32 bits it is 2^25-1.
const maxWidth = (math.MaxInt - 7) / 64

// iccpName is the profile name of the iCCP chunk that EncodeAll writes.
// Section 11.3.2.3 lets it be any convenient name, and the ICC profile
// is all that a reader uses.
const iccpName = "ICC profile"

// EncodeAll writes the animation a to w as an APNG datastream, PNG Third
// Edition, Section 4.9, as image/gif's EncodeAll does for GIF. A nil o
// uses the default compression level. Each image is compressed by
// image/png: EncodeAll writes the chunks of Section 11.3.6 around the
// image data that png.Encoder writes for the default image and for each
// frame, so that its filtering and deflate compression are the standard
// library's.
//
// a.Config gives the size of the output buffer, from 1x1 to 2^31-1 pixels
// in each direction; its ColorModel is ignored. When a.DefaultIsFrame is
// set, the default image is Frames[0].Image, which must cover the output
// buffer with bounds starting at the origin, and a.Default is ignored, as
// Section 4.9.1 has the fcTL chunk of the first frame before IDAT.
// Otherwise a.Default is the default image, outside the animation, and
// must be the size of the output buffer; its bounds need not start at the
// origin. a.LoopCount is written as num_plays, 0 meaning without end.
//
// Each frame is written as it is given: its image's bounds are its region
// of the output buffer, which must be inside it, and its delay fraction
// and its blending and disposal methods are written as they are coded.
// EncodeAll chooses no frame's blending or disposal, and leaves its
// region as it is given unless o.ReduceFrames is set, when it reduces
// the region as Options documents. To find what a frame changes, it
// assembles the output buffer from the frames, as Canvases does from the
// datastream, into a buffer of 4 bytes per pixel of a.Config, or 8 when
// the datastream has a bit depth of 16, so a program that encodes
// animations whose size it does not control checks a.Config.Width times
// a.Config.Height against its budget before setting it.
//
// Every frame of an APNG datastream has the colour type and bit depth of
// its IHDR chunk, and the palette of its PLTE chunk, Section 11.3.6.3.
// EncodeAll chooses them from what png.Encode writes for each image alone,
// and writes every image with the same colours as png.Encode writes for it
// alone:
//
//   - When every image is an image.PalettedImage whose color.Palette has
//     the same 1 to 256 colours, the datastream is indexed colour, at the
//     bit depth that png.Encode chooses for that number of colours, with
//     a tRNS chunk when a colour is not opaque.
//   - When every image has color.GrayModel or color.Gray16Model, it is
//     greyscale, at 16 bits when any image has color.Gray16Model.
//   - Otherwise it is truecolour. It is 16 bits per sample when any image
//     has a colour model that png.Encode writes at 16 bits, which is any
//     model other than color.RGBAModel, color.NRGBAModel,
//     color.AlphaModel, color.GrayModel or a palette, and 8 otherwise. It
//     has an alpha channel when any image, at the precision png.Encode
//     writes it, has a pixel that is not opaque. A paletted image of more
//     than 256 colours, which png.Encode cannot write, counts as an image
//     of 8-bit truecolour.
//
// An image that png.Encode would write in another colour type, or at 8
// bits in a 16-bit datastream, is converted first without loss: a palette
// and greyscale become truecolour, 8-bit greyscale becomes 16-bit, and an
// 8-bit sample v becomes v*257, so that its colour is the one png.Encode
// writes for it at 8 bits. As with png.Encode, an image of a premultiplied
// colour model, such as *image.RGBA, is divided by its alpha first, which
// may round its translucent pixels; other images keep their pixels
// exactly. The datastream has no interlacing, and DecodeAll returns the
// frames and their fields as they were given, for an animation within the
// limits that DecodeAll documents.
//
// The only ancillary chunks besides those of the animation are those of
// the metadata of a, each written when its field is not empty, before the
// first image data, as Section 5.6, Table 7, orders them: an iCCP chunk
// of a.ICCProfile, Section 11.3.2.3, with the profile name "ICC profile"
// and the profile compressed with zlib at o.CompressionLevel, before the
// PLTE chunk; then an eXIf chunk of a.Exif, Section 11.3.4.5; then an
// iTXt chunk of a.XMP with the keyword XML:com.adobe.xmp, the compression
// flag 0, and an empty language tag and translated keyword, as Section
// 11.3.3.1, Table 21, recommends. The ICC profile is not read, so that
// its colour space is RGB for a colour datastream and greyscale for a
// greyscale one, as Section 11.3.2.3 requires, is for the caller to
// ensure: the datastream is greyscale when every image has
// color.GrayModel or color.Gray16Model, as described above.
//
// The animation is checked before anything is written. A nil animation,
// one without frames, an output buffer outside 1x1 to 2^31-1 pixels in
// each direction, a loop count outside 0 to 2^31-1, a nil image, a default
// image of another size than the output buffer, a first frame that does
// not cover it when it is the default image, a frame outside it, an
// undefined blending or disposal method, an image whose palette is empty,
// and a paletted image with an index beyond its palette all return a
// FormatError, as do Exif that does not start with a byte-order mark,
// "II*\x00" or "MM\x00*", and XMP that is not UTF-8 or holds a null byte,
// which the text of an iTXt chunk cannot, Section 11.3.3.4. An ICC
// profile, Exif or XMP of more than 16 MiB returns an UnsupportedError. An
// image too wide for image/png to count the bits of a row of 64 bits per
// pixel in an int, and one that EncodeAll would convert into an image too
// large to be indexed by an int, return an UnsupportedError: where an int
// is 32 bits, an image more than 2^25-1 pixels wide, or one converted into
// more than 2^31-1 bytes; so does an output buffer that o.ReduceFrames
// would assemble in more bytes than an int can index. An error from w is
// returned as is.
//
// EncodeAll holds one image's compressed data in memory at a time, and
// the image converted from a frame when it converts one, besides the
// output buffer of o.ReduceFrames; it writes to w as it goes, so an error
// from w can leave a partial datastream.
func EncodeAll(w io.Writer, a *Animation, o *Options) error {
	images, err := a.check()
	if err != nil {
		return err
	}
	srcs := make([]source, len(images))
	for i, m := range images {
		if srcs[i], err = classify(m, a.imageName(i)); err != nil {
			return err
		}
	}
	e := &encoder{bw: bufio.NewWriterSize(w, 1<<16), f: chooseFormat(srcs)}
	if o != nil {
		e.enc.CompressionLevel = o.CompressionLevel
		if o.ReduceFrames {
			if e.z, err = newReducer(&e.f, a.Config.Width, a.Config.Height); err != nil {
				return err
			}
		}
	}
	e.enc.BufferPool = &bufferPool{}
	var iccp []byte
	if len(a.ICCProfile) != 0 {
		if iccp, err = pngmeta.ICCP(iccpName, a.ICCProfile, e.enc.CompressionLevel); err != nil {
			return metaError(err)
		}
	}

	// Section 5.2, then IHDR first, Table 7, with acTL, iCCP, PLTE, tRNS,
	// eXIf and iTXt before the image data, and iCCP before PLTE.
	e.write([]byte(signature))
	var ihdr [ihdrLength]byte
	binary.BigEndian.PutUint32(ihdr[0:], uint32(a.Config.Width))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(a.Config.Height))
	ihdr[8], ihdr[9] = e.f.depth, e.f.colorType
	e.chunk(typeIHDR, ihdr[:])
	// Section 11.3.6.1: num_frames counts the frames, which include the
	// default image only when it is the first frame.
	var actl [actlLength]byte
	binary.BigEndian.PutUint32(actl[0:], uint32(len(a.Frames)))
	binary.BigEndian.PutUint32(actl[4:], uint32(a.LoopCount))
	e.chunk(typeACTL, actl[:])
	if iccp != nil {
		e.chunk(pngmeta.TypeICCP, iccp)
	}
	if e.f.plte != nil {
		e.chunk(typePLTE, e.f.plte)
	}
	if e.f.trns != nil {
		e.chunk(typeTRNS, e.f.trns)
	}
	if len(a.Exif) != 0 {
		e.chunk(pngmeta.TypeEXIf, a.Exif)
	}
	if len(a.XMP) != 0 {
		e.chunk(pngmeta.TypeITXt, pngmeta.XMP(a.XMP))
	}

	// Section 4.9.1, Tables 3 and 4: the fcTL chunk of a first frame that
	// is the default image comes before IDAT, and the other frames follow
	// IDAT, each an fcTL chunk and its fdAT chunks.
	frames := a.Frames
	if a.DefaultIsFrame {
		e.frameControl(&frames[0], frames[0].Image.Bounds())
		frames = frames[1:]
	}
	for i, s := range srcs {
		name := a.imageName(i)
		m, err := e.f.prepare(&s, name)
		if err != nil {
			return err
		}
		// The frame that the image is, if any: the default image is the
		// first frame or outside the animation.
		fi := i
		if !a.DefaultIsFrame {
			fi--
		}
		if e.z != nil && fi >= 0 {
			r := e.z.frame(m, &a.Frames[fi], fi == 0)
			if i > 0 {
				m = e.f.crop(m, r)
			}
		}
		if i > 0 {
			e.frameControl(&frames[i-1], m.Bounds())
		}
		data, err := e.compress(m, name)
		if err != nil {
			return err
		}
		e.imageData(data, i > 0)
		if e.err != nil {
			return e.err
		}
	}
	e.chunk(typeIEND, nil)
	if e.err != nil {
		return e.err
	}
	return e.bw.Flush()
}

// check checks a against what EncodeAll can write, PNG Third Edition,
// Sections 4.9 and 11.3.6, and its metadata as pngmeta.Check does, and
// returns its images in the order they are written: the default image,
// then the frames that follow IDAT.
func (a *Animation) check() ([]image.Image, error) {
	if a == nil {
		return nil, FormatError("nil animation")
	}
	w, h := a.Config.Width, a.Config.Height
	// Section 11.2.1: the width and height are four-byte unsigned
	// integers, of which zero is invalid.
	if w < 1 || h < 1 || w > maxUint31 || h > maxUint31 {
		return nil, FormatError(fmt.Sprintf("output buffer size %dx%d is outside 1x1 to %dx%d", w, h, maxUint31, maxUint31))
	}
	if a.LoopCount < 0 || a.LoopCount > maxUint31 {
		return nil, FormatError(fmt.Sprintf("loop count %d is outside 0 to %d", a.LoopCount, maxUint31))
	}
	// Section 11.3.6.1: 0 is not a valid num_frames.
	if len(a.Frames) == 0 {
		return nil, FormatError("animation without frames")
	}
	if len(a.Frames) > maxUint31 {
		return nil, FormatError(fmt.Sprintf("animation of %d frames, more than %d", len(a.Frames), maxUint31))
	}
	canvas := image.Rect(0, 0, w, h)
	for i := range a.Frames {
		f := &a.Frames[i]
		if f.Image == nil {
			return nil, FormatError(fmt.Sprintf("frame %d has a nil image", i))
		}
		// Section 11.3.6.2: the frame may not be empty or fall outside the
		// output buffer.
		if b := f.Image.Bounds(); b.Empty() || !b.In(canvas) {
			return nil, FormatError(fmt.Sprintf("frame %d at %v is outside the %dx%d output buffer", i, b, w, h))
		}
		if f.Blend > maxBlendOp {
			return nil, FormatError(fmt.Sprintf("frame %d blending method %d is undefined", i, f.Blend))
		}
		if f.Dispose > maxDisposeOp {
			return nil, FormatError(fmt.Sprintf("frame %d disposal method %d is undefined", i, f.Dispose))
		}
	}
	images := make([]image.Image, 0, len(a.Frames)+1)
	if a.DefaultIsFrame {
		// Section 11.3.6.2: the first frame, when it is the default image,
		// has the size of the output buffer and offsets of 0.
		if b := a.Frames[0].Image.Bounds(); b != canvas {
			return nil, FormatError(fmt.Sprintf("frame 0 at %v is the default image and does not cover the %dx%d output buffer", b, w, h))
		}
	} else {
		if a.Default == nil {
			return nil, FormatError("nil default image")
		}
		if s := a.Default.Bounds().Size(); s != canvas.Size() {
			return nil, FormatError(fmt.Sprintf("default image of %dx%d pixels, not the %dx%d output buffer", s.X, s.Y, w, h))
		}
		images = append(images, a.Default)
	}
	for i := range a.Frames {
		images = append(images, a.Frames[i].Image)
	}
	for i, m := range images {
		if dx := m.Bounds().Dx(); dx > maxWidth {
			return nil, UnsupportedError(fmt.Sprintf("%s is %d pixels wide, more than the %d whose rows image/png can count with an int of %d bits", a.imageName(i), dx, maxWidth, strconv.IntSize))
		}
	}
	if err := pngmeta.Check(a.ICCProfile, a.Exif, a.XMP); err != nil {
		return nil, metaError(err)
	}
	return images, nil
}

// imageName names the image numbered i in the order EncodeAll writes
// them, which check returns, in an error.
func (a *Animation) imageName(i int) string {
	if !a.DefaultIsFrame {
		if i == 0 {
			return "default image"
		}
		i--
	}
	return "frame " + strconv.Itoa(i)
}

// sourceKind is the colour type and bit depth that png.Encode writes for
// an image alone, by its colour model.
type sourceKind uint8

const (
	// kindPaletted is an image.PalettedImage whose colour model is a
	// color.Palette, which png.Encode writes in indexed colour.
	kindPaletted sourceKind = iota
	// kindGray8 and kindGray16 have color.GrayModel and
	// color.Gray16Model, which png.Encode writes in greyscale.
	kindGray8
	kindGray16
	// kindRGB8 has color.RGBAModel, color.NRGBAModel or
	// color.AlphaModel, which png.Encode writes in 8-bit truecolour.
	kindRGB8
	// kindRGB16 has any other colour model, which png.Encode writes in
	// 16-bit truecolour.
	kindRGB16
)

// source is an image to be written, with what png.Encode makes of it.
type source struct {
	m    image.Image
	kind sourceKind
	// pal is the palette of a kindPaletted image.
	pal color.Palette
	// opaque reports, once chooseFormat has chosen a truecolour format,
	// whether the image as it is given to png.Encode is opaque.
	opaque bool
}

// classify returns m, the image called name, as a source, and checks the
// indices of a paletted image.
func classify(m image.Image, name string) (source, error) {
	s := source{m: m}
	// The order of png.Encode: a paletted image first, then the colour
	// model.
	if pm, ok := m.(image.PalettedImage); ok {
		if p, ok := m.ColorModel().(color.Palette); ok {
			if len(p) == 0 {
				return s, FormatError(name + " has an empty palette")
			}
			// Section 11.2.2: an index beyond the palette is an error,
			// and image.Paletted's At method panics on one.
			if j, ok := maxIndex(pm); ok && j >= len(p) {
				return s, FormatError(fmt.Sprintf("%s has palette index %d, beyond its %d colours", name, j, len(p)))
			}
			s.kind, s.pal = kindPaletted, p
			return s, nil
		}
	}
	switch m.ColorModel() {
	case color.GrayModel:
		s.kind = kindGray8
	case color.Gray16Model:
		s.kind = kindGray16
	case color.RGBAModel, color.NRGBAModel, color.AlphaModel:
		s.kind = kindRGB8
	default:
		s.kind = kindRGB16
	}
	return s, nil
}

// maxIndex returns the largest palette index of m, and false for an empty
// image.
func maxIndex(m image.PalettedImage) (int, bool) {
	b := m.Bounds()
	if b.Empty() {
		return 0, false
	}
	var hi uint8
	if p, ok := m.(*image.Paletted); ok {
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for _, c := range p.Pix[p.PixOffset(b.Min.X, y):p.PixOffset(b.Max.X, y)] {
				hi = max(hi, c)
			}
		}
		return int(hi), true
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			hi = max(hi, m.ColorIndexAt(x, y))
		}
	}
	return int(hi), true
}

// The colour types of IHDR that EncodeAll writes, Table 12, besides
// colorIndexed and colorGray.
const (
	colorRGB  = colorTrueColor
	colorRGBA = colorTrueColorAlpha
)

// pngFormat is the colour type and bit depth of a datastream, Section
// 11.2.1, with the data of its PLTE and tRNS chunks for indexed colour.
type pngFormat struct {
	colorType, depth uint8
	plte, trns       []byte
}

// plteTRNS returns the data of the PLTE and tRNS chunks that
// png.Encode writes for p, of 1 to 256 colours: each colour as
// color.NRGBAModel converts it, and the alphas up to the last that is not
// opaque, or no tRNS chunk when every colour is opaque, Section 11.3.1.1.
func plteTRNS(p color.Palette) (plte, trns []byte) {
	plte = make([]byte, 0, 3*len(p))
	alpha := make([]byte, 0, len(p))
	last := -1
	for i, c := range p {
		n := color.NRGBAModel.Convert(c).(color.NRGBA)
		plte = append(plte, n.R, n.G, n.B)
		alpha = append(alpha, n.A)
		if n.A != 0xff {
			last = i
		}
	}
	if last >= 0 {
		trns = alpha[:last+1]
	}
	return plte, trns
}

// chooseFormat returns the format of the datastream for the sources, as
// EncodeAll documents it, and sets the opaque field of each source for a
// truecolour format.
func chooseFormat(srcs []source) pngFormat {
	indexed, gray, deep := true, true, false
	var plte, trns []byte
	for i, s := range srcs {
		switch s.kind {
		case kindPaletted:
			gray = false
			if !indexed {
				break
			}
			if len(s.pal) > 256 {
				indexed = false
				break
			}
			p, t := plteTRNS(s.pal)
			if i == 0 {
				plte, trns = p, t
			} else if !bytes.Equal(p, plte) || !bytes.Equal(t, trns) {
				indexed = false
			}
		case kindGray8, kindGray16:
			indexed = false
		default:
			indexed, gray = false, false
		}
		deep = deep || s.kind == kindGray16 || s.kind == kindRGB16
	}
	switch {
	case indexed:
		// The bit depth that png.Encode chooses for the number of
		// colours, Table 12.
		f := pngFormat{colorType: colorIndexed, plte: plte, trns: trns}
		switch n := len(srcs[0].pal); {
		case n <= 2:
			f.depth = 1
		case n <= 4:
			f.depth = 2
		case n <= 16:
			f.depth = 4
		default:
			f.depth = 8
		}
		return f
	case gray:
		if deep {
			return pngFormat{colorType: colorGray, depth: 16}
		}
		return pngFormat{colorType: colorGray, depth: 8}
	}
	f := pngFormat{colorType: colorRGB, depth: 8}
	if deep {
		f.depth = 16
	}
	for i := range srcs {
		s := &srcs[i]
		s.opaque = f.opaque(s)
		if !s.opaque {
			f.colorType = colorRGBA
		}
	}
	return f
}

// passThrough reports whether png.Encode writes the image of s, as it is,
// in the colour type of f, apart from alpha, and at its bit depth.
func (f *pngFormat) passThrough(s *source) bool {
	switch f.colorType {
	case colorIndexed, colorGray:
		return s.kind != kindGray8 || f.depth == 8
	}
	return s.kind == kindRGB16 || s.kind == kindRGB8 && f.depth == 8
}

// opaque reports whether the image of s, as EncodeAll gives it to
// png.Encode in the truecolour format f, is opaque, as png.Encode judges
// it: by its Opaque method, which every image of the standard library
// has, or by its pixels. An image that EncodeAll converts is opaque when
// its colours, as color.NRGBAModel converts them, all are.
func (f *pngFormat) opaque(s *source) bool {
	switch {
	case s.kind == kindGray8 || s.kind == kindGray16:
		return true
	case f.passThrough(s):
		return opaque(s.m)
	}
	return nrgbaOpaque(s.m)
}

// opaque reports whether m is opaque as png.Encode judges it.
func opaque(m image.Image) bool {
	if o, ok := m.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := m.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

// nrgbaOpaque reports whether every pixel of m has an alpha of 255 as
// color.NRGBAModel converts it.
func nrgbaOpaque(m image.Image) bool {
	b := m.Bounds()
	row := make([]byte, 4*b.Dx())
	var p palette
	for y := b.Min.Y; y < b.Max.Y; y++ {
		nrgbaRow(row, m, b.Min.X, b.Max.X, y, &p)
		for i := 3; i < len(row); i += 4 {
			if row[i] != 0xff {
				return false
			}
		}
	}
	return true
}

// prepare returns the image of s, called name, that EncodeAll gives
// png.Encode, for it to write in the format f: the image itself, or the
// image converted as EncodeAll documents, and, for an opaque image in a
// format with alpha, one that png.Encode writes with an alpha channel. It
// returns an UnsupportedError when the converted image would be too large
// to be indexed by an int.
func (f *pngFormat) prepare(s *source, name string) (image.Image, error) {
	if f.passThrough(s) {
		if f.colorType == colorRGBA && s.opaque {
			return withAlpha{s.m}, nil
		}
		return s.m, nil
	}
	b := s.m.Bounds()
	// The bytes per pixel of the image that the conversion allocates.
	bpp := 8
	switch {
	case f.colorType == colorGray:
		bpp = 2
	case s.kind != kindGray16 && f.depth == 8:
		bpp = 4
	}
	// Both sides are at most 2^31-1, so their product fits in a uint64.
	if uint64(b.Dx())*uint64(b.Dy()) > math.MaxInt/uint64(bpp) {
		return nil, UnsupportedError(fmt.Sprintf("%s of %dx%d pixels would be converted at %d bytes per pixel into more bytes than an int of %d bits can index", name, b.Dx(), b.Dy(), bpp, strconv.IntSize))
	}
	var m image.Image
	switch {
	case f.colorType == colorGray:
		// An 8-bit greyscale image in a 16-bit datastream.
		g := image.NewGray16(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				v := uint16(color.GrayModel.Convert(s.m.At(x, y)).(color.Gray).Y)
				g.SetGray16(x, y, color.Gray16{Y: v * 0x101})
			}
		}
		return g, nil
	case s.kind == kindGray16:
		// A 16-bit greyscale image in 16-bit truecolour.
		n := image.NewNRGBA64(b)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				v := color.Gray16Model.Convert(s.m.At(x, y)).(color.Gray16).Y
				n.SetNRGBA64(x, y, color.NRGBA64{v, v, v, 0xffff})
			}
		}
		m = n
	case f.depth == 8:
		// A palette or an 8-bit greyscale image in 8-bit truecolour.
		n := image.NewNRGBA(b)
		var p palette
		for y := b.Min.Y; y < b.Max.Y; y++ {
			nrgbaRow(n.Pix[n.PixOffset(b.Min.X, y):n.PixOffset(b.Max.X, y)], s.m, b.Min.X, b.Max.X, y, &p)
		}
		m = n
	default:
		// An image of 8 bits per sample in 16-bit truecolour: each sample
		// v becomes v*257, the linear scaling of Section 12.4, which is
		// exact from 8 to 16 bits.
		n := image.NewNRGBA64(b)
		row := make([]byte, 4*b.Dx())
		var p palette
		for y := b.Min.Y; y < b.Max.Y; y++ {
			nrgbaRow(row, s.m, b.Min.X, b.Max.X, y, &p)
			d := n.Pix[n.PixOffset(b.Min.X, y):n.PixOffset(b.Max.X, y)]
			for i, v := range row {
				d[2*i], d[2*i+1] = v, v
			}
		}
		m = n
	}
	if f.colorType == colorRGBA && s.opaque {
		return withAlpha{m}, nil
	}
	return m, nil
}

// withAlpha is an opaque image that png.Encode writes with an alpha
// channel. png.Encode writes an image without one when its Opaque method,
// or its pixels, say it is opaque, which would give the frame another
// colour type than its datastream; an Opaque method that says it is not
// makes png.Encode write the alpha channel instead, all 255 or 65535.
// EncodeAll checks the colour type that png.Encode writes, so a change to
// that rule returns an error rather than an invalid datastream.
type withAlpha struct{ image.Image }

func (withAlpha) Opaque() bool { return false }

// bufferPool keeps the buffers of the png.Encoder of one EncodeAll call
// from one image to the next.
type bufferPool struct{ b *png.EncoderBuffer }

func (p *bufferPool) Get() *png.EncoderBuffer {
	b := p.b
	p.b = nil
	return b
}

func (p *bufferPool) Put(b *png.EncoderBuffer) { p.b = b }

// errEncoder is returned when png.Encode writes an image in another
// format than EncodeAll chose for the datastream, which the image/png of
// this Go release does not.
var errEncoder = errors.New("apng: image/png wrote an image in another format than the datastream")

// encoder writes the chunks of a datastream to bw, keeping the first error.
type encoder struct {
	bw  *bufio.Writer
	f   pngFormat
	enc png.Encoder
	buf bytes.Buffer
	// z assembles the output buffer for Options.ReduceFrames, and is nil
	// without it.
	z *reducer
	// seq is the sequence number of the next fcTL or fdAT chunk, Section
	// 4.9.2.
	seq uint32
	err error
}

// compress returns the zlib datastream of m, the image called name as
// prepare returns it, as png.Encode writes it, and checks that png.Encode
// wrote it in the format of the datastream.
func (e *encoder) compress(m image.Image, name string) ([]byte, error) {
	e.buf.Reset()
	if err := e.enc.Encode(&e.buf, m); err != nil {
		return nil, err
	}
	// The scanner reads the still datastream as it reads an APNG one,
	// checking its chunks, and keeps the image data. DecodeAll's limits do
	// not apply: the image is not decoded, and EncodeAll writes images up
	// to the size that PNG allows.
	still, err := scanUnlimited(bytes.NewReader(e.buf.Bytes()))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %v", errEncoder, name, err)
	}
	b := m.Bounds()
	if still.width != b.Dx() || still.height != b.Dy() ||
		still.colorType != e.f.colorType || still.depth != e.f.depth || still.ihdr[12] != 0 ||
		still.animated || still.havePLTE != (e.f.plte != nil) || still.haveTRNS != (e.f.trns != nil) ||
		!bytes.Equal(still.plte[:still.plteLen], e.f.plte) || !bytes.Equal(still.trns[:still.trnsLen], e.f.trns) {
		return nil, fmt.Errorf("%w: %s is %dx%d of colour type %d and bit depth %d, want colour type %d and bit depth %d",
			errEncoder, name, still.width, still.height, still.colorType, still.depth, e.f.colorType, e.f.depth)
	}
	return still.defaultData, nil
}

// write writes b to bw.
func (e *encoder) write(b []byte) {
	if e.err == nil {
		_, e.err = e.bw.Write(b)
	}
}

// chunk writes a chunk of type t and data b, Section 5.3.
func (e *encoder) chunk(t chunkType, b []byte) {
	e.chunkParts(t, nil, b)
}

// chunkParts writes a chunk of type t whose data is head followed by b,
// with its Length and CRC, Section 5.3.
func (e *encoder) chunkParts(t chunkType, head, b []byte) {
	var tmp [8]byte
	binary.BigEndian.PutUint32(tmp[0:], uint32(len(head)+len(b)))
	copy(tmp[4:], t[:])
	e.write(tmp[:])
	e.write(head)
	e.write(b)
	crc := crc32.Update(crc32.Update(crc32.Update(0, crc32.IEEETable, t[:]), crc32.IEEETable, head), crc32.IEEETable, b)
	binary.BigEndian.PutUint32(tmp[:4], crc)
	e.write(tmp[:4])
}

// sequence returns the sequence number of the next fcTL or fdAT chunk,
// Section 4.9.2, a PNG four-byte unsigned integer, Section 7.1.
func (e *encoder) sequence() []byte {
	if e.seq > maxUint31 && e.err == nil {
		e.err = FormatError(fmt.Sprintf("more than %d fcTL and fdAT chunks", uint64(maxUint31)+1))
	}
	b := binary.BigEndian.AppendUint32(nil, e.seq)
	e.seq++
	return b
}

// frameControl writes the fcTL chunk of f, with r as its region, Section
// 11.3.6.2, Table 27.
func (e *encoder) frameControl(f *Frame, r image.Rectangle) {
	b := e.sequence()
	b = binary.BigEndian.AppendUint32(b, uint32(r.Dx()))
	b = binary.BigEndian.AppendUint32(b, uint32(r.Dy()))
	b = binary.BigEndian.AppendUint32(b, uint32(r.Min.X))
	b = binary.BigEndian.AppendUint32(b, uint32(r.Min.Y))
	b = binary.BigEndian.AppendUint16(b, f.DelayNum)
	b = binary.BigEndian.AppendUint16(b, f.DelayDen)
	b = append(b, uint8(f.Dispose), uint8(f.Blend))
	e.chunk(typeFCTL, b)
}

// imageData writes the zlib datastream data as IDAT chunks, Section
// 11.2.3, or as fdAT chunks, Section 11.3.6.3, when fdat is set, each of
// at most maxChunkData bytes of image data.
func (e *encoder) imageData(data []byte, fdat bool) {
	for first := true; first || len(data) > 0; first = false {
		b := data[:min(len(data), maxChunkData)]
		data = data[len(b):]
		if fdat {
			e.chunkParts(typeFDAT, e.sequence(), b)
		} else {
			e.chunk(typeIDAT, b)
		}
	}
}
