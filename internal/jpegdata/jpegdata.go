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

package jpegdata

// FormatError reports that the input is not a valid JPEG file, or that a
// JPEG given to Encode does not describe one.
type FormatError string

func (e FormatError) Error() string { return "jpegdata: invalid format: " + string(e) }

// UnsupportedError reports that the input is a valid JPEG file that this
// package cannot hold: a coding process other than the Huffman-coded DCT
// processes of 8-bit samples, a structure that the model does not
// record, or a frame larger than the caller allows.
type UnsupportedError string

func (e UnsupportedError) Error() string { return "jpegdata: unsupported feature: " + string(e) }

// The marker codes of ITU-T T.81, Table B.1, that the package reads and
// writes. A marker is 0xff followed by its code.
const (
	markerSOF0 = 0xc0 // baseline DCT
	markerSOF1 = 0xc1 // extended sequential DCT, Huffman coding
	markerSOF2 = 0xc2 // progressive DCT, Huffman coding
	markerDHT  = 0xc4
	markerRST0 = 0xd0 // RST0 to RST7 are 0xd0 to 0xd7
	markerSOI  = 0xd8
	markerEOI  = 0xd9
	markerSOS  = 0xda
	markerDQT  = 0xdb
	markerDRI  = 0xdd
	markerAPP0 = 0xe0 // APP0 to APP15 are 0xe0 to 0xef
	markerCOM  = 0xfe

	// MarkerData stands in JPEG.Markers for bytes between two segments
	// that are not a segment, as libjxl's JPEGData marks them with the
	// same value (marker_order in lib/jxl/jpeg/jpeg_data.h).
	MarkerData = 0xff
)

// JPEG is a JPEG file as the model of libjxl's JPEGData
// (lib/jxl/jpeg/jpeg_data.h) holds it: the quantised DCT coefficients of
// each component, and everything else that writes the same file again
// byte for byte: the segments in their order, the bytes between them and
// after the end of the image, and the choices of the Huffman coding that
// the coefficients do not determine.
//
// Markers lists the code of each marker after SOI, in the order of the
// file, ending with EOI, and MarkerData for bytes between two segments.
// Each entry takes the next element of the slice that holds its
// segment: an APPn marker of Apps, COM of Comments, DQT of
// QuantTables, DHT of HuffmanTables, SOS of Scans and MarkerData of
// InterMarker. The one SOF0, SOF1 or SOF2 marker writes the frame header
// from Width, Height and Components, DRI writes RestartInterval, an RSTn
// marker that is not in a scan stands alone, and EOI is followed by
// Tail.
type JPEG struct {
	Width, Height int
	Components    []Component

	Markers       []byte
	Apps          [][]byte // the payload of each APPn segment
	Comments      [][]byte // the payload of each COM segment
	QuantTables   [][]QuantTable
	HuffmanTables [][]HuffmanTable
	Scans         []Scan
	InterMarker   [][]byte

	// RestartInterval is the number of MCUs between restart markers that
	// the DRI segment gives, for the scans after it.
	RestartInterval int

	// Tail holds the bytes after EOI.
	Tail []byte

	// PaddingBits holds the bits that fill the last byte of the coded
	// data of each scan and of each restart interval, in the order of
	// the file. It is nil when they are all ones, as T.81 has an encoder
	// write them (Section F.1.2.3), and is taken whole otherwise, as
	// libjxl's JPEGData takes them (padding_bits).
	PaddingBits []byte
}

// Component is a component of the frame (T.81, Section B.2.2) and its
// quantised DCT coefficients.
type Component struct {
	ID   int // component identifier, Ci
	H, V int // sampling factors, 1 to 4
	Tq   int // destination of the quantisation table, 0 to 3

	// BlocksX × BlocksY blocks cover the component, padded to whole MCUs
	// of the frame (T.81, Section A.2.4). Coeffs holds the 64 quantised
	// coefficients of each block, in natural order, row by row, blocks
	// in raster order.
	BlocksX, BlocksY int
	Coeffs           []int16
}

