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

package av1

import (
	"image"
	"math"
	"runtime"

	"manael.org/x/image/internal/ycbcr"
)

// maxEncodeSize is the largest width and height that Encode accepts, the
// largest that frame_width_minus_1 and frame_height_minus_1 can code.
const maxEncodeSize = 1 << 16

// Encoded is an AV1 still picture, or a key frame of an image sequence,
// as Encode returns it.
type Encoded struct {
	// Sequence is the sequence header, which an AV1 image item also
	// carries in its 'av1C' property (AVIF, Section 2.2.1), and the
	// sample entry of an image sequence in its 'av1C' box (AV1-ISOBMFF,
	// Section 2.3).
	Sequence *SequenceHeader
	// Data holds the OBUs of the temporal unit, each with obu_size: the
	// sequence header and one frame OBU, as an AV1 image item holds them
	// (AVIF, Section 2.1), and as a sync sample of an image sequence
	// holds them (AV1-ISOBMFF, Section 2.4).
	Data []byte
	// Reconstruction is the image that the decoding process outputs for
	// Data, for an 8-bit frame: an *image.YCbCr with 4:2:0 subsampling,
	// or an *image.Gray for a monochrome image, with bounds at the
	// origin. It is nil for a 10-bit frame.
	Reconstruction image.Image
	// Samples holds, at their bit depth, the samples that the decoding
	// process outputs for a 10-bit frame, or for one that applies film
	// grain, which only the tests' choosers code, and whose
	// Reconstruction is nil. It is nil for any other frame, so that the
	// output of Encode does not keep CurrFrame, a second and larger copy
	// of Reconstruction. Its planes are those of CurrFrame, whose strides
	// cover whole superblocks.
	Samples *ycbcr.Planes
}

// Quality bounds, as in image/jpeg, and the quality that Encode uses
// when it is given no Options.
const (
	MinQuality     = 1
	MaxQuality     = 100
	DefaultQuality = 75
)

// Options are the parameters of Encode.
type Options struct {
	// Quality is from MinQuality to MaxQuality; values out of range are
	// clamped. Higher quality means a finer quantizer, and so a larger
	// frame closer to the image; at MaxQuality the frame is lossless.
	Quality int
	// Color is the colour description that the sequence header carries,
	// which says how the samples of the image are to be interpreted. If
	// it is nil, the colour primaries, transfer characteristics and
	// matrix coefficients are unspecified and the range is full.
	Color *Color
	// MaxGoroutines is the most goroutines that the search of Encode
	// runs in. Zero or a negative value means GOMAXPROCS, and a value
	// above GOMAXPROCS changes nothing, so that the search runs in
	// min(MaxGoroutines, GOMAXPROCS) goroutines at most. The output is
	// the same whatever the value.
	MaxGoroutines int
	// ImageSequence codes the frame as a key frame of an image
	// sequence rather than as a still picture: the sequence header has
	// still_picture 0 and its full syntax, without the reduced still
	// picture header, and the frame header the full syntax of a shown
	// key frame (Sections 5.5 and 5.9). still_picture 1 says that the
	// coded video sequence holds one coded frame (Section 6.4), which
	// does not hold for the samples of a track, whose sequence headers
	// AVIF Section 3 requires to be identical, so that they form one
	// coded video sequence. The frame is coded with the same choices
	// either way, and so is the same picture.
	ImageSequence bool
}

// Color is a colour description of the color_config syntax (Section
// 5.5.2): the code points of ITU-T H.273, Section 8, for the colour
// primaries, the transfer characteristics and the matrix coefficients,
// and color_range (Section 6.4.2), the VideoFullRangeFlag of H.273.
type Color struct {
	ColorPrimaries          uint8
	TransferCharacteristics uint8
	MatrixCoefficients      uint8
	FullRange               bool
}

// check reports a colour description that the sequence header of an
// image with subsampled chroma, as every image that Encode encodes has,
// cannot carry: Section 6.4.2 requires subsampling_x and subsampling_y
// to be 0 when matrix_coefficients is MC_IDENTITY, and a monochrome
// image is subsampled in both directions (Section 5.5.2).
func (c *Color) check() error {
	if c.MatrixCoefficients == mcIdentity {
		return FormatError("MC_IDENTITY with subsampled chroma")
	}
	return nil
}

// apply writes c into cc, with a colour description present unless
// every code point is unspecified.
func (c *Color) apply(cc *ColorConfig) {
	cc.ColorPrimaries, cc.TransferCharacteristics, cc.MatrixCoefficients = c.ColorPrimaries, c.TransferCharacteristics, c.MatrixCoefficients
	cc.ColorDescriptionPresent = c.ColorPrimaries != cpUnspec || c.TransferCharacteristics != tcUnspec || c.MatrixCoefficients != mcUnspec
	cc.ColorRange = c.FullRange
}

