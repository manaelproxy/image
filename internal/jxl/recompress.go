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
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"

	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxlcontainer"
)

// This file recompresses a JPEG file losslessly (Sneyers et al. 2025,
// Sections 1.1.13 and 2.4.3): the quantised DCT coefficients that
// jpegdata parses are coded as one VarDCT frame, which a decoder renders
// as it would the JPEG file, and the rest of the file as the
// reconstruction data of a 'jbrd' box, which jbrdenc.go writes. The
// frame is laid out as libjxl's encoder lays out the frame of a JPEG file
// (ComputeJPEGTranscodingData and MakeFrameHeader in
// lib/jxl/enc_frame.cc, and lib/jxl/jpeg/enc_jpeg_data.cc), so that its
// decoder writes the JPEG file again from it, and the encoder chooses
// nothing that would change the coefficients:
//
//   - The image is YCbCr, greyscale or RGB as the JPEG file codes it,
//     without XYB, with the chroma subsampling of the file (Sections
//     4.2.2 and 4.2.3), and of 8 bits.
//   - Every varblock is a DCT8 of quantisation 1 (Sections 6.3.2 and
//     6.3.3), whose HF coefficients are those of the JPEG file,
//     transposed, since JPEG XL transposes the DCT.
//   - The quantisation tables of the file are the RAW table of DCT8
//     (Section 6.4.1), and the global scale makes every step that of the
//     JPEG file. The DC coefficients are the LF image.
//   - X and B are not predicted from Y, and there are neither restoration
//     filters nor any other feature of a frame.

// The ICC profile, Exif and XMP of a JPEG file, in its APPn segments.
var (
	iccProfileTag = []byte("ICC_PROFILE\x00")
	exifTag       = []byte("Exif\x00\x00")
	xmpTag        = []byte("http://ns.adobe.com/xap/1.0/\x00")
)

const (
	markerAPP1  = 0xe1
	markerAPP2  = 0xe2
	markerAPP14 = 0xee
	markerAPP0  = 0xe0
	// cflRatioMax bounds the ratio of the quantisation of Y to that of
	// another channel at each position, in units of 2^-11, beyond which
	// libjxl's encoder refuses a JPEG file (kCFLFixedPointRatioMax in
	// lib/jxl/chroma_from_luma.h).
	cflRatioMax = 256<<11 - 1
	// jpegGlobalScale is the global scale of the frame of a JPEG file,
	// which with an LF quantisation and a quantisation of each varblock
	// of 1 leaves the steps those of the quantisation tables
	// (ComputeJPEGTranscodingData).
	jpegGlobalScale = globalScaleDenominator
	// jpegDCTScale is the factor between a DCT coefficient of JPEG of
	// samples of 8 bits and one of JPEG XL of samples from 0 to 1: 8 for
	// the scale of the DCT of T.81 and 255 for the range of the samples
	// (QuantEncoding::RAW in lib/jxl/quant_weights.h).
	jpegDCTScale = 8 * 255
	// maxJPEGDC bounds the magnitude of the DC coefficients that a
	// decoder writes again.
	maxJPEGDC = 2047
)

// jpegMetadata is what the APPn segments of a JPEG file give the image:
// how the reconstruction data marks each, the ICC profile that their
// chunks hold, and the Exif and XMP for the boxes.
type jpegMetadata struct {
	types          []appMarkerType
	icc, exif, xmp []byte
	orientation    uint32
}

