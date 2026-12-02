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

import "testing"

// TestLowerMVPrecision checks the lower precision process of Section
// 7.10.2.10: with force_integer_mv it rounds to whole samples, halves
// towards zero, without allow_high_precision_mv to quarter samples,
// towards zero, and with it it changes nothing.
func TestLowerMVPrecision(t *testing.T) {
	for _, tc := range []struct {
		name          string
		integer, high bool
		cases         [][2]int32
	}{
		{"force_integer_mv", true, false, [][2]int32{
			{0, 0}, {8, 8}, {-8, -8}, {4, 0}, {5, 8}, {3, 0}, {-4, 0}, {-5, -8}, {12, 8}, {-13, -16}, {11, 8},
		}},
		{"quarter samples", false, false, [][2]int32{{0, 0}, {1, 0}, {-1, 0}, {2, 2}, {3, 2}, {-3, -2}, {-6, -6}, {7, 6}}},
		{"allow_high_precision_mv", false, true, [][2]int32{{0, 0}, {1, 1}, {-1, -1}, {3, 3}, {-7, -7}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &tileCoder{f: &frameState{hdr: &FrameHeader{ForceIntegerMV: tc.integer, AllowHighPrecisionMV: tc.high}}}
			for _, v := range tc.cases {
				in, want := v[0], v[1]
				if got := c.lowerMVPrecision(motionVector{in, -in}); got != (motionVector{want, -want}) {
					t.Errorf("%d: %v, want %d", in, got, want)
				}
			}
		})
	}
}

// TestMVComponent writes every difference that read_mv_component() can
// code at each precision, those of 1/8, 1/4 and whole samples, with the
// tile syntax, and checks that reading them gives them back.
func TestMVComponent(t *testing.T) {
	for _, tc := range []struct {
		name          string
		integer, high bool
		unit          int32
	}{
		{"force_integer_mv", true, false, 8},
		{"quarter samples", false, false, 2},
		{"allow_high_precision_mv", false, true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hdr := &FrameHeader{ForceIntegerMV: tc.integer, AllowHighPrecisionMV: tc.high}
			var values []int32
			for v := tc.unit; v <= 1<<14; v += tc.unit {
				values = append(values, v, -v)
			}
			w := &tileCoder{f: &frameState{hdr: hdr}, cdf: newDefaultCDFs(0), enc: &symbolEncoder{}}
			w.enc.init(false)
			for i, v := range values {
				w.mvComponent(&w.cdf.mv[0], i&1, v)
			}
			data := w.enc.finish()
			var dec symbolDecoder
			dec.init(data, false)
			r := &tileCoder{f: &frameState{hdr: hdr}, cdf: newDefaultCDFs(0), dec: &dec}
			for i, v := range values {
				if got := r.mvComponent(&r.cdf.mv[0], i&1, 0); got != v {
					t.Fatalf("difference %d read as %d", v, got)
				}
			}
			if err := dec.exit(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestSetupGlobalMV checks the setup global MV process of Section
// 7.10.2.1: none for INTRA_FRAME or IDENTITY, the translation of
// TRANSLATION, its row from gm_params[ ref ][ 0 ] as the process takes
// it, and for ROTZOOM the motion of the centre of the block, rounded to
// the precision of the frame.
func TestSetupGlobalMV(t *testing.T) {
	one := int32(1 << warpedModelPrecBits)
	for _, tc := range []struct {
		name  string
		ref   int8
		typ   GlobalMotionType
		gm    [6]int32
		high  bool
		block block
		want  motionVector
	}{
		{"intra", intraFrame, Translation, [6]int32{8 << 13, 8 << 13, one, 0, 0, one}, true, block{miSize: block8x8}, motionVector{}},
		{"identity", lastFrame, Identity, [6]int32{0, 0, one, 0, 0, one}, true, block{miSize: block8x8}, motionVector{}},
		{"translation", lastFrame, Translation, [6]int32{3 << 13, -5 << 13, one, 0, 0, one}, true, block{miSize: block8x8}, motionVector{3, -5}},
		{"translation in quarter samples", lastFrame, Translation, [6]int32{3 << 13, -5 << 13, one, 0, 0, one}, false, block{miSize: block8x8}, motionVector{2, -4}},
		// The centre of a 16 × 16 block at 32, 64 is 39, 71: xc is
		// 2000 * 39 + 1000 * 71 + 3072 = 152072 and yc is
		// -1000 * 39 + 2000 * 71 - 7168 = 95832, in units of 1 << 16,
		// which round to 19 and 12 eighths of a sample, or 9 and 6
		// quarters.
		{"rotation and zoom", lastFrame, RotZoom, [6]int32{3 << 10, -7 << 10, one + 2000, 1000, -1000, one + 2000}, true,
			block{miRow: 16, miCol: 8, miSize: block16x16}, motionVector{12, 19}},
		{"rotation and zoom in quarter samples", lastFrame, RotZoom, [6]int32{3 << 10, -7 << 10, one + 2000, 1000, -1000, one + 2000}, false,
			block{miRow: 16, miCol: 8, miSize: block16x16}, motionVector{12, 18}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hdr := &FrameHeader{AllowHighPrecisionMV: tc.high}
			hdr.GmType[lastFrame], hdr.GmParams[lastFrame] = tc.typ, tc.gm
			c := &tileCoder{f: &frameState{hdr: hdr}, b: tc.block}
			c.b.refFrame = [2]int8{tc.ref, noneFrame}
			if got := c.setupGlobalMV(0); got != tc.want {
				t.Errorf("%v, want %v", got, tc.want)
			}
		})
	}
}
