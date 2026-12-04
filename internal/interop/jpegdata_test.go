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

//go:build interop

package interop

import (
	"fmt"
	"image"
	"image/draw"
	"path/filepath"
	"testing"

	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jpegdata"
)

// jpegMaxBlocks bounds the frames that the tests parse.
const jpegMaxBlocks = 1 << 24

// TestJPEGDataDjxl parses the JPEG files that djxl writes from the
// pixels of every corpus image with libjpeg and with sjpeg, two
// encoders independent of this repository, at qualities 50 and 95, the
// images with alpha over black, since sjpeg codes no alpha.
// jpegdata.Decode checks that it writes each again byte for byte.
func TestJPEGDataDjxl(t *testing.T) {
	for _, c := range imagetest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			dir := t.TempDir()
			m := c.Image
			if !imagetest.Opaque(m) {
				b := m.Bounds()
				o := image.NewRGBA(b)
				draw.Draw(o, b, image.Black, image.Point{}, draw.Src)
				draw.Draw(o, b, m, b.Min, draw.Over)
				m = o
			}
			writeFile(t, dir, "in.jxl", cjxlEncode(t, dir, inputPNG(t, m), "-d", "0"))
			for _, q := range []int{50, 95} {
				for _, encoder := range []string{"libjpeg", "sjpeg"} {
					args := []string{"--quiet", "-q", fmt.Sprint(q)}
					if encoder == "sjpeg" {
						args = append(args, "--use_sjpeg")
					}
					djxl.run(t, dir, append(args, "in.jxl", "out.jpg")...)
					data := readFile(t, filepath.Join(dir, "out.jpg"))
					j, err := jpegdata.Decode(data, jpegMaxBlocks)
					if err != nil {
						t.Fatalf("%s at quality %d: %v", encoder, q, err)
					}
					b := c.Image.Bounds()
					if j.Width != b.Dx() || j.Height != b.Dy() {
						t.Errorf("%s at quality %d: a frame of %dx%d", encoder, q, j.Width, j.Height)
					}
				}
			}
		})
	}
}

// TestJPEGDataConformance parses the JPEG files that djxl reconstructs
// from the recompressed JPEG files of the libjxl conformance suite,
// which jpegdata.Decode checks it writes again byte for byte.
func TestJPEGDataConformance(t *testing.T) {
	root := jxlConformanceDir(t)
	for _, name := range jxlVarDCTConformance {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			djxl.run(t, dir, "--quiet", "--reconstruct_jpeg", filepath.Join(root, "testcases", name, "input.jxl"), "out.jpg")
			data := readFile(t, filepath.Join(dir, "out.jpg"))
			if _, err := jpegdata.Decode(data, jpegMaxBlocks); err != nil {
				t.Fatal(err)
			}
		})
	}
}