// Encode encodes img as an AV1 still picture: an *image.YCbCr with
// 4:2:0 subsampling as an 8-bit 4:2:0 frame, or an *image.Gray as an
// 8-bit monochrome frame, with the parameters o, or at DefaultQuality
// if o is nil. It returns an UnsupportedError for any other image, and
// for one wider or higher than 65536 samples or empty, and a FormatError
// for a colour description that the sequence header cannot carry.
// EncodePlanes encodes planes of 8-bit or 10-bit samples.
//
// The samples are coded as they are: Encode converts no colour, and
// o.Color only describes them.
//
// Each chroma sample of a 4:2:0 frame covers two by two luma samples of
// the frame from its top left corner, so the chroma samples of img are
// read at the luma samples of even offset from img.Bounds().Min.
//
// The quality maps onto base_q_idx, the quantizer index of the frame,
// through the fixed table of baseQIdxForQuality. At MaxQuality the index
// is 0, at which the frame is lossless: every block is coded with 4 × 4
// Walsh-Hadamard transforms and the image is reproduced exactly.
//
// The frame is a shown key frame behind a reduced still picture header
// (Section 5.5), or behind a full sequence header with Options.ImageSequence,
// at the maximum parameters level, seq_level_idx 31,
// which constrains nothing (Annex A.3). The smaller levels limit the
// compressed size and the frame dimensions as well as the picture size,
// which the encoder does not check yet. Every block is intra predicted,
// and its residual quantized and coded with the transform of the
// largest size the block allows. The partitions, the modes and their
// angle deltas, the transform types and the skip flags are chosen by
// the rate-distortion search that rdChooser describes, which runs in up
// to o.MaxGoroutines goroutines, and in no more than GOMAXPROCS; the
// output does not depend on how many. The loop filter, CDEF, loop
// restoration, chroma from luma, filter intra, the intra edge filter,
// palette, intra block copy, quantizer matrices, segmentation and delta
// q are left off.
func Encode(img image.Image, o *Options) (*Encoded, error) {
	p, err := o.params()
	if err != nil {
		return nil, err
	}
	return encode(img, p)
}

// EncodePlanes encodes p as an AV1 still picture at its bit depth, 8 or
// 10: 4:2:0 planes as a 4:2:0 frame, or monochrome ones as a monochrome
// frame, in profile 0, the Main profile, which codes both depths
// (Sections 5.5.2 and 6.4.1). It codes them as Encode codes an image,
// with the same search, and maps a quality onto the same base_q_idx at
// either depth, as avifenc 1.4.2 maps its -q at -d 8 and -d 10. The
// quantizer steps of a 10-bit frame, Dc_Qlookup[ 1 ] and Ac_Qlookup[ 1 ]
// of Section 7.12.2, are four times those of an 8-bit frame from about
// index 100 up, as its samples are four times as large, and finer than
// that below, down to the same step at index 0, so that at the higher
// qualities a 10-bit frame keeps more than the 8-bit one of the same
// quality. An 8-bit
// frame is the one that Encode codes for an image of the same samples.
// A 10-bit frame has no Reconstruction: its Samples hold what the
// decoding process outputs.
//
// EncodePlanes returns an UnsupportedError for 12-bit samples, for 4:4:4
// or 4:2:2 planes, and for planes that Encode would not encode for their
// size, and a FormatError for planes that do not hold the samples their
// fields describe, for a sample of 1 << BitDepth or more, rather than
// code it clipped, and for a colour description that the sequence header
// cannot carry. It does not change p.
func EncodePlanes(p *ycbcr.Planes, o *Options) (*Encoded, error) {
	params, err := o.params()
	if err != nil {
		return nil, err
	}
	src, err := newPlanesSource(p)
	if err != nil {
		return nil, err
	}
	return encodeSource(src, params)
}

// params returns the encodeParams that Encode codes with for the options
// o, which may be nil, and a FormatError for a colour description that
// the sequence header cannot carry.
func (o *Options) params() (encodeParams, error) {
	if o == nil {
		return encodeParams{baseQIdx: baseQIdxForQuality(DefaultQuality)}, nil
	}
	if o.Color != nil {
		if err := o.Color.check(); err != nil {
			return encodeParams{}, err
		}
	}
	p := encodeParams{baseQIdx: baseQIdxForQuality(o.Quality), color: o.Color, imageSequence: o.ImageSequence}
	if o.MaxGoroutines > 0 {
		p.workers = min(o.MaxGoroutines, runtime.GOMAXPROCS(0))
	}
	return p, nil
}

