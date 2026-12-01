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
	"math/bits"
)

// ImageMetadata is the part of the image header that holds what is the
// same for every frame (Sneyers et al. 2025, Section 3.1).
type ImageMetadata struct {
	// Orientation is the Exif orientation, 1 to 8, that a viewer applies
	// to display the image (Section 3.1.2).
	Orientation uint32
	// IntrinsicSize is the size at which to display the image, or nil
	// when it is the image size (Section 3.1.1).
	IntrinsicSize *Dimensions
	// Preview is the size of the preview frame, or nil when there is none
	// (Section 3.1.1).
	Preview *Dimensions
	// Animation describes the animation, or is nil for a still image
	// (Section 3.1.3).
	Animation *AnimationHeader
	// BitDepth is the bit depth of the colour channels (Section 4.1.4).
	BitDepth BitDepth
	// Modular16BitBuffers reports whether the encoder declares that 16-bit
	// buffers are enough to decode the Modular image data.
	Modular16BitBuffers bool
	// ExtraChannels describes the channels besides the colour channels
	// (Section 4.3).
	ExtraChannels []ExtraChannelInfo
	// XYBEncoded reports whether the colour channels are coded in XYB
	// (Section 4.2.1), with Color describing the colour space to which
	// a decoder converts them; otherwise they are coded in the colour
	// space that Color describes.
	XYBEncoded bool
	// Color describes the colour space (Section 4.1).
	Color ColorEncoding
	// ToneMapping holds the parameters of HDR tone mapping
	// (Section 4.1.5).
	ToneMapping ToneMapping
	// Extensions is the bit set of extensions present, which are skipped:
	// none are defined (Section 3.1.4).
	Extensions uint64
}

// readImageMetadata reads an ImageMetadata, with the fields, coding,
// defaults and checks of ImageMetadata::VisitFields in libjxl's
// lib/jxl/image_metadata.cc. The number of extra channels is checked
// against the limits of the level before any is read.
func readImageMetadata(r *bitReader, limits levelLimits) ImageMetadata {
	m := ImageMetadata{
		Orientation:         1,
		BitDepth:            defaultBitDepth,
		Modular16BitBuffers: true,
		XYBEncoded:          true,
		Color:               defaultColorEncoding,
		ToneMapping:         defaultToneMapping,
	}
	if r.bool() { // all_default
		return m
	}
	extraFields := r.bool()
	if extraFields {
		m.Orientation = r.u(3) + 1
		if r.bool() {
			d := readSizeHeader(r)
			m.IntrinsicSize = &d
		}
		if r.bool() {
			d := readPreviewHeader(r)
			m.Preview = &d
		}
		if r.bool() {
			a := readAnimationHeader(r)
			m.Animation = &a
		}
	}
	m.BitDepth = readBitDepth(r)
	m.Modular16BitBuffers = r.bool()
	n := r.u32([4]dist{val(0), val(1), bitsOffset(4, 2), bitsOffset(12, 1)})
	if r.err != nil {
		return m
	}
	if n > limits.maxExtraChannel {
		r.invalid("%d extra channels exceed the limits of the level", n)
		return m
	}
	if n != 0 {
		m.ExtraChannels = make([]ExtraChannelInfo, n)
		for i := range m.ExtraChannels {
			m.ExtraChannels[i] = readExtraChannelInfo(r)
			if r.err != nil {
				return m
			}
		}
	}
	m.XYBEncoded = r.bool()
	m.Color = readColorEncoding(r)
	if extraFields {
		m.ToneMapping = readToneMapping(r)
	}
	m.Extensions = readExtensions(r)
	return m
}