// jpegAppMetadata returns the metadata of the APPn segments of j, as
// libjxl's encoder takes it (DetectIccProfile, DetectBlobs,
// SetColorEncodingFromJpegData and SetBlobsFromJpegData in
// lib/jxl/jpeg/enc_jpeg_data.cc, and JxlEncoderAddJPEGFrame in
// lib/jxl/encode.cc):
//
//   - The APP2 segments that hold an ICC profile, whose payload starts with
//     "ICC_PROFILE" and a NUL, the index of the chunk from 1 and the
//     number of chunks, which must be chunks 1 to n of n in the order of
//     the file, as the ICC specification has a JPEG file split a profile.
//     Their concatenation is the profile of the image, which the codestream
//     holds; any other ICC chunk returns an UnsupportedError, a file that
//     libjxl's encoder either rejects or takes as sRGB while it drops the
//     chunks from the reconstruction data.
//   - The first APP1 segment whose payload starts with "Exif" and two NULs,
//     and holds more, whose rest goes in an 'Exif' box after 4 zero
//     bytes, the offset of the TIFF header, and whose orientation is
//     that of the image header.
//   - The first APP1 segment whose payload starts with the namespace of XMP
//     and a NUL, whose rest goes in an 'xml ' box. One that holds no more
//     is kept in the reconstruction data, rather than marked, as libjxl's
//     encoder marks it without writing a box from which its decoder could
//     write it again.
//
// Every other segment is kept in the reconstruction data.
func jpegAppMetadata(j *jpegdata.JPEG) (*jpegMetadata, error) {
	md := &jpegMetadata{types: make([]appMarkerType, len(j.Apps)), orientation: 1}
	markers := appMarkers(j)
	chunks := 0
	total := 0
	for i, app := range j.Apps {
		switch markers[i] {
		case markerAPP2:
			if !bytes.HasPrefix(app, iccProfileTag) {
				continue
			}
			n := len(iccProfileTag)
			if len(app) < n+2 || int(app[n]) != chunks+1 || chunks > 0 && int(app[n+1]) != total {
				return nil, UnsupportedError("ICC profile in JPEG chunks out of order")
			}
			chunks++
			total = int(app[n+1])
			md.types[i] = appICC
			md.icc = append(md.icc, app[n+2:]...)
		case markerAPP1:
			switch {
			case md.exif == nil && len(app) > len(exifTag) && bytes.HasPrefix(app, exifTag):
				md.types[i] = appExif
				md.exif = app[len(exifTag):]
			case md.xmp == nil && len(app) > len(xmpTag) && bytes.HasPrefix(app, xmpTag):
				md.types[i] = appXMP
				md.xmp = app[len(xmpTag):]
			}
		}
	}
	if chunks != total {
		return nil, UnsupportedError(fmt.Sprintf("ICC profile in %d of %d JPEG chunks", chunks, total))
	}
	if chunks > 0 && len(md.icc) == 0 {
		return nil, UnsupportedError("empty ICC profile in JPEG chunks")
	}
	if md.exif != nil {
		md.orientation = exifOrientation(md.exif)
	}
	return md, nil
}

// exifOrientation returns the orientation, 1 to 8, that the Exif exif
// gives in its first IFD (TIFF 6.0, Section 2, and Exif 2.3, Section
// 4.6.4, tag 274), or 1 if it gives none, as libjxl's encoder reads it
// (InterpretExif in lib/jxl/base/exif.h): a TIFF header of either byte
// order, and an entry of type SHORT and count 1 whose value is from 1 to
// 8, the entries being read only while 12 bytes beyond each are in exif.
func exifOrientation(exif []byte) uint32 {
	if len(exif) < 12 {
		return 1
	}
	var order binary.ByteOrder
	switch string(exif[:4]) {
	case "MM\x00\x2a":
		order = binary.BigEndian
	case "II\x2a\x00":
		order = binary.LittleEndian
	default:
		return 1
	}
	offset := uint64(order.Uint32(exif[4:]))
	if uint64(len(exif)) < 12+offset+2 || offset < 8 || offset+2 >= uint64(len(exif)) {
		return 1
	}
	n := int(order.Uint16(exif[offset:]))
	at := int(offset) + 2
	for range n {
		if at+12 >= len(exif) {
			return 1
		}
		if order.Uint16(exif[at:]) == 274 {
			typ, count, v := order.Uint16(exif[at+2:]), order.Uint32(exif[at+4:]), order.Uint16(exif[at+8:])
			if typ == 3 && count == 1 && v >= 1 && v <= 8 {
				return uint32(v)
			}
			return 1
		}
		at += 12
	}
	return 1
}