// baseQIdxForQuality returns the base_q_idx for quality, clamped to
// MinQuality to MaxQuality.
//
// The index interpolates linearly between qualityKnots, so that from
// quality 10 up each quality setting reaches about the SSIM that
// libavif's avifenc reaches with the same -q over the benchmark corpus,
// and DefaultQuality means about what the same quality does there. Below
// quality 10 the index rises more steeply to 255, the coarsest, at
// quality 1, where the fit stops near 216, so that every index stays in
// reach. At MaxQuality it is 0, and the frame lossless, as avifenc's
// -q 100 is.
func baseQIdxForQuality(quality int) uint8 {
	quality = min(max(quality, MinQuality), MaxQuality)
	k := 0
	for qualityKnots[k+1].quality < quality {
		k++
	}
	a, b := qualityKnots[k], qualityKnots[k+1]
	span := b.quality - a.quality
	return uint8((a.baseQIdx*(b.quality-quality) + b.baseQIdx*(quality-a.quality) + span/2) / span)
}

// qualityKnots are the base_q_idx at which baseQIdxForQuality
// interpolates, in increasing order of quality. From quality 10 to 95,
// each is the median, rounded, of the index at which Encode reaches the
// SSIM, decoded by avifdec, that avifenc 1.4.2 reaches with the same -q
// at its default speed, writing 4:2:0, over the photographs and the
// illustrations of the benchmark corpus; quality 75 interpolates to 45,
// where the fit gives 44. The gradients are left out of the fit: their
// SSIM stays above 0.99 at every -q, and for some hardly changes from
// the lowest to the highest, so the index that matches it is
// ill-determined, and with them the median does not fall monotonically
// with quality.
var qualityKnots = [...]struct{ quality, baseQIdx int }{
	{1, 255}, {10, 190}, {20, 170}, {30, 150}, {40, 128}, {50, 103},
	{60, 76}, {70, 46}, {80, 43}, {90, 30}, {95, 15}, {100, 0},
}

// encodeParams are the encoder's choices that tests vary.
type encodeParams struct {
	// choose, if not nil, makes the choices of the tile syntax instead of
	// rdChooser, in the calling goroutine.
	choose func(src *source) blockChooser
	// workers, if not 0, is how many goroutines rdChooser searches in at
	// most, rather than GOMAXPROCS: Options.MaxGoroutines, capped at
	// GOMAXPROCS, and for the tests any number.
	workers int
	// baseQIdx is base_q_idx.
	baseQIdx uint8
	// bitDepth, if not 0, is BitDepth, 10, of a frame coded from an
	// 8-bit source, for the tests' choosers, and only with choose:
	// rdChooser searches over the samples of the source at their own bit
	// depth. A chooser that reads the source reads each sample multiplied
	// by 1 << (bitDepth - 8), the same value in the larger range.
	bitDepth int
	// color, if not nil, is the colour description of the sequence
	// header, which Encode has checked.
	color *Color
	// tileColsLog2 and tileRowsLog2 add to the smallest TileColsLog2 and
	// TileRowsLog2 that uniform tile spacing allows.
	tileColsLog2, tileRowsLog2 int
	// filterIntra and edgeFilter set enable_filter_intra and
	// enable_intra_edge_filter in the sequence header, for the tests'
	// choosers, and only with choose: rdChooser neither codes filter
	// intra nor keeps UVModes, which the edge filter reads, through its
	// search.
	filterIntra, edgeFilter bool
	// screenContent sets allow_screen_content_tools in the frame header,
	// and intrabc allow_intrabc with it, for the tests' choosers, and
	// only with choose: rdChooser codes neither palettes nor intra block
	// copy.
	screenContent, intrabc bool
	// header, if not nil, changes the segmentation, the delta q and
	// delta lf parameters, the loop filter and the CDEF parameters of
	// the frame header, for the tests' choosers, and only with choose:
	// rdChooser codes none of them.
	header func(*FrameHeader)
	// cdef sets enable_cdef in the sequence header, for the tests'
	// choosers, and only with choose: rdChooser codes no cdef_idx.
	cdef bool
	// txModeSelect sets TX_MODE_SELECT in a frame that is not coded
	// lossless, for the tests' choosers, and only with choose: rdChooser
	// codes every block with the largest transform size it allows.
	txModeSelect bool
	// superresDenom, if not 0, sets enable_superres in the sequence
	// header and codes the frame with use_superres and SuperresDenom
	// superresDenom, from 9 to 16, for the tests: the frame is coded
	// FrameWidth samples wide, and only the first FrameWidth columns of
	// the source are coded, which the upscaling process of Section 7.16
	// widens back to the width of the source. Encode codes no frame with
	// superres.
	superresDenom int
	// restoration, if not nil, sets enable_restoration in the sequence
	// header, for the tests' choosers, and only with choose: rdChooser
	// codes no restoration unit. header sets lr_params() in the frame
	// header, which encode clears in a frame where the syntax codes none,
	// one coded all lossless or that allows intra block copy; then
	// restoration is called with the state of the frame before its tiles
	// are coded, and sets the restoration units of f.lr that read_lr()
	// writes, which are those of RESTORE_NONE until it does.
	restoration func(f *frameState)
	// sb128 sets use_128x128_superblock in the sequence header, for the
	// tests' choosers, and only with choose: rdChooser searches
	// superblocks of 64 × 64 samples.
	sb128 bool
	// filmGrain, if not nil, sets film_grain_params_present in the
	// sequence header and is the film_grain_params() of the frame, for
	// the tests: Encode codes no film grain.
	filmGrain *FilmGrainParams
	// trace, if not nil, records every symbol written, and levels the
	// levels of every transform block whose coefficients are coded.
	trace  *[]int
	levels *[]int32
	// imageSequence is Options.ImageSequence.
	imageSequence bool
}

