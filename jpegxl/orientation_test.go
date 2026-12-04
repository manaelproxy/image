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

package jpegxl

import (
	"bytes"
	"image"
	"testing"

	"manael.org/x/image/internal/jxl"
)

// TestOrientation codes an image of 3 × 2 pixels, ABC above DEF, with
// each orientation of the image header, and checks the image that Decode
// returns against the layout that Exif gives each orientation, and the
// size that DecodeConfig returns.
func TestOrientation(t *testing.T) {
	const a, b, c, d, e, f = 10, 20, 30, 40, 50, 60
	for o, want := range map[uint32][][]uint8{
		1: {{a, b, c}, {d, e, f}},
		2: {{c, b, a}, {f, e, d}},
		3: {{f, e, d}, {c, b, a}},
		4: {{d, e, f}, {a, b, c}},
		5: {{a, d}, {b, e}, {c, f}},
		6: {{d, a}, {e, b}, {f, c}},
		7: {{f, c}, {e, b}, {d, a}},
		8: {{c, f}, {b, e}, {a, d}},
	} {
		hd := baseHeaders(t, 3, 2)
		hd.Metadata.Orientation = o
		hd.Metadata.ExtraChannels = nil
		hd.Metadata.Color.ColorSpace = jxl.Gray
		data := modularFile(t, hd, [][]int32{{a, b, c, d, e, f}})

		m, err := Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		g := m.(*image.Gray)
		w, h := len(want[0]), len(want)
		if g.Rect != image.Rect(0, 0, w, h) {
			t.Fatalf("orientation %d: bounds %v, want %d × %d", o, g.Rect, w, h)
		}
		for y, row := range want {
			if got := g.Pix[y*g.Stride : y*g.Stride+w]; !bytes.Equal(got, row) {
				t.Errorf("orientation %d: row %d is %v, want %v", o, y, got, row)
			}
		}
		cfg, err := DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != w || cfg.Height != h {
			t.Errorf("orientation %d: DecodeConfig = %+v, %v", o, cfg, err)
		}
	}
}
