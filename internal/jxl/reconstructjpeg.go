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
	"errors"
	"fmt"
	"io"
	"math"

	"manael.org/x/image/internal/brotli"
	"manael.org/x/image/internal/jpegdata"
	"manael.org/x/image/internal/jxlcontainer"
)

// This file completes the JPEG file that the reconstruction data of a
// 'jbrd' box describe from the rest of the JPEG XL file (Sneyers et al.
// 2025, Sections 1.1.13 and 2.4.3): the quantised DCT coefficients and
// the quantisation tables from the VarDCT frame of the codestream, as
// libjxl's decoder takes them when it decodes to a JPEG file
// (FrameDecoder::InitFrameOutput and ProcessACGlobal in
// lib/jxl/dec_frame.cc, DecodeGlobalDCInfo and DecodeGroupImpl in
// lib/jxl/dec_group.cc), and the ICC profile, the Exif and the XMP from
// the codestream and the metadata boxes (SetJPEGDataFromICC in
// lib/jxl/jpeg/jpeg_data.cc, DecodeJPEGData in
// lib/jxl/jpeg/dec_jpeg_data.cc and JxlToJpegDecoder in
// lib/jxl/decode_to_jpeg.cc).

const (
	// maxJPEGDimension bounds the width and the height of the frame of a
	// JPEG file (jpeg::kMaxDimPixels in libjxl's lib/jxl/jpeg/jpeg_data.h,
	// the 16 bits of the frame header of T.81, Section B.2.2).
	maxJPEGDimension = 1<<16 - 1
	// maxJPEGCoefficient bounds the magnitude of the DCT coefficients that
	// libjxl's decoder writes to a JPEG file (kJpegDctMax in
	// DecodeGroupImpl).
	maxJPEGCoefficient = 4095
	// cflPrecision is the number of fractional bits of the fixed-point
	// prediction of chroma from luma of a JPEG file
	// (kCFLFixedPointPrecision in lib/jxl/chroma_from_luma.h).
	cflPrecision = 11
	// jpegQuantDenTolerance is how far the denominator of the RAW table of
	// a JPEG file may be from 1/2040 (ProcessACGlobal).
	jpegQuantDenTolerance = 1e-8
)

// jpegFrame returns the frame of codestream, of headers h and the given
// level, that holds the coefficients of a JPEG file: the one frame of the
// codestream, besides a preview frame, which is skipped. It returns the
// errors of ParseFrame, and those of checkJPEGFrame for the frame.
func jpegFrame(codestream []byte, h *Headers, level int) (*Frame, error) {
	offset := h.Len
	for {
		fr, err := ParseFrame(codestream, offset, h, level)
		if err != nil {
			return nil, err
		}
		if fr.Preview {
			offset = fr.End
			continue
		}
		return fr, checkJPEGFrame(h, fr)
	}
}

// checkJPEGFrame returns a FormatError for a frame fr, of an image of
// headers h, that cannot be that of a JPEG file: a frame that is not the
// only one, not VarDCT, XYB, upsampled, cropped, that uses an LF frame,
// or that is wider or taller than a JPEG file can be. libjxl's decoder
// rejects one of several frames, of Modular or XYB, or too large
// (FrameDecoder::InitFrameOutput in lib/jxl/dec_frame.cc); it takes the
// others as a JPEG file of the size of the frame, which a file that cjxl
// writes does not have.
func checkJPEGFrame(h *Headers, fr *Frame) error {
	f, d := &fr.Header, &fr.Dimensions
	switch {
	case f.Type != RegularFrame || !f.IsLast:
		return FormatError("JPEG reconstruction data for a codestream of several frames")
	case f.Encoding != VarDCT:
		return FormatError("JPEG reconstruction data for a Modular frame")
	case h.Metadata.XYBEncoded || f.ColorTransform == ColorTransformXYB:
		return FormatError("JPEG reconstruction data for an XYB frame")
	case f.Upsampling != 1 || f.Flags&FlagUseLFFrame != 0:
		return FormatError("JPEG reconstruction data for a frame upsampled or of an LF frame")
	case f.CustomSizeOrOrigin && (f.X0 != 0 || f.Y0 != 0) || d.Width != h.Size.Width || d.Height != h.Size.Height:
		return FormatError("JPEG reconstruction data for a cropped frame")
	case d.Width > maxJPEGDimension || d.Height > maxJPEGDimension:
		return FormatError(fmt.Sprintf("JPEG reconstruction data for a frame of %d×%d", d.Width, d.Height))
	}
	return nil
}

