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

package gainmap

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
)

// The flags of ISO 21496-1 metadata, as libultrahdr reads them
// (decodeGainmapMetadata in gainmapmetadata.cpp, and kIsMultiChannelMask
// and kUseBaseColorSpaceMask in gainmapmetadata.h).
const (
	ISOMultiChannel      = 1 << 7
	ISOUseBaseColorSpace = 1 << 6
	ISOCommonDenominator = 1 << 3
	ISOBackwardDirection = 1 << 2
)

// ISOVersion reads the minimum and writer versions at the start of an ISO
// 21496-1 payload. The payload of an Ultra HDR primary image holds only
// these, as libultrahdr writes it (appendGainMap in jpegr.cpp).
func ISOVersion(b []byte) (minVersion, writerVersion uint16, err error) {
	if len(b) < 4 {
		return 0, 0, FormatError("ISO 21496-1 metadata too short for its version")
	}
	return binary.BigEndian.Uint16(b), binary.BigEndian.Uint16(b[2:]), nil
}

// ISOMetadata is the gain map metadata of an ISO 21496-1 payload.
type ISOMetadata struct {
	Metadata Metadata
	// UseBaseColorSpace reports that the gain map is applied in the
	// colour space of the base image, rather than that of the alternate
	// rendition.
	UseBaseColorSpace bool
}

// ParseISO reads ISO 21496-1 gain map metadata from the start of b and
// returns it with the number of bytes it read. The payload is the one
// that follows the namespace of an Ultra HDR APP2 segment, and the version
// byte of an AVIF 'tmap' item; its byte layout is the one libultrahdr
// reads and writes (decodeGainmapMetadata and encodeGainmapMetadata in
// gainmapmetadata.cpp), big-endian:
//
//   - the 16-bit minimum version, which must be 0, and the 16-bit writer
//     version;
//   - an 8-bit set of flags: multi-channel, use base colour space,
//     common denominator and backward direction;
//   - with a common denominator, the 32-bit denominator, then the
//     numerators of the base and alternate HDR headroom, and for one
//     channel, or three when multi-channel, the numerators of the gain
//     map min and max, gamma, and the base and alternate offsets;
//   - otherwise each value as a numerator followed by its own 32-bit
//     denominator, in the same order.
//
// Headrooms and gamma have unsigned numerators, and the gain map min and
// max and the offsets signed ones. Bytes after the values, which a later
// writer version may add, are not read: the caller decides what may
// follow them in its container.
//
// The values map onto Metadata as libultrahdr maps them
// (gainmapMetadataFractionToFloat in gainmapmetadata.cpp): the gain map
// min and max are log2 boosts, like GainMapMin and GainMapMax; the base
// and alternate offsets are OffsetSDR and OffsetHDR; and the base and
// alternate HDR headrooms, also log2, are HDRCapacityMin and
// HDRCapacityMax. A minimum version other than 0, or the backward
// direction, which makes the base image the HDR rendition, returns an
// UnsupportedError; a denominator of 0 a FormatError. The values are then
// checked by Metadata.Validate.
func ParseISO(b []byte) (ISOMetadata, int, error) {
	var m ISOMetadata
	minVersion, _, err := ISOVersion(b)
	if err != nil {
		return m, 0, err
	}
	if minVersion != 0 {
		return m, 0, UnsupportedError(fmt.Sprintf("ISO 21496-1 metadata of minimum version %d", minVersion))
	}
	size := len(b)
	b = b[4:]
	if len(b) < 1 {
		return m, 0, FormatError("ISO 21496-1 metadata has no flags")
	}
	flags := b[0]
	b = b[1:]
	read := func() (uint32, error) {
		if len(b) < 4 {
			return 0, FormatError("ISO 21496-1 metadata is truncated")
		}
		v := binary.BigEndian.Uint32(b)
		b = b[4:]
		return v, nil
	}
	var common uint32
	if flags&ISOCommonDenominator != 0 {
		if common, err = read(); err != nil {
			return m, 0, err
		}
	}
	// fraction reads a numerator, and its denominator unless there is a
	// common one, and returns their quotient.
	fraction := func(name string, signed bool) (float64, error) {
		n, err := read()
		if err != nil {
			return 0, err
		}
		d := common
		if flags&ISOCommonDenominator == 0 {
			if d, err = read(); err != nil {
				return 0, err
			}
		}
		if d == 0 {
			return 0, FormatError(fmt.Sprintf("ISO 21496-1 %s has a denominator of 0", name))
		}
		if signed {
			return float64(int32(n)) / float64(d), nil
		}
		return float64(n) / float64(d), nil
	}
	md := &m.Metadata
	if md.HDRCapacityMin, err = fraction("base HDR headroom", false); err != nil {
		return m, 0, err
	}
	if md.HDRCapacityMax, err = fraction("alternate HDR headroom", false); err != nil {
		return m, 0, err
	}
	channels := 1
	if flags&ISOMultiChannel != 0 {
		channels = 3
	}
	for c := range channels {
		for _, f := range []struct {
			name   string
			dst    *[3]float64
			signed bool
		}{
			{"gain map min", &md.GainMapMin, true},
			{"gain map max", &md.GainMapMax, true},
			{"gamma", &md.Gamma, false},
			{"base offset", &md.OffsetSDR, true},
			{"alternate offset", &md.OffsetHDR, true},
		} {
			if f.dst[c], err = fraction(f.name, f.signed); err != nil {
				return m, 0, err
			}
		}
	}
	for c := channels; c < 3; c++ {
		md.GainMapMin[c], md.GainMapMax[c], md.Gamma[c] = md.GainMapMin[0], md.GainMapMax[0], md.Gamma[0]
		md.OffsetSDR[c], md.OffsetHDR[c] = md.OffsetSDR[0], md.OffsetHDR[0]
	}
	if flags&ISOBackwardDirection != 0 {
		return m, 0, UnsupportedError("ISO 21496-1 metadata whose base image is the HDR rendition")
	}
	m.UseBaseColorSpace = flags&ISOUseBaseColorSpace != 0
	if err := md.Validate(); err != nil {
		return m, 0, err
	}
	return m, size - len(b), nil
}