// jpegColorTransform returns the colour transform of the frame of a JPEG
// file j of three components, as libjxl's encoder chooses it
// (SetColorTransformFromJpegData): none for RGB, which a file without an
// APP0 segment, the JFIF marker, codes when its first Adobe APP14 segment
// has the transform 0, or, without one, when its components are named R,
// G and B; and YCbCr otherwise, a file of one component included.
func jpegColorTransform(j *jpegdata.JPEG) ColorTransform {
	if len(j.Components) != 3 {
		return ColorTransformYCbCr
	}
	for _, m := range j.Markers {
		if m == markerAPP0 {
			return ColorTransformYCbCr
		}
	}
	markers := appMarkers(j)
	for i, app := range j.Apps {
		if markers[i] == markerAPP14 && len(app) == 12 && string(app[:5]) == "Adobe" {
			if app[11] == 0 {
				return ColorTransformNone
			}
			return ColorTransformYCbCr
		}
	}
	c := j.Components
	if c[0].ID == 'R' && c[1].ID == 'G' && c[2].ID == 'B' {
		return ColorTransformNone
	}
	return ColorTransformYCbCr
}

// jpegChannels returns the component of j whose coefficients each
// channel of the frame codes, as libjxl's encoder maps them (JpegOrder in
// lib/jxl/frame_header.h): Cb, Y and Cr for YCbCr, R, G and B for RGB,
// and the one component as Y of a greyscale file, whose other channels
// are 0, which -1 marks.
func jpegChannels(j *jpegdata.JPEG, ct ColorTransform) [3]int {
	switch {
	case len(j.Components) == 1:
		return [3]int{-1, 0, -1}
	case ct == ColorTransformNone:
		return [3]int{0, 1, 2}
	}
	return [3]int{1, 0, 2}
}

// jpegChromaSubsampling returns the chroma subsampling of the frame of
// j, the mode of each channel that gives the sampling factors of its
// component, of the component of a greyscale file for every channel
// (SetChromaSubsamplingFromJpegData and YCbCrChromaSubsampling::Set in
// lib/jxl/frame_header.h). It returns an UnsupportedError for sampling
// factors that no mode gives, which JPEG XL does not code (Section
// 4.2.3), and for an RGB file of sampling factors other than 1×1, since
// the frame header of a frame other than YCbCr codes no chroma
// subsampling (Section 4.2.2), which libjxl's encoder rejects
// (MakeFrameHeader in lib/jxl/enc_frame.cc).
func jpegChromaSubsampling(j *jpegdata.JPEG, ct ColorTransform, comps [3]int) (ChromaSubsampling, error) {
	var cs ChromaSubsampling
	for ch := range cs {
		c := &j.Components[max(comps[ch], 0)]
		mode := -1
		for m := range modeHShift {
			if 1<<modeHShift[m] == c.H && 1<<modeVShift[m] == c.V {
				mode = m
			}
		}
		if mode < 0 {
			return cs, UnsupportedError(fmt.Sprintf("JPEG sampling factors %d×%d", c.H, c.V))
		}
		cs[ch] = uint32(mode)
	}
	if ct != ColorTransformYCbCr && (cs.MaxHShift() != 0 || cs.MaxVShift() != 0) {
		return cs, UnsupportedError("RGB JPEG file of sampling factors other than 1×1")
	}
	return cs, nil
}