// readFrame completes the components and the quantisation tables of the
// JPEG that rec describes from the VarDCT frame fr of codestream, of
// headers h, which jpegFrame returned. Each component takes the
// coefficients of the channel of the frame that codes it (JpegOrder in
// libjxl's lib/jxl/frame_header.h), Y for a greyscale file, at the
// sampling factors that the chroma subsampling of the channel gives and
// its number of blocks: its DC coefficients from the quantised LF image,
// less 1024 divided by their step in a frame without YCbCr, and its AC
// coefficients from the quantised HF coefficients, transposed, as JPEG XL
// transposes the DCT; in a frame that does not subsample chroma, those of
// X and B add Y times the factor of their tile, in fixed point. The
// values of each quantisation table are those of the RAW table of DCT8
// of the channel of a component that uses it, transposed, and those of a
// table that no component uses those of the table before it.
//
// It returns a FormatError for a frame that cannot be the one that rec
// describes: a colour correlation other than none, written out, a
// quantisation table of DCT8 that is not RAW, of the denominator 1/2040
// and of weights below 65536, a varblock other than DCT8, two channels
// that give one table different values, and a coefficient beyond ±4095.
// A DC coefficient beyond ±2047 is clamped, as libjxl's decoder clamps
// it. The coefficients that it allocates, 128 bytes for each block of
// each component, are bounded by the size of the frame, besides what
// DecodeLF and DecodeHF allocate.
func (rec *jpegReconstruction) readFrame(codestream []byte, h *Headers, fr *Frame) error {
	lf, err := decodeLF(codestream, h, fr, nil, true, nil)
	if err != nil {
		return err
	}
	hf, err := DecodeHF(codestream, h, fr, lf)
	if err != nil {
		return err
	}
	return rec.fromFrame(fr, lf, hf)
}

// fromFrame completes the JPEG of rec as readFrame describes, from the
// VarDCT frame fr, whose LF groups lf holds with their quantised LF
// images, and whose groups hf holds.
func (rec *jpegReconstruction) fromFrame(fr *Frame, lf *LF, hf *HF) error {
	// libjxl's decoder decodes a JPEG file only from a frame that predicts
	// neither X nor B from Y but by the factors of the tiles
	// (ColorCorrelation::IsJPEGCompatible in lib/jxl/chroma_from_luma.h),
	// of which the default predicts B from Y.
	if c := &lf.cfl; c.allDefault || c.colorFactor != defaultColorFactor || c.baseX != 0 || c.baseB != 0 || c.yToXLF != 0 || c.yToBLF != 0 {
		return FormatError("JPEG reconstruction data for a frame of a colour correlation")
	}
	q := &hf.quantTables[0]
	if q.mode != quantRAW || math.Abs(float64(q.rawDen-1/float32(jpegDCTScale))) > jpegQuantDenTolerance {
		return FormatError("JPEG reconstruction data for a frame of a quantisation table of DCT8 other than RAW of 1/2040")
	}
	raw := q.raw
	for _, v := range raw {
		if v >= 1<<16 {
			return FormatError(fmt.Sprintf("JPEG quantisation value %d", v))
		}
	}

	j := rec.j
	f, d := &fr.Header, &fr.Dimensions
	cs := f.ChromaSubsampling
	comps := jpegChannels(j, f.ColorTransform)
	if err := rec.quantValues(raw, comps); err != nil {
		return err
	}
	for ch, k := range comps {
		if k < 0 {
			continue
		}
		c := &j.Components[k]
		c.H, c.V = 1<<modeHShift[cs[ch]], 1<<modeVShift[cs[ch]]
		c.BlocksX, c.BlocksY = int(d.BlocksX>>cs.HShift(ch)), int(d.BlocksY>>cs.VShift(ch))
		c.Coeffs = make([]int16, 64*c.BlocksX*c.BlocksY)
	}

	// The offset of the DC coefficients of each channel, and the ratio of
	// the step of Y to that of each channel at each position, in natural
	// order, in fixed point.
	var dcOffset [3]int32
	var ratio [3][64]int32
	for ch := range 3 {
		if f.ColorTransform == ColorTransformNone {
			dcOffset[ch] = 1024 / raw[64*ch]
		}
		for i := range 64 {
			ratio[ch][i%8*8+i/8] = (1 << cflPrecision) * raw[64+i] / raw[64*ch+i]
		}
	}
	cfl := cs.Is444() && len(j.Components) == 3
	gd := int(d.GroupDim)
	var y [64]int32
	for gi := range hf.Groups {
		g := &hf.Groups[gi]
		var at [3]int
		for _, v := range g.Varblocks {
			if v.Type != DCT8 {
				return FormatError("JPEG reconstruction data for a frame of varblocks other than DCT8")
			}
			lg := &lf.Groups[v.Y/gd*int(d.LFGroupsX)+v.X/gd]
			tile := (v.Y-lg.Y0)/colorTileBlocks*lg.TilesX + (v.X-lg.X0)/colorTileBlocks
			for _, ch := range hfChannels {
				if !codes(cs, ch, v) {
					continue
				}
				coeffs := g.Coeffs[ch][at[ch] : at[ch]+64]
				at[ch] += 64
				k := comps[ch]
				if k < 0 {
					continue
				}
				c := &j.Components[k]
				hs, vs := cs.HShift(ch), cs.VShift(ch)
				out := c.Coeffs[64*((v.Y>>vs)*c.BlocksX+v.X>>hs):][:64]
				// The factor of the tile in fixed point
				// (ColorCorrelation::RatioJPEG), and the coefficients, each
				// with Y times the factor times the ratio of the steps
				// added in X and B, rounded, in 32 bits that wrap, and
				// saturated to 16 bits, as DecodeGroupImpl computes them.
				var scale int32
				if cfl && ch != 1 {
					factor := lg.YToX[tile]
					if ch == 2 {
						factor = lg.YToB[tile]
					}
					scale = int32(factor) * (1 << cflPrecision) / defaultColorFactor
				}
				const round = 1 << (cflPrecision - 1)
				for n := range out {
					x := coeffs[n%8*8+n/8]
					switch {
					case ch == 1:
						y[n] = x
					case cfl:
						x += (y[n]*((ratio[ch][n]*scale+round)>>cflPrecision) + round) >> cflPrecision
					}
					out[n] = int16(min(max(x, math.MinInt16), math.MaxInt16))
				}
				// The DC coefficient, from the quantised LF sample of the
				// block, divided by its extra precision, less the offset,
				// clamped and truncated to an integer as DecodeGroupImpl
				// takes it from the LF image that the decoder of a JPEG file
				// does not dequantise (DecodeGlobalDCInfo in
				// lib/jxl/dec_frame.cc).
				w := lg.Width >> hs
				lfq := lg.quantLF[ch][((v.Y-lg.Y0)>>vs)*w+(v.X-lg.X0)>>hs]
				dc := float32(float32(lfq)*(1/float32(uint32(1)<<lg.lfShift))) - float32(dcOffset[ch])
				out[0] = int16(min(max(dc, -maxJPEGDC), maxJPEGDC))
				for _, x := range out {
					if x < -maxJPEGCoefficient || x > maxJPEGCoefficient {
						return FormatError(fmt.Sprintf("JPEG DCT coefficient %d", x))
					}
				}
			}
		}
	}
	return nil
}