// QuantTable is a quantisation table of a DQT segment (T.81, Section
// B.2.4.1).
type QuantTable struct {
	Pq     int        // precision, 0 for 8-bit values and 1 for 16-bit
	Tq     int        // destination, 0 to 3
	Values [64]uint16 // in natural order, row by row
}

// HuffmanTable is a Huffman table of a DHT segment (T.81, Section
// B.2.4.2).
type HuffmanTable struct {
	Tc     int       // class, 0 for DC and 1 for AC
	Th     int       // destination, 0 to 3
	Counts [16]uint8 // number of codes of each length from 1 to 16, Li
	Values []uint8   // value of each code, Vi,j
}

// Scan is a scan of the frame: its header (T.81, Section B.2.3) and the
// choices of its Huffman coding that the coefficients do not determine,
// as libjxl's JPEGScanInfo records them.
type Scan struct {
	Components []ScanComponent
	Ss, Se     int // spectral selection
	Ah, Al     int // successive approximation

	// ResetPoints lists, in increasing order, the blocks of the scan,
	// counted in the order the scan codes them, before which an encoder
	// ends the end-of-band run that it would otherwise extend
	// (reset_points).
	ResetPoints []int

	// ExtraZeroRuns lists, in increasing order of block, the blocks that
	// code zero runs of 16 (ZRL) after their last non-zero coefficient
	// (extra_zero_runs).
	ExtraZeroRuns []ZeroRuns
}

// ScanComponent is a component of a scan.
type ScanComponent struct {
	Component int // index in JPEG.Components
	Td, Ta    int // destinations of the DC and AC Huffman tables
}

// ZeroRuns is a block that codes Count ZRL symbols after its last
// non-zero coefficient.
type ZeroRuns struct {
	Block, Count int
}

// zigzag is the position in natural order of each coefficient in zig-zag
// order (T.81, Figure A.6).
var zigzag = [64]uint8{
	0, 1, 8, 16, 9, 2, 3, 10, 17, 24, 32, 25, 18, 11, 4, 5,
	12, 19, 26, 33, 40, 48, 41, 34, 27, 20, 13, 6, 7, 14, 21, 28,
	35, 42, 49, 56, 57, 50, 43, 36, 29, 22, 15, 23, 30, 37, 44, 51,
	58, 59, 52, 45, 38, 31, 39, 46, 53, 60, 61, 54, 47, 55, 62, 63,
}

// Progressive reports whether the frame is coded by the progressive
// process, which its SOF2 marker gives.
func (j *JPEG) Progressive() bool {
	for _, m := range j.Markers {
		if m == markerSOF2 {
			return true
		}
	}
	return false
}

// mcus returns the number of MCUs of the frame across and down, and the
// largest sampling factors (T.81, Section A.2.4).
func mcus(width, height int, comps []Component) (x, y, hmax, vmax int) {
	hmax, vmax = 1, 1
	for _, c := range comps {
		hmax, vmax = max(hmax, c.H), max(vmax, c.V)
	}
	return (width + 8*hmax - 1) / (8 * hmax), (height + 8*vmax - 1) / (8 * vmax), hmax, vmax
}

// scanSize returns the number of MCUs across and down that a scan codes:
// those of the frame for a scan of several components, and the blocks
// that cover the component for a scan of one (T.81, Section A.2.2).
func (j *JPEG) scanSize(s *Scan) (x, y int) {
	mx, my, hmax, vmax := mcus(j.Width, j.Height, j.Components)
	if len(s.Components) > 1 {
		return mx, my
	}
	c := &j.Components[s.Components[0].Component]
	return (j.Width*c.H + 8*hmax - 1) / (8 * hmax), (j.Height*c.V + 8*vmax - 1) / (8 * vmax)
}
