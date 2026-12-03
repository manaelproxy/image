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
	"bytes"
	"io"
	"testing"
)

func TestReadOBU(t *testing.T) {
	for _, c := range []struct {
		name    string
		data    []byte
		want    OBU
		n       int
		err     error
		payload []byte
	}{
		{
			name: "size field",
			data: []byte{0x0a, 0x02, 0xaa, 0xbb, 0xcc},
			want: OBU{Header: OBUHeader{Type: OBUSequenceHeader}}, n: 4, payload: []byte{0xaa, 0xbb},
		},
		{
			name: "extension",
			data: []byte{0x36, 0b101_10_000, 0x01, 0xee},
			want: OBU{Header: OBUHeader{Type: OBUFrame, HasExtension: true, TemporalID: 5, SpatialID: 2}}, n: 4, payload: []byte{0xee},
		},
		{
			name: "reserved bits ignored",
			data: []byte{0x37, 0xff, 0x00},
			want: OBU{Header: OBUHeader{Type: OBUFrame, HasExtension: true, TemporalID: 7, SpatialID: 3}}, n: 3, payload: []byte{},
		},
		{
			name: "no size field",
			data: []byte{0x30, 0x01, 0x02, 0x03},
			want: OBU{Header: OBUHeader{Type: OBUFrame}}, n: 4, payload: []byte{0x01, 0x02, 0x03},
		},
		{
			name: "size of more than one byte",
			data: append([]byte{0x7a, 0x80, 0x01}, make([]byte, 128)...),
			want: OBU{Header: OBUHeader{Type: OBUPadding}}, n: 131, payload: make([]byte, 128),
		},
		{name: "forbidden bit", data: []byte{0x8a, 0x00}, err: FormatError("")},
		{name: "empty", data: nil, err: io.ErrUnexpectedEOF},
		{name: "extension missing", data: []byte{0x36}, err: io.ErrUnexpectedEOF},
		{name: "size missing", data: []byte{0x0a}, err: io.ErrUnexpectedEOF},
		{name: "size truncated", data: []byte{0x0a, 0x80}, err: io.ErrUnexpectedEOF},
		{name: "payload truncated", data: []byte{0x0a, 0x03, 0x00, 0x00}, err: io.ErrUnexpectedEOF},
		{name: "size too large", data: []byte{0x0a, 0x80, 0x80, 0x80, 0x80, 0x10}, err: FormatError("")},
		// Sizes that an int of 32 bits cannot hold, so that they are
		// compared with the data before they become one.
		{name: "size of 2^31 truncated", data: []byte{0x0a, 0x80, 0x80, 0x80, 0x80, 0x08, 0x00}, err: io.ErrUnexpectedEOF},
		{name: "largest size truncated", data: []byte{0x0a, 0xff, 0xff, 0xff, 0xff, 0x0f, 0x00}, err: io.ErrUnexpectedEOF},
	} {
		t.Run(c.name, func(t *testing.T) {
			o, n, err := ReadOBU(c.data)
			if !sameError(err, c.err) {
				t.Fatalf("error %v, want %v", err, c.err)
			}
			if err != nil {
				return
			}
			if o.Header != c.want.Header || n != c.n || !bytes.Equal(o.Payload, c.payload) {
				t.Fatalf("ReadOBU = %+v, %d; want header %+v, payload % x, %d", o, n, c.want.Header, c.payload, c.n)
			}
		})
	}
}

func TestAppendOBU(t *testing.T) {
	for _, h := range []OBUHeader{
		{Type: OBUSequenceHeader},
		{Type: OBUTileGroup, HasExtension: true, TemporalID: 3, SpatialID: 1},
	} {
		for _, size := range []int{0, 1, 127, 128, 20000} {
			payload := bytes.Repeat([]byte{0x5a}, size)
			data := AppendOBU([]byte{0xff}, h, payload)
			if data[0] != 0xff {
				t.Fatal("AppendOBU overwrote dst")
			}
			o, n, err := ReadOBU(data[1:])
			if err != nil || o.Header != h || n != len(data)-1 || !bytes.Equal(o.Payload, payload) {
				t.Fatalf("AppendOBU(%+v, %d bytes) reads back %+v, %d, %v", h, size, o.Header, n, err)
			}
		}
	}
}

// TestInOperatingPoint checks drop_obu() of Section 5.3.1.
func TestInOperatingPoint(t *testing.T) {
	// Temporal layers 0 and 1, spatial layer 0.
	const idc = 0b0001_0000_0011
	for _, c := range []struct {
		h    OBUHeader
		idc  uint16
		want bool
	}{
		{OBUHeader{Type: OBUFrame, HasExtension: true, TemporalID: 1}, idc, true},
		{OBUHeader{Type: OBUFrame, HasExtension: true, TemporalID: 2}, idc, false},
		{OBUHeader{Type: OBUFrame, HasExtension: true, SpatialID: 1}, idc, false},
		{OBUHeader{Type: OBUFrame, HasExtension: true, TemporalID: 7, SpatialID: 3}, 0, true},
		{OBUHeader{Type: OBUFrame}, idc, true},
		{OBUHeader{Type: OBUSequenceHeader, HasExtension: true, TemporalID: 7}, idc, true},
		{OBUHeader{Type: OBUTemporalDelimiter, HasExtension: true, SpatialID: 2}, idc, true},
		{OBUHeader{Type: OBUMetadata, HasExtension: true, TemporalID: 4}, idc, false},
	} {
		if got := inOperatingPoint(c.h, c.idc); got != c.want {
			t.Errorf("inOperatingPoint(%+v, %#x) = %v", c.h, c.idc, got)
		}
	}
}