// encodeJPEG returns the codestream of the recompressed JPEG file j, the
// level it needs, and the boxes that go before it: the reconstruction
// data and the Exif and XMP of the file. It returns an UnsupportedError
// for a file that JPEG XL cannot recompress, and an error for a JPEG
// that does not describe a file, which jpegdata.Decode does not return.
// The colour correlation of the frame is written out; defaultCorrelation,
// which only the interop tests set, codes its default instead, which
// predicts B from Y.
func encodeJPEG(j *jpegdata.JPEG, defaultCorrelation bool) ([]byte, int, []jxlcontainer.Box, error) {
	if n := len(j.Components); n != 1 && n != 3 {
		return nil, 0, nil, UnsupportedError(fmt.Sprintf("JPEG file of %d components", n))
	}
	if j.Width < 1 || j.Height < 1 {
		return nil, 0, nil, errors.New("jxl: JPEG frame of no pixels")
	}
	md, err := jpegAppMetadata(j)
	if err != nil {
		return nil, 0, nil, err
	}
	ct := jpegColorTransform(j)
	comps := jpegChannels(j, ct)
	cs, err := jpegChromaSubsampling(j, ct, comps)
	if err != nil {
		return nil, 0, nil, err
	}
	jbrd, err := writeJPEGReconstruction(j, md.types)
	if err != nil {
		return nil, 0, nil, err
	}

	h := &Headers{
		Size: Dimensions{Width: uint32(j.Width), Height: uint32(j.Height)},
		Metadata: ImageMetadata{
			Orientation: md.orientation,
			BitDepth:    BitDepth{BitsPerSample: 8},
			Color:       defaultColorEncoding,
			ToneMapping: defaultToneMapping,
		},
	}
	m := &h.Metadata
	if len(j.Components) == 1 {
		m.Color.ColorSpace = Gray
	}
	if md.icc != nil {
		// The colour space is that of the profile, which libjxl's
		// encoder reads from it (ColorEncoding::SetICC).
		if len(md.icc) < 20 {
			return nil, 0, nil, UnsupportedError("ICC profile of a JPEG file too short for its header")
		}
		switch string(md.icc[16:20]) {
		case "GRAY":
			m.Color.ColorSpace = Gray
		case "RGB ":
			m.Color.ColorSpace = RGB
		default:
			return nil, 0, nil, UnsupportedError(fmt.Sprintf("ICC profile of the colour space %q in a JPEG file", md.icc[16:20]))
		}
		m.Color.WantICC = true
		h.ICC = md.icc
	}

	f := losslessFrameHeader(m, h.Size, 1)
	f.Encoding = VarDCT
	f.ColorTransform = ct
	f.ChromaSubsampling = cs
	f.XQMScale, f.BQMScale = 2, 2
	if !cs.Is444() {
		// libjxl's encoder smooths the LF image of a frame of 4:4:4 only
		// (MakeFrameHeader).
		f.Flags |= FlagSkipAdaptiveLFSmoothing
	}
	d := f.dimensions()
	for ch, c := range comps {
		if c < 0 {
			continue
		}
		jc := &j.Components[c]
		if jc.BlocksX != int(d.BlocksX>>cs.HShift(ch)) || jc.BlocksY != int(d.BlocksY>>cs.VShift(ch)) || len(jc.Coeffs) != 64*jc.BlocksX*jc.BlocksY {
			return nil, 0, nil, errors.New("jxl: JPEG component of blocks that do not cover its frame")
		}
		// libjxl's decoder writes a DC coefficient within ±2047 only
		// (DecodeACVarBlock in lib/jxl/dec_group.cc), which every file of
		// samples of 8 bits holds, but which the differences of a file
		// that is not one may pass.
		for b := 0; b < len(jc.Coeffs); b += 64 {
			if dc := jc.Coeffs[b]; dc < -maxJPEGDC || dc > maxJPEGDC {
				return nil, 0, nil, UnsupportedError(fmt.Sprintf("JPEG DC coefficient %d", dc))
			}
		}
	}
	tables, err := jpegQuantTables(j, comps)
	if err != nil {
		return nil, 0, nil, err
	}
	raw := &rawQuantTable{}
	largest := uint16(0)
	for ch, t := range tables {
		for k, v := range t {
			// JPEG XL transposes the DCT (ComputeJPEGTranscodingData).
			raw.weights[ch][k%8*8+k/8] = int32(v)
			largest = max(largest, v)
		}
	}
	// A weight beyond what 16 bits hold signed leaves Modular buffers of
	// 16 bits, and level 5, to the decoders that need them.
	m.Modular16BitBuffers = largest <= math.MaxInt16
	level := encodedLevel(h)
	if uint64(j.Width)*uint64(j.Height) > level5.maxPixels {
		level = 10
	}

	var w bitWriter
	w.u(8, uint64(signature[0]))
	w.u(8, uint64(signature[1]))
	w.size(h.Size)
	w.metadata(*m)
	w.transform(CustomTransformData{}, false)
	if m.Color.WantICC {
		if err := writeICC(&w, h.ICC); err != nil {
			return nil, 0, nil, err
		}
	}
	w.pad()

	bc := jpegBlockContexts(len(j.Components) == 1)
	lf := jpegLFSections(j, &d, cs, ct, comps, &tables, &bc, defaultCorrelation)
	groups := jpegHFGroups(j, &d, cs, comps)
	hf, err := encodeHF(groups, &d, cs, &bc, raw)
	if err != nil {
		return nil, 0, nil, err
	}
	if err := writeFrameSections(&w, &f, m, h.Size, append(lf, hf...)); err != nil {
		return nil, 0, nil, err
	}

	boxes := []jxlcontainer.Box{{Type: jxlcontainer.TypeJPEGReconstruction, Data: jbrd}}
	if md.exif != nil {
		boxes = append(boxes, jxlcontainer.Box{Type: jxlcontainer.TypeExif, Data: append(make([]byte, 4), md.exif...)})
	}
	if md.xmp != nil {
		boxes = append(boxes, jxlcontainer.Box{Type: jxlcontainer.TypeXML, Data: md.xmp})
	}
	return w.b, level, boxes, nil
}