// quantValues sets the values of the quantisation tables of rec.j from
// raw, the weights of the RAW table of DCT8 of each channel, row by row of
// the transposed DCT, for the components comps of the channels: those of
// the channel of each component, Y for a greyscale file, for the table
// that the component uses, and for a table that no component uses those
// of the table before it (ProcessACGlobal in libjxl's
// lib/jxl/dec_frame.cc). It returns a FormatError for two channels that
// give one table different values.
func (rec *jpegReconstruction) quantValues(raw []int32, comps [3]int) error {
	var tables []*jpegdata.QuantTable
	for _, seg := range rec.j.QuantTables {
		for i := range seg {
			tables = append(tables, &seg[i])
		}
	}
	set := make([]bool, len(tables))
	for ch, k := range comps {
		if k < 0 {
			continue
		}
		var v [64]uint16
		for x := range 8 {
			for y := range 8 {
				v[x*8+y] = uint16(raw[64*ch+y*8+x])
			}
		}
		t := rec.quantIndex[k]
		if set[t] && tables[t].Values != v {
			return FormatError("JPEG quantisation table of two components that the frame gives different values")
		}
		tables[t].Values, set[t] = v, true
	}
	for i, t := range tables {
		if !set[i] {
			// readReconstructionFields checks that the first is used.
			t.Values = tables[i-1].Values
		}
	}
	return nil
}