// readExtensions reads the extensions field of a bundle and skips the
// extensions it declares, since none are defined (Sneyers et al. 2025,
// Section 3.1.4). The field is a U64 bit set, followed by a U64 with the
// length in bits of each extension present; the extensions come after
// the lengths (ReadVisitor::BeginExtensions and EndExtensions in libjxl's
// lib/jxl/fields.cc). A sum of lengths that overflows is invalid.
func readExtensions(r *bitReader) uint64 {
	ext := r.u64()
	var total uint64
	for set := ext; set != 0 && r.err == nil; set &= set - 1 {
		var carry uint64
		total, carry = bits.Add64(total, r.u64(), 0)
		if carry != 0 {
			r.invalid("extension lengths overflow")
		}
	}
	r.skip(total)
	return ext
}

// BitDepth is the sample representation of a channel (Sneyers et al.
// 2025, Section 4.1.4).
type BitDepth struct {
	// FloatingPoint reports whether samples are floating-point numbers
	// rather than integers.
	FloatingPoint bool
	// BitsPerSample is the number of bits of a sample, 1 to 31 for an
	// integer and 8 to 32 for a floating-point number.
	BitsPerSample uint32
	// ExponentBits is the number of exponent bits of a floating-point
	// sample, 2 to 8, and 0 for an integer.
	ExponentBits uint32
}

var defaultBitDepth = BitDepth{BitsPerSample: 8}

// readBitDepth reads a BitDepth, with the fields, coding and checks of
// BitDepth::VisitFields in libjxl's lib/jxl/image_metadata.cc: an integer
// has at most 31 bits, and a floating-point number 2 to 8 exponent bits
// and 2 to 23 mantissa bits (Section 4.1.4 gives both limits). The bundle
// has no all_default bit.
func readBitDepth(r *bitReader) BitDepth {
	var d BitDepth
	d.FloatingPoint = r.bool()
	if !d.FloatingPoint {
		d.BitsPerSample = r.u32([4]dist{val(8), val(10), val(12), bitsOffset(6, 1)})
		if r.err == nil && d.BitsPerSample > 31 {
			r.invalid("%d bits per integer sample", d.BitsPerSample)
		}
		return d
	}
	d.BitsPerSample = r.u32([4]dist{val(32), val(16), val(24), bitsOffset(6, 1)})
	d.ExponentBits = r.u(4) + 1
	if r.err != nil {
		return d
	}
	if d.ExponentBits < 2 || d.ExponentBits > 8 {
		r.invalid("%d exponent bits", d.ExponentBits)
	} else if mantissa := int(d.BitsPerSample) - int(d.ExponentBits) - 1; mantissa < 2 || mantissa > 23 {
		r.invalid("%d mantissa bits", mantissa)
	}
	return d
}

// ExtraChannelType is the type of an extra channel (Sneyers et al. 2025,
// Section 4.3), with the values of libjxl's ExtraChannel in
// lib/jxl/image_metadata.h. Values 7 to 14 are reserved.
type ExtraChannelType uint32

const (
	Alpha         ExtraChannelType = 0
	Depth         ExtraChannelType = 1
	SpotColor     ExtraChannelType = 2
	SelectionMask ExtraChannelType = 3
	Black         ExtraChannelType = 4
	CFA           ExtraChannelType = 5
	Thermal       ExtraChannelType = 6
	// NonOptional is a channel whose meaning its name gives, which a
	// decoder that does not know it cannot render the image without.
	NonOptional ExtraChannelType = 15
	// Optional is a channel whose meaning its name gives, which a decoder
	// that does not know it ignores.
	Optional ExtraChannelType = 16
)

// extraChannelTypes is the set of the types that are not reserved.
const extraChannelTypes = 1<<Alpha | 1<<Depth | 1<<SpotColor | 1<<SelectionMask |
	1<<Black | 1<<CFA | 1<<Thermal | 1<<NonOptional | 1<<Optional