// jpegQuantTables returns the quantisation table, in natural order, of
// the component of each channel of the frame of j, comps, that of the one
// component for every channel of a greyscale file. It returns an
// UnsupportedError for tables whose ratios libjxl's encoder refuses
// (ComputeJPEGTranscodingData): a weight of Y more than 256 times that of
// another channel at the same position, less a unit of 2^-11.
func jpegQuantTables(j *jpegdata.JPEG, comps [3]int) ([3][64]uint16, error) {
	var tables [3][64]uint16
	for ch, c := range comps {
		jc := &j.Components[max(c, 0)]
		found := false
		for _, seg := range j.QuantTables {
			for _, t := range seg {
				if !found && t.Tq == jc.Tq {
					tables[ch] = t.Values
					found = true
				}
			}
		}
		if !found {
			return tables, UnsupportedError("JPEG component without its quantisation table")
		}
	}
	for ch := range tables {
		for k := range tables[ch] {
			if int64(tables[1][k])<<11/int64(tables[ch][k]) > cflRatioMax {
				return tables, UnsupportedError("JPEG quantisation tables of too large a ratio")
			}
		}
	}
	return tables, nil
}

// jpegLFSections returns LfGlobal and the LF groups of the frame of j of
// layout d, chroma subsampling cs and colour transform ct, whose channels
// code the components comps, and whose quantisation tables are tables:
// what writeLFGroup writes of an LF image of the DC coefficients of the
// file, of a varblock of quantisation 1 at each block, and of colour
// factors of 0. The DC coefficients of RGB are offset by 1024 divided
// by their step, which the decoder of a frame without YCbCr takes away
// (ComputeJPEGTranscodingData).
func jpegLFSections(j *jpegdata.JPEG, d *FrameDimensions, cs ChromaSubsampling, ct ColorTransform, comps [3]int, tables *[3][64]uint16, bc *blockContextMap, defaultCorrelation bool) []*bitWriter {
	global := new(bitWriter)
	// The dequantisation factors of the LF image, the steps of the DC
	// coefficients in samples from 0 to 1, in binary16 with the bits
	// beyond its precision dropped, as libjxl's encoder writes them
	// (DequantMatricesSetCustomDC and DequantMatricesEncodeDC in
	// lib/jxl/enc_quant_weights.cc).
	global.bool(false)
	for _, t := range tables {
		step := 1 / (float32(jpegDCTScale) / float32(t[0]))
		global.u(16, uint64(f16Truncated(step*128)))
	}
	global.u32(globalScaleDist, jpegGlobalScale)
	global.u32(quantLFDist, 1)
	bc.write(global)
	// A colour correlation that predicts neither X nor B from Y, written
	// out: libjxl's decoder takes the default to predict B from Y in any
	// frame (ColorCorrelationMap::Create in lib/jxl/passes_state.cc), and
	// rejects such a frame as the recompression of a JPEG file
	// (ColorCorrelation::IsJPEGCompatible). The default is coded instead
	// if defaultCorrelation is true.
	global.bool(defaultCorrelation)
	if !defaultCorrelation {
		global.u32(colorFactorDist, defaultColorFactor)
		global.u(16, 0) // base correlation of X, 0 in binary16
		global.u(16, 0) // base correlation of B
		global.u(8, 128)
		global.u(8, 128)
	}
	extra, _ := encodeExtraChannels(nil, d, 8)
	global.append(extra)

	var lf [3]Channel
	for ch := range lf {
		w, h := int(d.BlocksX>>cs.HShift(ch)), int(d.BlocksY>>cs.VShift(ch))
		lf[ch] = Channel{Width: w, Height: h, Pix: make([]int32, w*h)}
		if comps[ch] < 0 {
			continue
		}
		offset := int32(0)
		if ct != ColorTransformYCbCr {
			offset = 1024 / int32(tables[ch][0])
		}
		jc := &j.Components[comps[ch]]
		for b := range lf[ch].Pix {
			lf[ch].Pix[b] = int32(jc.Coeffs[64*b]) + offset
		}
	}
	types := make([]TransformType, int(d.BlocksX)*int(d.BlocksY))
	tilesX := (int(d.BlocksX) + colorTileBlocks - 1) / colorTileBlocks
	tilesY := (int(d.BlocksY) + colorTileBlocks - 1) / colorTileBlocks
	tiles := &colorTiles{tilesX: tilesX, x: make([]int32, tilesX*tilesY), b: make([]int32, tilesX*tilesY)}
	sections := []*bitWriter{global}
	for i := range int(d.NumLFGroups()) {
		w := new(bitWriter)
		writeLFGroup(w, d, cs, i, &lf, types, tiles, 1)
		sections = append(sections, w)
	}
	return sections
}