// fraction is a value of ISO 21496-1 metadata as libultrahdr stores it: a
// 32-bit numerator, signed or unsigned by field, over a 32-bit unsigned
// denominator.
type fraction struct {
	n int64
	d uint32
}

func (f fraction) float() float64 { return float64(f.n) / float64(f.d) }

// toFraction returns the fraction nearest to v whose numerator and
// denominator fit their fields: -2^31 ≤ n ≤ 2^31-1 for a signed field,
// the range of the int32 that ParseISO reads, and 0 ≤ n ≤ 2^32-1 for an
// unsigned one, so that every value that ParseISO returns is held exactly.
// It is found among the convergents and semiconvergents of the continued
// fraction of v, computed exactly from the float64, which hold the best
// rational approximation for each bound on the denominator. A value that
// no fraction of the field can hold within 1 returns false.
func toFraction(v float64, signed bool) (fraction, bool) {
	neg := v < 0
	maxN := uint64(math.MaxUint32)
	if signed {
		maxN = math.MaxInt32
		if neg {
			maxN = -math.MinInt32
		}
	}
	if neg && !signed || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > float64(maxN) {
		return fraction{}, false
	}
	x := new(big.Rat).SetFloat64(math.Abs(v))
	// The convergents h/k, with the two before them.
	h0, h1 := big.NewInt(0), big.NewInt(1) // h_{-2}, h_{-1}
	k0, k1 := big.NewInt(1), big.NewInt(0) // k_{-2}, k_{-1}
	bn, bd := new(big.Int).SetUint64(maxN), new(big.Int).SetUint64(math.MaxUint32)
	num, den := new(big.Int).Set(x.Num()), new(big.Int).Set(x.Denom())
	best := fraction{d: 1}
	bestErr := new(big.Rat).Set(x)
	try := func(h, k *big.Int) {
		if k.Sign() == 0 {
			return
		}
		e := new(big.Rat).Sub(x, new(big.Rat).SetFrac(h, k))
		e.Abs(e)
		if e.Cmp(bestErr) < 0 {
			best, bestErr = fraction{n: h.Int64(), d: uint32(k.Uint64())}, e
		}
	}
	for den.Sign() != 0 {
		a, r := new(big.Int).QuoRem(num, den, new(big.Int))
		h := new(big.Int).Add(new(big.Int).Mul(a, h1), h0)
		k := new(big.Int).Add(new(big.Int).Mul(a, k1), k0)
		if h.Cmp(bn) > 0 || k.Cmp(bd) > 0 {
			// The largest semiconvergent (t·h1 + h0)/(t·k1 + k0), t < a,
			// that fits.
			t := new(big.Int).Set(a)
			if h1.Sign() != 0 {
				t = minInt(t, new(big.Int).Quo(new(big.Int).Sub(bn, h0), h1))
			}
			if k1.Sign() != 0 {
				t = minInt(t, new(big.Int).Quo(new(big.Int).Sub(bd, k0), k1))
			}
			if t.Sign() > 0 {
				try(new(big.Int).Add(new(big.Int).Mul(t, h1), h0), new(big.Int).Add(new(big.Int).Mul(t, k1), k0))
			}
			break
		}
		try(h, k)
		h0, h1, k0, k1 = h1, h, k1, k
		num, den = den, r
	}
	if neg {
		best.n = -best.n
	}
	return best, true
}