// source is the image being encoded, as planes of 8-bit samples or of
// 10-bit samples.
type source struct {
	planes        [3]srcPlane
	numPlanes     int
	width, height int
	// bitDepth is the bit depth of the samples, 8 or 10, which the frame
	// is coded at.
	bitDepth int
}

// srcPlane is one plane of a source image: its samples are in pix for a
// source of 8 bits, and in pix16 for one of 10.
type srcPlane struct {
	pix           []uint8
	pix16         []uint16
	stride        int
	width, height int
}

// sample returns the sample at x, y of the plane.
func (p *srcPlane) sample(x, y int) int32 {
	if p.pix16 != nil {
		return int32(p.pix16[y*p.stride+x])
	}
	return int32(p.pix[y*p.stride+x])
}

func newSource(img image.Image) (*source, error) {
	s := source{bitDepth: 8}
	switch m := img.(type) {
	case *image.YCbCr:
		if m.SubsampleRatio != image.YCbCrSubsampleRatio420 {
			return nil, UnsupportedError("chroma subsampling other than 4:2:0")
		}
		r := m.Rect
		s.width, s.height = r.Dx(), r.Dy()
		cw, ch := (s.width+1)>>1, (s.height+1)>>1
		s.numPlanes = 3
		s.planes[0] = srcPlane{pix: m.Y[m.YOffset(r.Min.X, r.Min.Y):], stride: m.YStride, width: s.width, height: s.height}
		co := m.COffset(r.Min.X, r.Min.Y)
		s.planes[1] = srcPlane{pix: m.Cb[co:], stride: m.CStride, width: cw, height: ch}
		s.planes[2] = srcPlane{pix: m.Cr[co:], stride: m.CStride, width: cw, height: ch}
	case *image.Gray:
		r := m.Rect
		s.width, s.height = r.Dx(), r.Dy()
		s.numPlanes = 1
		s.planes[0] = srcPlane{pix: m.Pix[m.PixOffset(r.Min.X, r.Min.Y):], stride: m.Stride, width: s.width, height: s.height}
	default:
		return nil, UnsupportedError("image type other than *image.YCbCr and *image.Gray")
	}
	if err := CheckSize(s.width, s.height); err != nil {
		return nil, err
	}
	return &s, nil
}

// newPlanesSource returns the source of the planes p, as EncodePlanes
// describes.
func newPlanesSource(p *ycbcr.Planes) (*source, error) {
	switch p.BitDepth {
	case 8, 10:
	case 12:
		return nil, UnsupportedError("12-bit samples")
	default:
		return nil, FormatError("bit depth other than 8, 10 and 12")
	}
	if !p.SubsamplingX || !p.SubsamplingY {
		if p.Monochrome {
			return nil, FormatError("monochrome planes without subsampling")
		}
		return nil, UnsupportedError("chroma subsampling other than 4:2:0")
	}
	if err := CheckSize(p.Width, p.Height); err != nil {
		return nil, err
	}
	s := source{bitDepth: p.BitDepth, width: p.Width, height: p.Height, numPlanes: 3}
	s.planes[0] = srcPlane{pix16: p.Y, stride: p.YStride, width: p.Width, height: p.Height}
	if p.Monochrome {
		s.numPlanes = 1
	} else {
		cw, ch := (p.Width+1)>>1, (p.Height+1)>>1
		s.planes[1] = srcPlane{pix16: p.Cb, stride: p.CStride, width: cw, height: ch}
		s.planes[2] = srcPlane{pix16: p.Cr, stride: p.CStride, width: cw, height: ch}
	}
	maxV := uint16(1)<<p.BitDepth - 1
	for i := range s.numPlanes {
		sp := &s.planes[i]
		if sp.stride < sp.width || len(sp.pix16) < sp.width || (len(sp.pix16)-sp.width)/sp.stride < sp.height-1 {
			return nil, FormatError("planes smaller than their dimensions")
		}
		for y := range sp.height {
			for _, v := range sp.pix16[y*sp.stride:][:sp.width] {
				if v > maxV {
					return nil, FormatError("sample out of the range of the bit depth")
				}
			}
		}
	}
	return &s, nil
}