// ExtraChannelInfo describes an extra channel (Sneyers et al. 2025,
// Section 4.3).
type ExtraChannelInfo struct {
	Type     ExtraChannelType
	BitDepth BitDepth
	// DimShift is the subsampling of the channel, by 2^DimShift in both
	// dimensions, 0 to 3.
	DimShift uint32
	// Name is the name of the channel, of at most 1071 bytes, which is
	// meant to be UTF-8 but is not checked.
	Name string
	// AlphaAssociated reports, for an alpha channel, whether the colour
	// channels are premultiplied by it (Section 4.3.1).
	AlphaAssociated bool
	// SpotColor is, for a spot colour channel, the colour in which it is
	// rendered: red, green and blue in the colour space of the image, and
	// its solidity.
	SpotColor [4]float32
	// CFAChannel is, for a CFA channel, the index of the colour of the
	// filter mosaic that it holds.
	CFAChannel uint32
}

// defaultExtraChannelInfo is an unassociated alpha channel of 8 bits at
// full resolution, with no name: what d_alpha, the all_default bit of the
// bundle, stands for (Sneyers et al. 2025, Section 4.3).
var defaultExtraChannelInfo = ExtraChannelInfo{
	Type:       Alpha,
	BitDepth:   defaultBitDepth,
	CFAChannel: 1,
}

// readExtraChannelInfo reads an ExtraChannelInfo, with the fields, coding
// and checks of ExtraChannelInfo::VisitFields in libjxl's
// lib/jxl/image_metadata.cc and the name coding of VisitNameString in
// lib/jxl/frame_header.h.
//
// libjxl's decoder fails on a NonOptional channel; this returns an
// UnsupportedError for one, since Section 4.3.8 of Sneyers et al. 2025
// makes it a channel that a decoder which does not know it cannot render
// the image without, not a malformed one.
func readExtraChannelInfo(r *bitReader) ExtraChannelInfo {
	e := defaultExtraChannelInfo
	if r.bool() { // d_alpha
		return e
	}
	e.Type = ExtraChannelType(r.enum("extra channel type", extraChannelTypes))
	e.BitDepth = readBitDepth(r)
	e.DimShift = r.u32([4]dist{val(0), val(3), val(4), bitsOffset(3, 1)})
	if r.err == nil && e.DimShift > 3 {
		r.invalid("extra channel dim_shift %d", e.DimShift)
	}
	e.Name = readName(r)
	switch e.Type {
	case Alpha:
		e.AlphaAssociated = r.bool()
	case SpotColor:
		for i := range e.SpotColor {
			e.SpotColor[i] = r.f16()
		}
	case CFA:
		e.CFAChannel = r.u32([4]dist{val(1), bitsOffset(2, 0), bitsOffset(4, 3), bitsOffset(8, 19)})
	case NonOptional:
		r.fail(UnsupportedError("NonOptional extra channel " + quote(e.Name)))
	}
	return e
}

// readName reads a name: a U32 length of at most 1071 and then that many
// bytes. It checks that the bytes are present before allocating them.
func readName(r *bitReader) string {
	n := r.u32([4]dist{val(0), bitsOffset(4, 0), bitsOffset(5, 16), bitsOffset(10, 48)})
	if r.err != nil || n == 0 {
		return ""
	}
	if uint64(n)*8 > r.remaining() {
		r.skip(uint64(n) * 8)
		return ""
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(r.u(8))
	}
	return string(b)
}

// quote returns s quoted and shortened for an error message.
func quote(s string) string {
	const limit = 64
	if len(s) > limit {
		s = s[:limit] + "..."
	}
	return "\"" + s + "\""
}

// ToneMapping holds the parameters for tone mapping an HDR image
// (Sneyers et al. 2025, Section 4.1.5).
type ToneMapping struct {
	// IntensityTarget is an upper bound on the luminance of the image, in
	// cd/m²; 255 for an SDR image.
	IntensityTarget float32
	// MinNits is a lower bound on the luminance of the image, in cd/m², 0
	// to IntensityTarget.
	MinNits float32
	// RelativeToMaxDisplay reports whether LinearBelow is a fraction of
	// the peak luminance of the display rather than a luminance.
	RelativeToMaxDisplay bool
	// LinearBelow is the luminance below which tone mapping leaves the
	// image unchanged, in cd/m², or as a fraction of 0 to 1 when
	// RelativeToMaxDisplay is set.
	LinearBelow float32
}

