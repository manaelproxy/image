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
	"math"
	"math/bits"
	"reflect"
)

// bitWriter writes fields as the bitReader reads them, to build test
// input. It is written from the field definitions of Sneyers et al.
// 2025, Section 3.1, and panics on a value it cannot code, which is a
// mistake in a test.
type bitWriter struct {
	b []byte
	n uint64 // bits written
}

// u writes v in n bits, least significant bit first.
func (w *bitWriter) u(n uint, v uint64) {
	if n < 64 && v>>n != 0 {
		panic("value too large for its bits")
	}
	for i := uint(0); i < n; i++ {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n/8] |= byte(v>>i&1) << (w.n % 8)
		w.n++
	}
}

func (w *bitWriter) bool(b bool) {
	if b {
		w.u(1, 1)
	} else {
		w.u(1, 0)
	}
}

// u32 writes v with the first distribution of d that can code it.
func (w *bitWriter) u32(d [4]dist, v uint32) {
	for k, x := range d {
		if x.bits == 0 {
			if v == x.offset {
				w.u(2, uint64(k))
				return
			}
			continue
		}
		if v >= x.offset && uint64(v-x.offset) < 1<<x.bits {
			w.u(2, uint64(k))
			w.u(uint(x.bits), uint64(v-x.offset))
			return
		}
	}
	panic("no distribution codes the value")
}

func (w *bitWriter) enum(v uint32) { w.u32(enumDist, v) }

// u64 writes v in the shortest form of U64().
func (w *bitWriter) u64(v uint64) {
	switch {
	case v == 0:
		w.u(2, 0)
	case v <= 16:
		w.u(2, 1)
		w.u(4, v-1)
	case v <= 272:
		w.u(2, 2)
		w.u(8, v-17)
	default:
		w.u(2, 3)
		w.u(12, v&0xfff)
		v >>= 12
		for shift := 12; ; shift += 8 {
			if v == 0 {
				w.bool(false)
				return
			}
			w.bool(true)
			if shift == 60 {
				w.u(4, v)
				return
			}
			w.u(8, v&0xff)
			v >>= 8
		}
	}
}

// f16 writes f, which must be a finite binary16 value.
func (w *bitWriter) f16(f float32) { w.u(16, uint64(f16Bits(f))) }

// f16Bits returns the binary16 encoding of f, which must be exactly
// representable.
func f16Bits(f float32) uint16 {
	b := math.Float32bits(f)
	sign := uint16(b>>16) & 0x8000
	a := math.Abs(float64(f))
	if a == 0 {
		return sign
	}
	if a < 1.0/(1<<14) { // subnormal
		m := a * (1 << 24)
		if m != math.Trunc(m) {
			panic("not a binary16 value")
		}
		return sign | uint16(m)
	}
	exp := int(b>>23&0xff) - 127 + 15
	if exp <= 0 || exp >= 31 || b&(1<<13-1) != 0 {
		panic("not a binary16 value")
	}
	return sign | uint16(exp)<<10 | uint16(b>>13&0x3ff)
}

// pad writes zero bits up to a byte boundary.
func (w *bitWriter) pad() {
	if r := w.n % 8; r != 0 {
		w.u(uint(8-r), 0)
	}
}

// codestream returns the signature followed by what was written.
func (w *bitWriter) codestream() []byte {
	return append([]byte{0xff, 0x0a}, w.b...)
}

// size writes a SizeHeader for d, choosing small and the ratio as an
// encoder that minimises the bits would.
func (w *bitWriter) size(d Dimensions) {
	ratio := uint32(0)
	for i := uint32(1); i <= 7; i++ {
		if widthFromRatio(i, d.Height) == d.Width {
			ratio = i
			break
		}
	}
	small := d.Height <= 256 && d.Height%8 == 0 &&
		(ratio != 0 || d.Width <= 256 && d.Width%8 == 0)
	w.bool(small)
	if small {
		w.u(5, uint64(d.Height/8-1))
	} else {
		w.u32(sizeDist, d.Height)
	}
	w.u(3, uint64(ratio))
	switch {
	case ratio != 0:
	case small:
		w.u(5, uint64(d.Width/8-1))
	default:
		w.u32(sizeDist, d.Width)
	}
}

