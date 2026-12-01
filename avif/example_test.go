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

package avif_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"log"

	"manael.org/x/image/avif"
)

// An image with alpha is written with an alpha auxiliary image, which
// keeps its alpha exactly, while its colour is coded at the given
// quality. The file starts with an 'ftyp' box whose major brand is
// 'avif'.
func ExampleEncode() {
	m := image.NewNRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			m.SetNRGBA(x, y, color.NRGBA{R: uint8(4 * x), G: uint8(5 * y), B: 0x80, A: uint8(255 - 3*x)})
		}
	}

	var buf bytes.Buffer
	if err := avif.Encode(&buf, m, &avif.Options{Quality: 90}); err != nil {
		log.Fatal(err)
	}
	b := buf.Bytes()
	fmt.Printf("%s %s\n", b[4:8], b[8:12])
	// Output: ftyp avif
}