// defaultToneMapping holds the defaults of libjxl's
// ToneMapping::VisitFields, with an intensity target of 255, the
// kDefaultIntensityTarget of lib/jxl/base/common.h, which Section 4.1.5
// gives for SDR.
var defaultToneMapping = ToneMapping{IntensityTarget: 255}

// readToneMapping reads a ToneMapping, with the fields, coding and checks
// of ToneMapping::VisitFields in libjxl's lib/jxl/image_metadata.cc.
func readToneMapping(r *bitReader) ToneMapping {
	t := defaultToneMapping
	if r.bool() { // all_default
		return t
	}
	t.IntensityTarget = r.f16()
	t.MinNits = r.f16()
	t.RelativeToMaxDisplay = r.bool()
	t.LinearBelow = r.f16()
	switch {
	case r.err != nil:
	case t.IntensityTarget <= 0:
		r.invalid("intensity target %g", t.IntensityTarget)
	case t.MinNits < 0 || t.MinNits > t.IntensityTarget:
		r.invalid("min_nits %g with an intensity target of %g", t.MinNits, t.IntensityTarget)
	case t.LinearBelow < 0 || t.RelativeToMaxDisplay && t.LinearBelow > 1:
		r.invalid("linear_below %g", t.LinearBelow)
	}
	return t
}

// CustomTransformData holds parameters that replace defaults of the
// decoding process: the inverse of the XYB transform (Sneyers et al.
// 2025, Section 4.2.1) and the weights of the upsampling filters
// (Sections 3.1.4 and 7.3). A nil field leaves the default, which this
// package does not need until it decodes frames, in place.
type CustomTransformData struct {
	// OpsinInverse replaces the parameters of the inverse XYB transform.
	// It is only signalled for an XYB-encoded image.
	OpsinInverse *OpsinInverseMatrix
	// Upsampling2, Upsampling4 and Upsampling8 replace the weights of
	// upsampling by 2, 4 and 8, with 15, 55 and 210 weights.
	Upsampling2, Upsampling4, Upsampling8 []float32
}

// OpsinInverseMatrix holds the parameters of the inverse XYB transform.
type OpsinInverseMatrix struct {
	Matrix      [3][3]float32
	Biases      [3]float32
	QuantBiases [4]float32
}

// readCustomTransformData reads a CustomTransformData, with the fields
// and coding of CustomTransformData::VisitFields and
// OpsinInverseMatrix::VisitFields in libjxl's lib/jxl/image_metadata.cc.
func readCustomTransformData(r *bitReader, xybEncoded bool) CustomTransformData {
	var t CustomTransformData
	if r.bool() { // all_default
		return t
	}
	if xybEncoded && !r.bool() { // the matrix's all_default
		m := new(OpsinInverseMatrix)
		for i := range m.Matrix {
			for j := range m.Matrix[i] {
				m.Matrix[i][j] = r.f16()
			}
		}
		for i := range m.Biases {
			m.Biases[i] = r.f16()
		}
		for i := range m.QuantBiases {
			m.QuantBiases[i] = r.f16()
		}
		t.OpsinInverse = m
	}
	mask := r.u(3)
	weights := func(n int) []float32 {
		w := make([]float32, n)
		for i := range w {
			w[i] = r.f16()
		}
		return w
	}
	if mask&1 != 0 {
		t.Upsampling2 = weights(15)
	}
	if mask&2 != 0 {
		t.Upsampling4 = weights(55)
	}
	if mask&4 != 0 {
		t.Upsampling8 = weights(210)
	}
	return t
}