func (w *bitWriter) preview(d Dimensions) {
	ratio := uint32(0)
	for i := uint32(1); i <= 7; i++ {
		if widthFromRatio(i, d.Height) == d.Width {
			ratio = i
			break
		}
	}
	// A multiple of 8 is coded in eighths only up to 544 × 8.
	div8 := d.Height%8 == 0 && d.Height <= 544*8 &&
		(ratio != 0 || d.Width%8 == 0 && d.Width <= 544*8)
	w.bool(div8)
	if div8 {
		w.u32(previewDiv8Dist, d.Height/8)
	} else {
		w.u32(previewDist, d.Height)
	}
	w.u(3, uint64(ratio))
	switch {
	case ratio != 0:
	case div8:
		w.u32(previewDiv8Dist, d.Width/8)
	default:
		w.u32(previewDist, d.Width)
	}
}

func (w *bitWriter) animation(a AnimationHeader) {
	w.u32([4]dist{val(100), val(1000), bitsOffset(10, 1), bitsOffset(30, 1)}, a.TicksPerSecondNumerator)
	w.u32([4]dist{val(1), val(1001), bitsOffset(8, 1), bitsOffset(10, 1)}, a.TicksPerSecondDenominator)
	w.u32([4]dist{val(0), bitsOffset(3, 0), bitsOffset(16, 0), bitsOffset(32, 0)}, a.NumLoops)
	w.bool(a.HaveTimecodes)
}

func (w *bitWriter) bitDepth(d BitDepth) {
	w.bool(d.FloatingPoint)
	if !d.FloatingPoint {
		w.u32([4]dist{val(8), val(10), val(12), bitsOffset(6, 1)}, d.BitsPerSample)
		return
	}
	w.u32([4]dist{val(32), val(16), val(24), bitsOffset(6, 1)}, d.BitsPerSample)
	w.u(4, uint64(d.ExponentBits-1))
}

func (w *bitWriter) name(s string) {
	w.u32([4]dist{val(0), bitsOffset(4, 0), bitsOffset(5, 16), bitsOffset(10, 48)}, uint32(len(s)))
	for i := range len(s) {
		w.u(8, uint64(s[i]))
	}
}

func (w *bitWriter) extraChannel(e ExtraChannelInfo) {
	if reflect.DeepEqual(e, defaultExtraChannelInfo) {
		w.bool(true)
		return
	}
	w.bool(false)
	w.enum(uint32(e.Type))
	w.bitDepth(e.BitDepth)
	w.u32([4]dist{val(0), val(3), val(4), bitsOffset(3, 1)}, e.DimShift)
	w.name(e.Name)
	switch e.Type {
	case Alpha:
		w.bool(e.AlphaAssociated)
	case SpotColor:
		for _, c := range e.SpotColor {
			w.f16(c)
		}
	case CFA:
		w.u32([4]dist{val(1), bitsOffset(2, 0), bitsOffset(4, 3), bitsOffset(8, 19)}, e.CFAChannel)
	}
}

func (w *bitWriter) xy(c Chromaticity) {
	pack := func(v int32) uint32 {
		if v >= 0 {
			return uint32(v) * 2
		}
		return uint32(-v)*2 - 1
	}
	w.u32(customxyDist, pack(c.X))
	w.u32(customxyDist, pack(c.Y))
}

func (w *bitWriter) color(c ColorEncoding) {
	if c == defaultColorEncoding {
		w.bool(true)
		return
	}
	w.bool(false)
	w.bool(c.WantICC)
	w.enum(uint32(c.ColorSpace))
	if c.WantICC {
		return
	}
	if c.ColorSpace != XYB {
		w.enum(uint32(c.WhitePoint))
		if c.WhitePoint == CustomWhitePoint {
			w.xy(c.White)
		}
	}
	if c.ColorSpace != Gray && c.ColorSpace != XYB {
		w.enum(uint32(c.Primaries))
		if c.Primaries == CustomPrimaries {
			w.xy(c.Red)
			w.xy(c.Green)
			w.xy(c.Blue)
		}
	}
	if c.ColorSpace != XYB {
		w.bool(c.HaveGamma)
		if c.HaveGamma {
			w.u(24, uint64(c.Gamma))
		} else {
			w.enum(uint32(c.TransferFunction))
		}
	}
	w.enum(uint32(c.RenderingIntent))
}