// CheckSize returns an UnsupportedError for a width or height that
// Encode does not encode: below 1, above 65536, or so large that the
// frame Encode reconstructs into, of 2 bytes per sample over whole
// superblocks of 128 × 128 samples, is more bytes than an int counts.
// Nothing from 1 to 65536 is rejected where an int is 64 bits; where it
// is 32 bits, the image has fewer than 2³⁰ samples once its sides are
// rounded up to multiples of 128.
func CheckSize(width, height int) error {
	if width < 1 || height < 1 || width > maxEncodeSize || height > maxEncodeSize {
		return UnsupportedError("image size")
	}
	const sb = 128
	if ((uint64(width)+sb-1)/sb)*((uint64(height)+sb-1)/sb)*sb*sb*2 > math.MaxInt {
		return UnsupportedError("image size larger than an int counts")
	}
	return nil
}

// crop narrows the source to its first width columns, and its chroma
// to as many as cover them.
func (s *source) crop(width int) {
	s.width, s.planes[0].width = width, width
	for p := 1; p < s.numPlanes; p++ {
		s.planes[p].width = (width + 1) >> 1
	}
}

func encode(img image.Image, p encodeParams) (*Encoded, error) {
	src, err := newSource(img)
	if err != nil {
		return nil, err
	}
	return encodeSource(src, p)
}

// encodeSource encodes src with the parameters p.
func encodeSource(src *source, p encodeParams) (*Encoded, error) {
	seq := encoderSequence(src)
	if p.imageSequence {
		seq.StillPicture, seq.ReducedStillPictureHeader = false, false
	}
	seq.ColorConfig.BitDepth = src.bitDepth
	if p.bitDepth != 0 {
		seq.ColorConfig.BitDepth = p.bitDepth
	}
	if p.color != nil {
		p.color.apply(&seq.ColorConfig)
	}
	seq.EnableFilterIntra, seq.EnableIntraEdgeFilter = p.filterIntra, p.edgeFilter
	seq.EnableCDEF = p.cdef
	seq.EnableRestoration = p.restoration != nil
	seq.Use128x128Superblock = p.sb128
	seq.FilmGrainParamsPresent = p.filmGrain != nil
	denom := superresNum
	if p.superresDenom != 0 {
		seq.EnableSuperres, denom = true, p.superresDenom
	}
	hdr := encoderFrameHeader(seq, p.baseQIdx, p.tileColsLog2, p.tileRowsLog2, denom)
	width := src.width
	src.crop(hdr.FrameWidth)
	hdr.AllowScreenContentTools, hdr.AllowIntraBC = p.screenContent || p.intrabc, p.intrabc
	if p.filmGrain != nil {
		hdr.FilmGrain = *p.filmGrain
	}
	if p.header != nil {
		p.header(hdr)
		hdr.Segmentation.derive()
		hdr.deriveLossless()
		hdr.TxMode = TxModeLargest
		if hdr.CodedLossless {
			hdr.TxMode = Only4x4
		}
	}
	if p.txModeSelect && !hdr.CodedLossless {
		hdr.TxMode = TxModeSelect
	}
	if !seq.EnableRestoration || hdr.AllLossless || hdr.AllowIntraBC {
		hdr.LoopRestoration = LoopRestorationParams{}
	}
	f := newFrameState(seq, hdr)
	if p.restoration != nil {
		p.restoration(f)
	}
	var codeTile func(row, col int) []byte
	if p.choose != nil {
		choose := p.choose(src)
		codeTile = func(row, col int) []byte {
			t := newTileCoder(f, row, col)
			t.enc, t.choose, t.trace, t.levels = &symbolEncoder{}, choose, p.trace, p.levels
			t.enc.init(hdr.DisableCDFUpdate)
			t.tile()
			return t.enc.finish()
		}
	} else {
		codeTile = newRDEncoder(src, f, p).tile
	}
	ti := &hdr.TileInfo
	tiles := make([][]byte, 0, ti.NumTiles())
	largest := 0
	for row := range ti.TileRows {
		for col := range ti.TileCols {
			data := codeTile(row, col)
			if len(tiles) < ti.NumTiles()-1 {
				largest = max(largest, len(data))
			}
			tiles = append(tiles, data)
		}
	}
	if ti.NumTiles() > 1 {
		// tile_size_bytes_minus_1 is the fewest bytes that code the size
		// of every tile but the last.
		n := 1
		for n < 4 && uint64(largest-1) >= 1<<(8*n) {
			n++
		}
		if uint64(largest-1) >= 1<<(8*n) {
			return nil, UnsupportedError("tile larger than 4 GiB")
		}
		ti.TileSizeBytes = n
	}
	seqPayload, err := AppendSequenceHeader(nil, seq)
	if err != nil {
		return nil, err
	}
	frameOBU := OBUHeader{Type: OBUFrame}
	payload, err := AppendFrameHeader(nil, seq, frameOBU, hdr, false)
	if err != nil {
		return nil, err
	}
	if payload, err = AppendTileGroup(payload, hdr, 0, tiles, true); err != nil {
		return nil, err
	}
	data := AppendOBU(nil, OBUHeader{Type: OBUSequenceHeader}, seqPayload)
	data = AppendOBU(data, frameOBU, payload)
	e := &Encoded{Sequence: seq, Data: data}
	// The reconstruction is what the decoder outputs, after the filters
	// and the upscaling that a test may turn on; Encode turns none on.
	f.wrapUp()
	switch {
	case p.filmGrain != nil:
		e.Samples = f.output()
	case f.bitDepth == 8:
		e.Reconstruction = f.image(width, src.height)
	default:
		e.Samples = f.planes(width, src.height)
	}
	return e, nil
}