func minInt(a, b *big.Int) *big.Int {
	if a.Cmp(b) < 0 {
		return a
	}
	return b
}

// ISOFractions holds the values of metadata as the fractions that
// AppendISO writes, in the order of the payload.
type ISOFractions struct {
	baseHeadroom, altHeadroom fraction
	// min, max, gamma, base offset and alternate offset, per channel.
	channel [3][5]fraction
}

// ToISO converts md to the fractions of ISO 21496-1 metadata, the gain map
// min and max and the offsets as signed fractions and the headrooms and
// gamma as unsigned ones, as ParseISO reads them. It returns a FormatError
// for a value that no fraction of its field can hold.
func ToISO(md *Metadata) (ISOFractions, error) {
	var f ISOFractions
	var err error
	conv := func(name string, v float64, signed bool) fraction {
		fr, ok := toFraction(v, signed)
		if !ok && err == nil {
			err = FormatError(fmt.Sprintf("%s %g cannot be held by ISO 21496-1 metadata", name, v))
		}
		return fr
	}
	f.baseHeadroom = conv("HDRCapacityMin", md.HDRCapacityMin, false)
	f.altHeadroom = conv("HDRCapacityMax", md.HDRCapacityMax, false)
	for c := range 3 {
		f.channel[c] = [5]fraction{
			conv("GainMapMin", md.GainMapMin[c], true),
			conv("GainMapMax", md.GainMapMax[c], true),
			conv("Gamma", md.Gamma[c], false),
			conv("OffsetSDR", md.OffsetSDR[c], true),
			conv("OffsetHDR", md.OffsetHDR[c], true),
		}
	}
	return f, err
}

// Metadata returns the values of f as ParseISO reads them.
func (f *ISOFractions) Metadata() Metadata {
	var md Metadata
	md.HDRCapacityMin, md.HDRCapacityMax = f.baseHeadroom.float(), f.altHeadroom.float()
	for c := range 3 {
		v := f.channel[c]
		md.GainMapMin[c], md.GainMapMax[c], md.Gamma[c] = v[0].float(), v[1].float(), v[2].float()
		md.OffsetSDR[c], md.OffsetHDR[c] = v[3].float(), v[4].float()
	}
	return md
}

// multiChannel reports whether the channels have different values, which
// takes three channels in ISO 21496-1 metadata.
func (f *ISOFractions) multiChannel() bool {
	return f.channel[1] != f.channel[0] || f.channel[2] != f.channel[0]
}

// AppendISO appends the ISO 21496-1 metadata of a gain map, the payload
// that ParseISO reads, in the layout that it reads and libultrahdr writes
// (encodeGainmapMetadata in gainmapmetadata.cpp): minimum and writer
// versions 0, the flags, then every value as a numerator and its own
// denominator, for one channel or three. The use base colour space flag is
// set when useBaseColorSpace is, which it always is for Ultra HDR, since
// hdrgm XMP metadata applies the gain map in the colour space of the base
// image, as Generate makes it; AVIF metadata may apply it in that of the
// alternate rendition.
func AppendISO(b []byte, f *ISOFractions, useBaseColorSpace bool) []byte {
	b = append(b, 0, 0, 0, 0)
	var flags byte
	if useBaseColorSpace {
		flags = ISOUseBaseColorSpace
	}
	channels := 1
	if f.multiChannel() {
		flags |= ISOMultiChannel
		channels = 3
	}
	b = append(b, flags)
	put := func(v fraction) {
		b = binary.BigEndian.AppendUint32(b, uint32(v.n))
		b = binary.BigEndian.AppendUint32(b, v.d)
	}
	put(f.baseHeadroom)
	put(f.altHeadroom)
	for c := range channels {
		for _, v := range f.channel[c] {
			put(v)
		}
	}
	return b
}