// jpegHFGroups returns the groups of the frame of j of layout d and chroma
// subsampling cs, whose channels code the components comps: a varblock
// DCT8 of quantisation 1 at each block, and the AC coefficients of the
// block of each channel that codes it, transposed, those of a channel of
// no component 0.
func jpegHFGroups(j *jpegdata.JPEG, d *FrameDimensions, cs ChromaSubsampling, comps [3]int) []HFGroup {
	gb := int(d.GroupDim) / 8
	groups := make([]HFGroup, d.NumGroups())
	for i := range groups {
		g := &groups[i]
		g.X0, g.Y0 = i%int(d.GroupsX)*gb, i/int(d.GroupsX)*gb
		g.Width = min(gb, int(d.BlocksX)-g.X0)
		g.Height = min(gb, int(d.BlocksY)-g.Y0)
		for y := g.Y0; y < g.Y0+g.Height; y++ {
			for x := g.X0; x < g.X0+g.Width; x++ {
				g.Varblocks = append(g.Varblocks, Varblock{X: x, Y: y, Type: DCT8, Quant: 1})
			}
		}
		for ch := range g.Coeffs {
			hs, vs := cs.HShift(ch), cs.VShift(ch)
			n := 0
			for _, v := range g.Varblocks {
				if codes(cs, ch, v) {
					n++
				}
			}
			coeffs := make([]int32, 64*n)
			g.Coeffs[ch] = coeffs
			if comps[ch] < 0 {
				continue
			}
			jc := &j.Components[comps[ch]]
			at := 0
			for _, v := range g.Varblocks {
				if !codes(cs, ch, v) {
					continue
				}
				block := jc.Coeffs[64*((v.Y>>vs)*jc.BlocksX+v.X>>hs):][:64]
				for k := 1; k < 64; k++ {
					coeffs[at+k%8*8+k/8] = int32(block[k])
				}
				at += 64
			}
		}
	}
	return groups
}

