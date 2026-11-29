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

import "io"

// OBUType is obu_type, Section 6.2.2.
type OBUType uint8

// The OBU types of Section 6.2.2. The values 0 and 9 to 14 are reserved.
const (
	OBUSequenceHeader       OBUType = 1
	OBUTemporalDelimiter    OBUType = 2
	OBUFrameHeader          OBUType = 3
	OBUTileGroup            OBUType = 4
	OBUMetadata             OBUType = 5
	OBUFrame                OBUType = 6
	OBURedundantFrameHeader OBUType = 7
	OBUTileList             OBUType = 8
	OBUPadding              OBUType = 15
)

// OBUHeader is obu_header() and obu_extension_header(), Sections 5.3.2
// and 5.3.3. The reserved bits, which a decoder ignores (Sections 6.2.2
// and 6.2.3), are not kept.
type OBUHeader struct {
	Type OBUType
	// HasExtension is obu_extension_flag. TemporalID and SpatialID are
	// zero without the extension, as Section 6.2.3 infers them.
	HasExtension bool
	TemporalID   uint8
	SpatialID    uint8
}

// OBU is an open_bitstream_unit (Section 5.3.1): its header and its
// payload of obu_size bytes, which includes the trailing bits.
type OBU struct {
	Header  OBUHeader
	Payload []byte
}

// ReadOBU reads the OBU at the start of data and returns it and the
// number of bytes it takes. An OBU without obu_size, as Section 5.2
// allows only outside the low overhead bitstream format, extends to the
// end of data, which is how AV1 in ISOBMFF may store the last OBU of a
// sample. Payload aliases data.
//
// A set obu_forbidden_bit is malformed. A header, obu_size or payload
// that does not fit in data is truncated and returns io.ErrUnexpectedEOF.
func ReadOBU(data []byte) (OBU, int, error) {
	if len(data) < 1 {
		return OBU{}, 0, io.ErrUnexpectedEOF
	}
	b := data[0]
	if b&0x80 != 0 {
		return OBU{}, 0, FormatError("obu_forbidden_bit set")
	}
	o := OBU{Header: OBUHeader{Type: OBUType(b >> 3 & 0xf), HasExtension: b&0x04 != 0}}
	hasSize := b&0x02 != 0
	n := 1
	if o.Header.HasExtension {
		if len(data) < 2 {
			return OBU{}, 0, io.ErrUnexpectedEOF
		}
		o.Header.TemporalID = data[1] >> 5
		o.Header.SpatialID = data[1] >> 3 & 3
		n = 2
	}
	if !hasSize {
		o.Payload = data[n:len(data):len(data)]
		return o, len(data), nil
	}
	size, m, err := readLEB128(data[n:])
	if err != nil {
		return OBU{}, 0, err
	}
	n += m
	if size > uint64(len(data)-n) {
		return OBU{}, 0, io.ErrUnexpectedEOF
	}
	end := n + int(size)
	o.Payload = data[n:end:end]
	return o, end, nil
}

// AppendOBU appends an OBU with the header h and the payload, which
// includes its trailing bits, with obu_has_size_field set, as the low
// overhead bitstream format of Section 5.2 and AV1 in ISOBMFF require.
// The reserved bits are zero.
func AppendOBU(dst []byte, h OBUHeader, payload []byte) []byte {
	b := byte(h.Type&0xf)<<3 | 0x02
	if h.HasExtension {
		dst = append(dst, b|0x04, h.TemporalID<<5|(h.SpatialID&3)<<3)
	} else {
		dst = append(dst, b)
	}
	dst = appendLEB128(dst, uint32(len(payload)))
	return append(dst, payload...)
}

// inOperatingPoint reports whether an OBU with header h is decoded at the
// operating point whose operating_point_idc is idc, rather than dropped
// by drop_obu() (Sections 5.3.1 and 6.2.1).
func inOperatingPoint(h OBUHeader, idc uint16) bool {
	if h.Type == OBUSequenceHeader || h.Type == OBUTemporalDelimiter || idc == 0 || !h.HasExtension {
		return true
	}
	return inLayers(idc, h.TemporalID, h.SpatialID)
}

// inLayers reports whether operating_point_idc idc includes the temporal
// and spatial layers, as inTemporalLayer and inSpatialLayer of Section
// 5.3.1 test.
func inLayers(idc uint16, temporalID, spatialID uint8) bool {
	return idc>>temporalID&1 != 0 && idc>>(spatialID+8)&1 != 0
}