// encoderSequence returns the sequence header that Encode writes for
// src: a reduced still picture header for an 8-bit 4:2:0 or monochrome
// image in profile 0, with every coding tool that the encoder does not
// use disabled, which encodeSource then gives the bit depth of src. The
// colour description is left unspecified, and the range is the full
// range of the samples of image.YCbCr and image.Gray, unless
// Options.Color replaces them.
func encoderSequence(src *source) *SequenceHeader {
	return &SequenceHeader{
		StillPicture:               true,
		ReducedStillPictureHeader:  true,
		OperatingPoints:            []OperatingPoint{{SeqLevelIdx: 31}},
		FrameWidthBits:             max(1, floorLog2(uint32(src.width-1))+1),
		FrameHeightBits:            max(1, floorLog2(uint32(src.height-1))+1),
		MaxFrameWidth:              src.width,
		MaxFrameHeight:             src.height,
		SeqForceScreenContentTools: selectScreenContentTools,
		SeqForceIntegerMV:          selectIntegerMV,
		ColorConfig: ColorConfig{
			BitDepth: 8, MonoChrome: src.numPlanes == 1,
			ColorPrimaries: cpUnspec, TransferCharacteristics: tcUnspec, MatrixCoefficients: mcUnspec,
			ColorRange: true, SubsamplingX: true, SubsamplingY: true,
		},
	}
}

// encoderFrameHeader returns the header of the shown key frame that
// Encode writes for seq, with base_q_idx baseQIdx, the loop filter, CDEF
// and loop restoration off, and TX_MODE_LARGEST, coded with superres
// and SuperresDenom denom unless denom is SUPERRES_NUM, which Encode
// passes, and seq enables superres for any other. Its tiles are uniformly
// spaced, as few as MAX_TILE_WIDTH and MAX_TILE_AREA allow, and
// colsLog2 and rowsLog2 more in each direction, as far as the frame has
// superblocks for them. TileSizeBytes is left for the caller to set.
func encoderFrameHeader(seq *SequenceHeader, baseQIdx uint8, colsLog2, rowsLog2, denom int) *FrameHeader {
	w, h := seq.MaxFrameWidth, seq.MaxFrameHeight
	fw := (w*superresNum + denom/2) / denom
	f := &FrameHeader{
		FrameType: KeyFrame, ShowFrame: true, ErrorResilientMode: true, ForceIntegerMV: true,
		PrimaryRefFrame: primaryRefNone, RefreshFrameFlags: 0xff,
		UpscaledWidth: w, FrameWidth: fw, FrameHeight: h, UseSuperres: denom != superresNum, SuperresDenom: denom,
		RenderWidth: w, RenderHeight: h, MiCols: 2 * ((fw + 7) >> 3), MiRows: 2 * ((h + 7) >> 3),
		DisableFrameEndUpdateCDF: true,
		Quantization:             QuantizationParams{BaseQIdx: baseQIdx},
		LoopFilter:               LoopFilterParams{DeltaEnabled: true, RefDeltas: defaultRefDeltas},
		CDEF:                     CDEFParams{Damping: 3},
		TxMode:                   TxModeLargest,
	}
	f.deriveLossless()
	if f.CodedLossless {
		f.TxMode = Only4x4
	}
	f.uniformTiles(seq, colsLog2, rowsLog2)
	return f
}