// readMetadata writes the APPn segments of rec that a decoder writes
// from the rest of the file: those of the ICC profile from icc, the
// profile of the codestream, and the Exif and the XMP from the first
// 'Exif' and the first 'xml ' box of boxes, either of which may be
// compressed in a 'brob' box (DecodeJPEGData in
// lib/jxl/jpeg/dec_jpeg_data.cc, SetJPEGDataFromICC in
// lib/jxl/jpeg/jpeg_data.cc and JxlToJpegDecoder in
// lib/jxl/decode_to_jpeg.cc):
//
//   - Each segment of the ICC profile is APP2, "ICC_PROFILE" and a NUL,
//     its number from 1 and the number of them, each a byte, and its
//     share of the profile, in order, of the size that the
//     reconstruction data give it, the shares together the whole profile,
//     unless they are all empty.
//   - The segment of the Exif, of which there is at most one, is APP1,
//     "Exif" and two NULs, and the payload of the box less its first 4
//     bytes, the offset of the TIFF header, which the box must hold as
//     many bytes of as the segment.
//   - The segment of the XMP, of which there is at most one, is APP1, the
//     namespace of XMP and a NUL, and the payload of the box, of the size
//     of the segment.
//
// It returns a FormatError for segments too short for their tags,
// shares of the profile that are not the whole of it, more than one Exif
// or XMP, and a box that is missing, or that holds or decompresses to
// another size, and an UnsupportedError for shares of the profile of an
// image that has none, which libjxl's decoder writes from the profile that
// it makes of the colour encoding. A segment is allocated once the size
// of what fills it is checked.
func (rec *jpegReconstruction) readMetadata(icc []byte, boxes []jxlcontainer.Box) error {
	j := rec.j
	var numExif, numXMP, iccSize int
	for i, t := range rec.types {
		n := rec.appSizes[i]
		switch t {
		case appICC:
			if n < 3+len(iccProfileTag)+2 {
				return FormatError("ICC profile segment of JPEG reconstruction data too short for its tag")
			}
			iccSize += n - 3 - len(iccProfileTag) - 2
		case appExif:
			numExif++
			if n < 3+len(exifTag) {
				return FormatError("Exif segment of JPEG reconstruction data too short for its tag")
			}
		case appXMP:
			numXMP++
			if n < 3+len(xmpTag) {
				return FormatError("XMP segment of JPEG reconstruction data too short for its tag")
			}
		}
	}
	switch {
	case iccSize != 0 && icc == nil:
		return UnsupportedError("JPEG reconstruction data of an ICC profile for an image of none")
	case iccSize != 0 && iccSize != len(icc):
		return FormatError(fmt.Sprintf("JPEG reconstruction data of %d bytes of an ICC profile of %d", iccSize, len(icc)))
	case numExif > 1 || numXMP > 1:
		return FormatError("JPEG reconstruction data of more than one Exif or XMP")
	}

	var exif, xmp []byte
	var err error
	chunks, chunk := 0, 0
	for _, t := range rec.types {
		if t == appICC {
			chunks++
		}
	}
	for i, t := range rec.types {
		n := rec.appSizes[i] - 3
		switch t {
		case appICC:
			chunk++
			p := make([]byte, 0, n)
			p = append(append(p, iccProfileTag...), byte(chunk), byte(chunks))
			share := n - len(p)
			p = append(p, icc[:share]...)
			icc = icc[share:]
			j.Apps[i] = p
		case appExif:
			// The box holds the offset of the TIFF header first.
			if exif, err = metadataBox(boxes, jxlcontainer.TypeExif, n-len(exifTag)+4, "Exif"); err != nil {
				return err
			}
			j.Apps[i] = append(append(make([]byte, 0, n), exifTag...), exif[4:]...)
		case appXMP:
			if xmp, err = metadataBox(boxes, jxlcontainer.TypeXML, n-len(xmpTag), "XMP"); err != nil {
				return err
			}
			j.Apps[i] = append(append(make([]byte, 0, n), xmpTag...), xmp...)
		}
	}
	return nil
}

// metadataBox returns the payload of the first box of boxes of type t,
// decompressed if a 'brob' box holds it, which must be of size bytes;
// what names the metadata in errors. libjxl's decoder takes the first
// box of the type for a JPEG file (JxlDecoderProcessInput in
// lib/jxl/decode.cc).
func metadataBox(boxes []jxlcontainer.Box, t jxlcontainer.BoxType, size int, what string) ([]byte, error) {
	for _, b := range boxes {
		payload := b.Data
		if b.Type == jxlcontainer.TypeBrotli {
			// jxlcontainer.Reader checks that a 'brob' box holds the type
			// of the box it compresses.
			if len(b.Data) < 4 || jxlcontainer.BoxType(b.Data[:4]) != t {
				continue
			}
			var err error
			payload, err = brotli.Decode(b.Data[4:], size)
			var bf brotli.FormatError
			var bu brotli.UnsupportedError
			switch {
			case errors.As(err, &bu):
				return nil, FormatError(fmt.Sprintf("'brob' box of the %s of JPEG reconstruction data of more than %d bytes", what, size))
			case errors.As(err, &bf):
				return nil, FormatError(fmt.Sprintf("Brotli stream of the %s of JPEG reconstruction data: %s", what, string(bf)))
			case errors.Is(err, io.ErrUnexpectedEOF):
				return nil, FormatError(fmt.Sprintf("Brotli stream of the %s of JPEG reconstruction data cut short", what))
			case err != nil:
				return nil, err
			}
		} else if b.Type != t {
			continue
		}
		if len(payload) != size {
			return nil, FormatError(fmt.Sprintf("%s box of %d bytes for JPEG reconstruction data of %d", what, len(payload), size))
		}
		return payload, nil
	}
	return nil, FormatError(fmt.Sprintf("JPEG reconstruction data of an %s without its box", what))
}
