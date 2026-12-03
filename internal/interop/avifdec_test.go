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
	"bytes"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"manael.org/x/image/avif"
	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/imagetest"
)

// avifDecodeVariants are the avifenc settings that TestAVIFDecodeAvifdec
// encodes the corpus with besides ycbcrDecodeVariants: film grain, which
// the output process adds to the decoded frame, and four tiles, which
// avif.Decode decodes in as many goroutines.
var avifDecodeVariants = []struct {
	name string
	args []string
}{
	{"film-grain", []string{"-d", "8", "-y", "420", "-a", "film-grain-test=1"}},
	{"10-bit-film-grain", []string{"-d", "10", "-y", "420", "-a", "film-grain-test=1"}},
	{"tiles", []string{"-d", "8", "-y", "420", "--tilerowslog2", "1", "--tilecolslog2", "1"}},
}

// TestAVIFDecodeAvifdec encodes the corpus with avifenc in each of
// ycbcrDecodeVariants and avifDecodeVariants, and checks that avif.Decode
// returns exactly the image that ycbcr.ToImage converts the planes that
// avifdec writes to: the AV1 specification defines the decoded samples
// bit for bit, so the image is of the same type with the same pixels.
// DecodeConfig must return its colour model and size.
func TestAVIFDecodeAvifdec(t *testing.T) {
	type variant struct {
		name string
		args []string
	}
	var variants []variant
	for _, v := range ycbcrDecodeVariants {
		variants = append(variants, variant{v.name, v.args})
	}
	for _, v := range avifDecodeVariants {
		variants = append(variants, variant{v.name, v.args})
	}
	for _, c := range imagetest.Corpus() {
		opaque := isOpaque(c.Image)
		for _, v := range variants {
			if opaque && bytes.Contains([]byte(v.name), []byte("premultiplied")) {
				continue
			}
			t.Run(c.Name+"/"+v.name, func(t *testing.T) {
				data := avifencEncode(t, c.Image, append([]string{"-q", "75", "--qalpha", "75", "-s", "10"}, v.args...)...)
				checkAVIFDecode(t, data)
			})
		}
	}
}

// TestAVIFDecodeFixtures checks that avif.Decode returns for each file
// under avif/testdata, which the tests of the avif package pin by pixel
// hash, the image that ycbcr.ToImage converts avifdec's planes to, or
// the UnsupportedError for a file whose colour ToImage does not convert.
func TestAVIFDecodeFixtures(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "avif", "testdata", "*.avif"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no files under avif/testdata")
	}
	for _, name := range files {
		t.Run(filepath.Base(name), func(t *testing.T) {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			checkAVIFDecode(t, data)
		})
	}
}

// checkAVIFDecode checks that avif.Decode and avif.DecodeConfig return
// for data the image that ycbcr.ToImage converts avifdec's planes to,
// and its colour model and size, or both the UnsupportedError for a
// file that ToImage does not convert. It also checks that a frame whose
// sequence header asks for film grain applies it, and that the file
// avifenc wrote with tiles has them, so that the variants test what
// they are named for.
func checkAVIFDecode(t *testing.T, data []byte) {
	t.Helper()
	f, d := readAVIFDescription(t, data)
	want, wantErr := planesToImage(t, data, d, f)
	got, err := decodeSafely(avifDecoders[0], data)
	cfg, cfgErr := avif.DecodeConfig(bytes.NewReader(data))
	if wantErr != nil {
		var ue, cue avif.UnsupportedError
		if !errors.As(err, &ue) || !errors.As(cfgErr, &cue) {
			t.Fatalf("Decode: %v, DecodeConfig: %v; want the UnsupportedError for %v", err, cfgErr, wantErr)
		}
		return
	}
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if cfgErr != nil {
		t.Fatalf("DecodeConfig: %v", cfgErr)
	}
	if err := sameImage(got, want); err != nil {
		t.Errorf("against avifdec: %v", err)
	}
	if b := got.Bounds(); cfg.Width != b.Dx() || cfg.Height != b.Dy() || cfg.ColorModel != got.ColorModel() {
		t.Errorf("DecodeConfig %d × %d with %v, want %d × %d with the colour model of %T", cfg.Width, cfg.Height, cfg.ColorModel, b.Dx(), b.Dy(), got)
	}
	m, err := av1.ParseImage(f.Primary.Data)
	if err != nil {
		t.Fatal(err)
	}
	if m.Sequence.FilmGrainParamsPresent != m.Header.FilmGrain.ApplyGrain {
		t.Errorf("film_grain_params_present %t, but apply_grain %t", m.Sequence.FilmGrainParamsPresent, m.Header.FilmGrain.ApplyGrain)
	}
	if b := got.Bounds(); b.Dx() > 64 && b.Dy() > 64 && bytes.Contains([]byte(t.Name()), []byte("tiles")) && m.Header.TileInfo.NumTiles() < 2 {
		t.Errorf("%d tiles, want several", m.Header.TileInfo.NumTiles())
	}
}

// avifdecToImage returns the image that ycbcr.ToImage converts the
// planes that avifdec writes for data to, with the colour description
// that ycbcr.Describe chooses for the file.
func avifdecToImage(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	f, d := readAVIFDescription(tb, data)
	m, err := planesToImage(tb, data, d, f)
	if err != nil {
		tb.Fatal(err)
	}
	return m
}

// sameImage reports how got differs from want in type, bounds or the
// 16-bit RGBA of any pixel.
func sameImage(got, want image.Image) error {
	if fmt.Sprintf("%T", got) != fmt.Sprintf("%T", want) {
		return fmt.Errorf("%T, want %T", got, want)
	}
	b := got.Bounds()
	if b != want.Bounds() {
		return fmt.Errorf("bounds %v, want %v", b, want.Bounds())
	}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, a := got.At(x, y).RGBA()
			wr, wg, wb, wa := want.At(x, y).RGBA()
			if r != wr || g != wg || bl != wb || a != wa {
				return fmt.Errorf("pixel (%d, %d) is %v, want %v", x, y, got.At(x, y), want.At(x, y))
			}
		}
	}
	return nil
}