// uniformTiles sets the tile info of f, a frame of MiCols × MiRows mode
// info units, to tiles uniformly spaced, as few as MAX_TILE_WIDTH and
// MAX_TILE_AREA allow, and colsLog2 and rowsLog2 more in each direction,
// as far as the frame has superblocks for them. TileSizeBytes is left
// as it is.
func (f *FrameHeader) uniformTiles(seq *SequenceHeader, colsLog2, rowsLog2 int) {
	sbCols, sbRows, sbShift := superblock(seq, f.MiCols, f.MiRows)
	_, _, minLog2TileCols, maxLog2TileCols, maxLog2TileRows, minLog2Tiles := tileLimits(sbCols, sbRows, sbShift)
	t := &f.TileInfo
	t.UniformSpacing = true
	t.TileColsLog2 = min(minLog2TileCols+colsLog2, maxLog2TileCols)
	tileWidthSb := (sbCols + 1<<t.TileColsLog2 - 1) >> t.TileColsLog2
	t.MiColStarts = uniformStarts(sbCols, tileWidthSb, sbShift, f.MiCols)
	t.TileCols = len(t.MiColStarts) - 1
	t.TileRowsLog2 = min(max(minLog2Tiles-t.TileColsLog2, 0)+rowsLog2, maxLog2TileRows)
	tileHeightSb := (sbRows + 1<<t.TileRowsLog2 - 1) >> t.TileRowsLog2
	t.MiRowStarts = uniformStarts(sbRows, tileHeightSb, sbShift, f.MiRows)
	t.TileRows = len(t.MiRowStarts) - 1
}

// image returns the frame f cropped to width × height, at 8 bits, as
// Encoded.Reconstruction holds it.
func (f *frameState) image(width, height int) image.Image {
	r := image.Rect(0, 0, width, height)
	copyPlane := func(dst []uint8, stride int, p *plane, w, h int) {
		for y := range h {
			for x := range w {
				dst[y*stride+x] = uint8(p.pix[y*p.stride+x])
			}
		}
	}
	if f.numPlanes == 1 {
		m := image.NewGray(r)
		copyPlane(m.Pix, m.Stride, &f.cur[0], width, height)
		return m
	}
	m := image.NewYCbCr(r, image.YCbCrSubsampleRatio420)
	cw, ch := (width+1)>>1, (height+1)>>1
	copyPlane(m.Y, m.YStride, &f.cur[0], width, height)
	copyPlane(m.Cb, m.CStride, &f.cur[1], cw, ch)
	copyPlane(m.Cr, m.CStride, &f.cur[2], cw, ch)
	return m
}

// predChooser makes choices that weigh no bits, which EncodeVaried
// quantizes with and the tests compare the encoder's against: it splits
// every block down to target, and gives each block the modes and angle
// deltas whose prediction has the least squared error against src,
// whose samples it scales to the bit depth of the frame, if that is
// larger. It
// quantizes the residual of each transform block, scaled by its
// quantizer matrix if it has one, with the transform type, among those
// the block can code, whose reconstruction has the least squared error,
// and skips a block whose levels are all zero.
type predChooser struct {
	src    *source
	target blockSize
	// choices holds the coefficients chosen for the transform blocks of
	// the current block while it is reconstructed to choose its skip
	// flag, in the order they are chosen, and next is the index of the
	// first that the block's coding has not taken again.
	choices []coeffChoice
	next    int
	// Scratch space for quantize, of a transform block's samples.
	residual, coeffs, levels, recon [64 * 64]int32
}

// coeffChoice is the transform type and the levels chosen for a
// transform block.
type coeffChoice struct {
	typ   txType
	quant []int32
}

func (c *predChooser) partition(_ *tileCoder, _, _ int, bSize blockSize, hasRows, hasCols bool) (partition, bool) {
	switch {
	case numW4[bSize] > numW4[c.target]:
		return partitionSplit, false
	case hasRows && hasCols:
		return partitionNone, false
	case hasCols:
		return partitionHorz, false
	case hasRows:
		return partitionVert, false
	}
	return partitionSplit, false
}

func (c *predChooser) modes(t *tileCoder) {
	b := &t.b
	// Each candidate is predicted as a skipped block.
	b.skip = true
	b.yMode, b.angleDeltaY = c.bestModes(t, 0, 1)
	if b.hasChroma {
		b.uvMode, b.angleDeltaUV = c.bestModes(t, 1, 3)
	}
	// Reconstruct the block with its residuals, to skip it if every
	// level is zero. Its coding takes the same choices again.
	c.choices, c.next = c.choices[:0], 0
	b.skip = false
	t.trial, t.trialNonzero = true, false
	end := 1 + 2*b2i(b.hasChroma)
	t.residual(0, end)
	t.trial = false
	t.clearDecoded(0, end)
	b.skip = !t.trialNonzero
}

