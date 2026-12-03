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

package imagetest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"testing"
)

// TestDeepStable pins the images that Deep makes of the corpus, as
// TestCorpusStable pins the corpus, in one hash over all of them.
func TestDeepStable(t *testing.T) {
	const want = "c4a4ff1d67607d5095113f0b7f429ec23b26950a9042f036026cd06f127e5621"
	h := sha256.New()
	for _, c := range Corpus() {
		h.Write([]byte(c.Name + " " + pixelHash(Deep(c.Image)) + "\n"))
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		t.Errorf("hash of the deep corpus %s, want %s", got, want)
	}
}

// TestDeep checks the types that Deep returns, that its images keep the
// bounds and the opacity of the corpus's, and that their samples hold
// the 8-bit values in their high bits and are not all of the form
// v × 0x101.
func TestDeep(t *testing.T) {
	for _, c := range Corpus() {
		d := Deep(c.Image)
		var want string
		switch c.Image.(type) {
		case *image.Gray:
			want = "*image.Gray16"
		case *image.RGBA:
			want = "*image.RGBA64"
		default:
			want = "*image.NRGBA64"
		}
		if got := fmt.Sprintf("%T", d); got != want {
			t.Errorf("%s: %s, want %s", c.Name, got, want)
		}
		if d.Bounds() != c.Image.Bounds() {
			t.Errorf("%s: bounds %v, want %v", c.Name, d.Bounds(), c.Image.Bounds())
		}
		if Opaque(d) != Opaque(c.Image) {
			t.Errorf("%s: opaque %v, want %v", c.Name, Opaque(d), Opaque(c.Image))
		}
		b := d.Bounds()
		deep := false
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, _, _, _ := storedColor(d.At(x, y))
				r8, _, _, _ := storedColor(c.Image.At(x, y))
				if _, ok := d.(*image.RGBA64); !ok && r>>8 != r8>>8 {
					t.Fatalf("%s: red at (%d, %d) %#04x, want %#02x in the high byte", c.Name, x, y, r, r8>>8)
				}
				deep = deep || r%0x101 != 0
			}
		}
		if !deep {
			t.Errorf("%s: every red sample is 8 bits wide", c.Name)
		}
	}
}