// jpegBlockContexts returns the block context map of the frame of a JPEG
// file: one context for each channel that codes a component, whatever
// the order, the quantisation and the LF samples of a block, rather than
// the default map, which shares one context between X and B (Sneyers et
// al. 2025, Section 6.4.4), and one context for every channel of a
// greyscale file, of whose channels only Y codes any coefficient. The
// contexts are fixed, as the encoder chooses none of them from the
// statistics of the file: every block of the frame is a DCT8 of the same
// quantisation, so the default would separate nothing but the channels,
// and two of them less than this. Fewer contexts leave the HF contexts
// of a block context in fewer groups of the contexts that groupContexts
// makes, as the contexts of a channel that codes nothing take none.
func jpegBlockContexts(gray bool) blockContextMap {
	m := make([]uint8, 3*numOrders)
	if gray {
		return blockContextMap{contextMap: m, numContexts: 1, numLFContexts: 1}
	}
	for i := range m {
		m[i] = uint8(i / numOrders)
	}
	return blockContextMap{contextMap: m, numContexts: 3, numLFContexts: 1}
}

// write writes the block context map bc, which has neither thresholds of
// the LF samples nor of the quantisation, as readVarDCT reads it.
func (bc *blockContextMap) write(w *bitWriter) {
	w.bool(false)
	for range 3 {
		w.u(4, 0)
	}
	w.u(4, 0)
	writeContextMap(w, bc.contextMap, bc.numContexts)
}

// rawQuantTable is a RAW quantisation table of DCT8 (Sneyers et al.
// 2025, Section 6.4.1): the weight of each coefficient of each channel,
// row by row of the transposed DCT, with the denominator of a JPEG file.
type rawQuantTable struct {
	weights [3][64]int32
}

// write writes the table as readQuantTables reads it in a frame of layout
// d: the mode, the denominator 1/2040 in binary16 with the bits beyond
// its precision dropped, and a Modular stream of the weights of each
// channel, an 8 × 8 channel of the transposed table, as libjxl's encoder
// writes a RAW table (ModularFrameEncoder::EncodeQuantTable in
// lib/jxl/enc_modular.cc).
func (t *rawQuantTable) write(w *bitWriter, d *FrameDimensions) {
	w.u(3, quantRAW)
	w.u(16, uint64(f16Truncated(1/float32(jpegDCTScale))))
	chans := make([]Channel, 3)
	largest := int32(1)
	for c := range chans {
		chans[c] = Channel{Width: 8, Height: 8, Pix: append([]int32(nil), t.weights[c][:]...)}
		for _, v := range t.weights[c] {
			largest = max(largest, v)
		}
	}
	stream := &transformed{stream: int32(d.quantTableStream(0)), bits: uint32(bits.Len32(uint32(largest))), chans: chans, index: make([]bool, 3)}
	w.append(stream.writeBest())
}
