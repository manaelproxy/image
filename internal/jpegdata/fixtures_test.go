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

import (
	"bytes"
	"image"
	"image/jpeg"
	"testing"
)

// testMaxBlocks bounds the frames that the tests decode.
const testMaxBlocks = 1 << 20

// baseline returns the JPEG file that image/jpeg writes from m.
func baseline(tb testing.TB, m image.Image, quality int) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, m, &jpeg.Options{Quality: quality}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// encode returns the file that Encode writes from j.
func encode(tb testing.TB, j *JPEG) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, j); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// testRNG is a xorshift generator for the synthetic frames.
type testRNG struct{ s uint64 }

func (r *testRNG) intn(n int) int {
	r.s ^= r.s << 13
	r.s ^= r.s >> 7
	r.s ^= r.s << 17
	return int(r.s % uint64(n))
}

// fixedTables returns Huffman tables whose codes all have one length: a
// DC table of the 12 categories of 8-bit samples, and an AC table of
// every symbol that a sequential or a progressive scan codes, the
// end-of-band runs, ZRL and the coefficients of categories 1 to 10
// after runs of 0 to 15 zeros. If short is set, the AC table gives
// the first 64 of them codes of 7 bits instead, so that a scan coded
// with it differs from one coded with the other.
func fixedTables(th int, short bool) []HuffmanTable {
	dc := HuffmanTable{Tc: 0, Th: th}
	dc.Counts[3] = 12
	for v := range 12 {
		dc.Values = append(dc.Values, uint8(v))
	}
	ac := HuffmanTable{Tc: 1, Th: th}
	for r := range 15 {
		ac.Values = append(ac.Values, uint8(r<<4))
	}
	ac.Values = append(ac.Values, 0xf0)
	for r := range 16 {
		for s := 1; s <= 10; s++ {
			ac.Values = append(ac.Values, uint8(r<<4|s))
		}
	}
	if short {
		ac.Counts[6], ac.Counts[7] = 64, uint8(len(ac.Values)-64)
	} else {
		ac.Counts[7] = uint8(len(ac.Values))
	}
	return []HuffmanTable{dc, ac}
}

// synthetic returns a frame of width × height of the given sampling
// factors, with sparse coefficients drawn from seed, quantisation tables
// of ones and the fixed Huffman tables, and no scans.
func synthetic(width, height int, sampling [][2]int, seed uint64) *JPEG {
	j := &JPEG{Width: width, Height: height}
	for i, hv := range sampling {
		j.Components = append(j.Components, Component{ID: i + 1, H: hv[0], V: hv[1]})
	}
	mx, my, hmax, vmax := mcus(width, height, j.Components)
	r := &testRNG{s: seed*0x9e3779b97f4a7c15 + 1}
	for i := range j.Components {
		c := &j.Components[i]
		c.BlocksX, c.BlocksY = mx*c.H, my*c.V
		c.Coeffs = make([]int16, c.BlocksX*c.BlocksY*64)
		// The blocks past those that cover the component, which only a
		// scan of several components codes, are left zero, so that
		// every scan script codes the same coefficients.
		w, h := (width*c.H+8*hmax-1)/(8*hmax), (height*c.V+8*vmax-1)/(8*vmax)
		for b := range c.BlocksX * c.BlocksY {
			if b%c.BlocksX >= w || b/c.BlocksX >= h {
				continue
			}
			block := c.Coeffs[b*64:][:64]
			block[0] = int16(r.intn(801) - 400)
			for k := 1; k < 64; k++ {
				// Fewer and smaller coefficients at higher frequencies,
				// and some blocks of none.
				if r.intn(64+8*k) < 40 && b%7 != 3 {
					block[zigzag[k]] = int16(r.intn(2*(200-3*k)+1) - (200 - 3*k))
				}
			}
		}
	}
	var q QuantTable
	for k := range q.Values {
		q.Values[k] = 1
	}
	j.QuantTables = [][]QuantTable{{q}}
	j.HuffmanTables = [][]HuffmanTable{fixedTables(0, false)}
	j.Markers = []byte{markerDQT, markerSOF0, markerDHT}
	return j
}

// withScans returns a copy of j, which has no scans, coded in scans, by
// the progressive process if progressive is set.
func withScans(j *JPEG, scans []Scan, progressive bool) *JPEG {
	k := *j
	k.Markers = append([]byte(nil), j.Markers...)
	for i, m := range k.Markers {
		if m == markerSOF0 && progressive {
			k.Markers[i] = markerSOF2
		}
	}
	k.Scans = scans
	for range scans {
		k.Markers = append(k.Markers, markerSOS)
	}
	k.Markers = append(k.Markers, markerEOI)
	return &k
}

// allComponents returns scan components of every component of j, with
// Huffman tables 0.
func allComponents(j *JPEG) []ScanComponent {
	var cs []ScanComponent
	for i := range j.Components {
		cs = append(cs, ScanComponent{Component: i})
	}
	return cs
}

// sequentialScans returns one scan of every component, or a scan of
// each if separate is set.
func sequentialScans(j *JPEG, separate bool) []Scan {
	if !separate {
		return []Scan{{Components: allComponents(j), Se: 63}}
	}
	var ss []Scan
	for i := range j.Components {
		ss = append(ss, Scan{Components: []ScanComponent{{Component: i}}, Se: 63})
	}
	return ss
}

// progressiveScans returns the scans of a progressive frame: with
// successive approximation, the DC coefficients at Al 1 then 0 and the
// AC coefficients of the first component in two bands at Al 2 and of
// the others at Al 1, refined to 0; without, the DC coefficients of each
// component in a scan of its own and the AC coefficients in two bands.
func progressiveScans(j *JPEG, approximation bool) []Scan {
	one := func(i, ss, se, ah, al int) Scan {
		return Scan{Components: []ScanComponent{{Component: i}}, Ss: ss, Se: se, Ah: ah, Al: al}
	}
	var ss []Scan
	if !approximation {
		for i := range j.Components {
			ss = append(ss, one(i, 0, 0, 0, 0))
		}
		for i := range j.Components {
			ss = append(ss, one(i, 1, 9, 0, 0), one(i, 10, 63, 0, 0))
		}
		return ss
	}
	ss = append(ss, Scan{Components: allComponents(j), Al: 1})
	ss = append(ss, one(0, 1, 5, 0, 2))
	for i := 1; i < len(j.Components); i++ {
		ss = append(ss, one(i, 1, 63, 0, 1))
	}
	ss = append(ss, one(0, 6, 63, 0, 2), one(0, 1, 63, 2, 1))
	ss = append(ss, Scan{Components: allComponents(j), Ah: 1})
	for i := len(j.Components) - 1; i >= 0; i-- {
		ss = append(ss, one(i, 1, 63, 1, 0))
	}
	return ss
}

// scanBlocks returns the coefficients of the blocks of scan s of j, in
// the order the scan codes them.
func scanBlocks(j *JPEG, s *Scan) [][]int16 {
	var blocks [][]int16
	mx, my := j.scanSize(s)
	for m := range mx * my {
		for _, sc := range s.Components {
			c := &j.Components[sc.Component]
			h, v := c.H, c.V
			if len(s.Components) == 1 {
				h, v = 1, 1
			}
			for by := range v {
				for bx := range h {
					x, y := m%mx*h+bx, m/mx*v+by
					blocks = append(blocks, c.Coeffs[(y*c.BlocksX+x)*64:][:64])
				}
			}
		}
	}
	return blocks
}