func (w *bitWriter) toneMapping(t ToneMapping) {
	if t == defaultToneMapping {
		w.bool(true)
		return
	}
	w.bool(false)
	w.f16(t.IntensityTarget)
	w.f16(t.MinNits)
	w.bool(t.RelativeToMaxDisplay)
	w.f16(t.LinearBelow)
}

// extensionBits is the length that metadata gives each extension.
const extensionBits = 3

func (w *bitWriter) metadata(m ImageMetadata) {
	def := ImageMetadata{
		Orientation:         1,
		BitDepth:            defaultBitDepth,
		Modular16BitBuffers: true,
		XYBEncoded:          true,
		Color:               defaultColorEncoding,
		ToneMapping:         defaultToneMapping,
	}
	if reflect.DeepEqual(m, def) {
		w.bool(true)
		return
	}
	w.bool(false)
	extra := m.Orientation != 1 || m.IntrinsicSize != nil || m.Preview != nil ||
		m.Animation != nil || m.ToneMapping != defaultToneMapping
	w.bool(extra)
	if extra {
		w.u(3, uint64(m.Orientation-1))
		w.bool(m.IntrinsicSize != nil)
		if m.IntrinsicSize != nil {
			w.size(*m.IntrinsicSize)
		}
		w.bool(m.Preview != nil)
		if m.Preview != nil {
			w.preview(*m.Preview)
		}
		w.bool(m.Animation != nil)
		if m.Animation != nil {
			w.animation(*m.Animation)
		}
	}
	w.bitDepth(m.BitDepth)
	w.bool(m.Modular16BitBuffers)
	w.u32([4]dist{val(0), val(1), bitsOffset(4, 2), bitsOffset(12, 1)}, uint32(len(m.ExtraChannels)))
	for _, e := range m.ExtraChannels {
		w.extraChannel(e)
	}
	w.bool(m.XYBEncoded)
	w.color(m.Color)
	if extra {
		w.toneMapping(m.ToneMapping)
	}
	w.u64(m.Extensions)
	for range bits.OnesCount64(m.Extensions) {
		w.u64(extensionBits)
	}
	for range bits.OnesCount64(m.Extensions) {
		w.u(extensionBits, 0b101)
	}
}

func (w *bitWriter) transform(t CustomTransformData, xyb bool) {
	if t.OpsinInverse == nil && t.Upsampling2 == nil && t.Upsampling4 == nil && t.Upsampling8 == nil {
		w.bool(true)
		return
	}
	w.bool(false)
	if xyb {
		w.bool(t.OpsinInverse == nil)
		if m := t.OpsinInverse; m != nil {
			for _, row := range m.Matrix {
				for _, v := range row {
					w.f16(v)
				}
			}
			for _, v := range m.Biases {
				w.f16(v)
			}
			for _, v := range m.QuantBiases {
				w.f16(v)
			}
		}
	}
	var mask uint64
	for i, u := range [][]float32{t.Upsampling2, t.Upsampling4, t.Upsampling8} {
		if u != nil {
			mask |= 1 << i
		}
	}
	w.u(3, mask)
	for _, u := range [][]float32{t.Upsampling2, t.Upsampling4, t.Upsampling8} {
		for _, v := range u {
			w.f16(v)
		}
	}
}

// encodeHeaders returns a codestream that starts with h, padded to a
// byte boundary, followed by tail.
func encodeHeaders(h *Headers, tail ...byte) []byte {
	var w bitWriter
	w.size(h.Size)
	w.metadata(h.Metadata)
	w.transform(h.Transform, h.Metadata.XYBEncoded)
	if h.Metadata.Color.WantICC {
		w.icc(h.ICC)
	}
	w.pad()
	return append(w.codestream(), tail...)
}