// bestModes returns the mode and angle delta of the planes from first
// to before end of the current block whose prediction has the least
// squared error, with chroma from luma excluded. The angle deltas are
// tried where the syntax codes them. It predicts the block with each,
// and leaves CurrFrame holding one of the predictions and blockDecoded
// as it was.
func (c *predChooser) bestModes(t *tileCoder, first, end int) (predMode, int) {
	b := &t.b
	bestMode, bestDelta, bestSSE := dcPred, 0, uint64(1<<64-1)
	for m := dcPred; m <= paethPred; m++ {
		deltas := 0
		if b.miSize >= block8x8 && isDirectional(m) {
			deltas = maxAngleDelta
		}
		for d := -deltas; d <= deltas; d++ {
			if first == 0 {
				b.yMode, b.angleDeltaY = m, d
			} else {
				b.uvMode, b.angleDeltaUV = m, d
			}
			t.residual(first, end)
			t.clearDecoded(first, end)
			var sse uint64
			for p := first; p < end; p++ {
				sse += c.sse(t, p)
			}
			if sse < bestSSE {
				bestMode, bestDelta, bestSSE = m, d, sse
			}
		}
	}
	return bestMode, bestDelta
}

// sse returns the squared error of plane p of the current block in
// CurrFrame against the source, inside the image.
func (c *predChooser) sse(t *tileCoder, p int) uint64 {
	b, f := &t.b, t.f
	subX, subY := f.planeSubsampling(p)
	sp, cp := &c.src.planes[p], &f.cur[p]
	planeSz := subsampledSize[b.miSize][subX][subY]
	x0, y0 := b.miCol>>subX*4, b.miRow>>subY*4
	x1 := min(x0+blockWidth(planeSz), sp.width)
	y1 := min(y0+blockHeight(planeSz), sp.height)
	shift := f.bitDepth - c.src.bitDepth
	var sum uint64
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			d := int(cp.pix[y*cp.stride+x]) - int(sp.sample(x, y))<<shift
			sum += uint64(d * d)
		}
	}
	return sum
}

// quantize returns the transform type, among types, and the levels of
// the transform block whose reconstruction has the least squared error
// against the source inside the image, weighing no bits; of types that
// tie, the first. The residual of the samples outside the image is
// taken as zero. While the block is coded, it returns the choices it
// made while the block was reconstructed to choose its skip flag, which
// are the same, since the block is predicted from the same samples.
func (c *predChooser) quantize(t *tileCoder, p, x, y int, txSz txSize, types []txType, quant []int32) txType {
	w, h := int(txWidth[txSz]), int(txHeight[txSz])
	n := min(w, 32) * min(h, 32)
	if !t.trial && c.next < len(c.choices) {
		ch := &c.choices[c.next]
		c.next++
		copy(quant, ch.quant)
		return ch.typ
	}
	f := t.f
	sp, cp := &c.src.planes[p], &f.cur[p]
	pw, ph := min(w, max(sp.width-x, 0)), min(h, max(sp.height-y, 0))
	res := c.residual[:w*h]
	clear(res)
	shift := f.bitDepth - c.src.bitDepth
	for i := range ph {
		for j := range pw {
			res[i*w+j] = sp.sample(x+j, y+i)<<shift - int32(cp.pix[(y+i)*cp.stride+x+j])
		}
	}
	maxV := int32(1)<<f.bitDepth - 1
	best, bestSSE := types[0], uint64(math.MaxUint64)
	for _, typ := range types {
		forwardTransform(c.coeffs[:], res, txSz, typ, t.b.lossless)
		nonzero := quantize(c.levels[:], c.coeffs[:], txSz, t.dcQ[p], t.acQ[p], qmatrix(f.hdr, p, t.b.segmentID, txSz, typ), f.bitDepth)
		rec := c.recon[:w*h]
		if nonzero {
			t.inverseResidual(rec, c.levels[:], p, txSz, typ)
		} else {
			clear(rec)
		}
		var sse uint64
		for i := range ph {
			for j := range pw {
				pred := int32(cp.pix[(y+i)*cp.stride+x+j])
				d := min(max(pred+rec[i*w+j], 0), maxV) - pred - res[i*w+j]
				sse += uint64(int64(d) * int64(d))
			}
		}
		if sse < bestSSE {
			best, bestSSE = typ, sse
			copy(quant[:n], c.levels[:n])
		}
	}
	if t.trial {
		if len(c.choices) < cap(c.choices) {
			c.choices = c.choices[:len(c.choices)+1]
		} else {
			c.choices = append(c.choices, coeffChoice{})
		}
		ch := &c.choices[len(c.choices)-1]
		ch.typ, ch.quant = best, append(ch.quant[:0], quant[:n]...)
	}
	return best
}
