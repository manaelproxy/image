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

package avif

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"testing"

	"manael.org/x/image/internal/heif"
	"manael.org/x/image/internal/ycbcr"
)

// gridTile returns the colour image item of the file that Encode writes
// for m, read with its data, as a tile of a grid.
func gridTile(t *testing.T, m image.Image) heif.Image {
	t.Helper()
	var buf bytes.Buffer
	if err := Encode(&buf, m, &Options{Quality: 60}); err != nil {
		t.Fatal(err)
	}
	f, err := heif.Read(bytes.NewReader(buf.Bytes()), heif.WithData)
	if err != nil {
		t.Fatal(err)
	}
	return f.Primary
}

// gridOf returns a grid of rows × columns of tiles of the size w × h
// with the output size ow × oh, with the tile at row r and column c from
// tile(r, c).
func gridOf(t *testing.T, rows, columns, w, h, ow, oh int, tile func(r, c int) image.Image) *heif.Image {
	t.Helper()
	g := &heif.Grid{Rows: rows, Columns: columns}
	for i := range rows * columns {
		m := tile(i/columns, i%columns)
		if b := m.Bounds(); b.Dx() != w || b.Dy() != h {
			t.Fatalf("tile of %v, want %d × %d", b, w, h)
		}
		g.Tiles = append(g.Tiles, gridTile(t, m))
	}
	return &heif.Image{Width: uint32(ow), Height: uint32(oh), Config: g.Tiles[0].Config, Grid: g}
}

// colourTile returns a w × h RGBA image of a gradient that differs with
// r and c, so that a tile placed in the wrong cell shows.
func colourTile(w, h int) func(r, c int) image.Image {
	return func(r, c int) image.Image {
		m := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				m.SetRGBA(x, y, color.RGBA{uint8(40*c + 3*x), uint8(60*r + 5*y), uint8(90 * (r + c)), 0xff})
			}
		}
		return m
	}
}

// grayTile returns a w × h grey image as colourTile does.
func grayTile(w, h int) func(r, c int) image.Image {
	return func(r, c int) image.Image {
		m := image.NewGray(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				m.SetGray(x, y, color.Gray{uint8(70*r + 30*c + 2*x + 3*y)})
			}
		}
		return m
	}
}

// TestGridDecode checks that the image of a grid is the frames of its
// tiles, decoded on their own, laid out row by row and cropped to its
// output size, and that frameSize is the size of the tiles together.
func TestGridDecode(t *testing.T) {
	for _, c := range []struct {
		name                string
		rows, columns, w, h int
		outWidth, outHeight int
		tile                func(w, h int) func(r, c int) image.Image
	}{
		{"4:2:0", 2, 3, 16, 12, 48, 24, colourTile},
		{"4:2:0 cropped to an odd size", 2, 3, 16, 12, 37, 13, colourTile},
		{"4:2:0 of an odd size in one column", 3, 1, 17, 12, 17, 35, colourTile},
		{"4:2:0 of an odd size in one row", 1, 2, 16, 11, 31, 11, colourTile},
		{"monochrome of an odd size", 2, 2, 17, 13, 33, 26, grayTile},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := gridOf(t, c.rows, c.columns, c.w, c.h, c.outWidth, c.outHeight, c.tile(c.w, c.h))
			it, err := parseImage(m)
			if err != nil {
				t.Fatal(err)
			}
			if w, h := it.frameSize(); w != c.columns*c.w || h != c.rows*c.h {
				t.Errorf("frameSize %d × %d, want %d × %d", w, h, c.columns*c.w, c.rows*c.h)
			}
			got, err := it.decode()
			if err != nil {
				t.Fatal(err)
			}
			if got.Width != c.outWidth || got.Height != c.outHeight {
				t.Fatalf("%d × %d, want %d × %d", got.Width, got.Height, c.outWidth, c.outHeight)
			}
			for i := range m.Grid.Tiles {
				img, err := parseItem(&m.Grid.Tiles[i])
				if err != nil {
					t.Fatal(err)
				}
				p, err := img.Decode()
				if err != nil {
					t.Fatal(err)
				}
				checkGridTile(t, got, p, i%c.columns*c.w, i/c.columns*c.h)
			}
		})
	}
}

// checkGridTile checks that the samples of the tile p are those of got
// at (x0, y0), as far as got reaches.
func checkGridTile(t *testing.T, got, p *ycbcr.Planes, x0, y0 int) {
	t.Helper()
	checkGridPlane(t, "Y", got.Y, got.YStride, got.Width, got.Height, p.Y, p.YStride, p.Width, p.Height, x0, y0)
	if !got.Monochrome {
		cw, ch := (got.Width+1)/2, (got.Height+1)/2
		tw, th := (p.Width+1)/2, (p.Height+1)/2
		checkGridPlane(t, "Cb", got.Cb, got.CStride, cw, ch, p.Cb, p.CStride, tw, th, x0/2, y0/2)
		checkGridPlane(t, "Cr", got.Cr, got.CStride, cw, ch, p.Cr, p.CStride, tw, th, x0/2, y0/2)
	}
}

// checkGridPlane checks that the w × h samples of src are those of the
// dw × dh plane dst at (x0, y0), as far as dst reaches.
func checkGridPlane(t *testing.T, name string, dst []uint16, dstStride, dw, dh int, src []uint16, srcStride, w, h, x0, y0 int) {
	t.Helper()
	for y := range min(h, dh-y0) {
		for x := range min(w, dw-x0) {
			if g, want := dst[(y0+y)*dstStride+x0+x], src[y*srcStride+x]; g != want {
				t.Fatalf("%s sample (%d, %d) is %d, want %d", name, x0+x, y0+y, g, want)
			}
		}
	}
}

// TestGridErrors checks the grids whose tiles parseImage does not
// compose: tiles whose sequence headers convert their samples
// differently, and with subsampled chroma, tiles of an odd size in a
// direction in which a tile follows another, whose chroma samples would
// straddle two tiles.
func TestGridErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		grid func(t *testing.T) *heif.Image
	}{
		{"odd width in two columns", func(t *testing.T) *heif.Image {
			return gridOf(t, 1, 2, 17, 12, 34, 12, colourTile(17, 12))
		}},
		{"odd height in two rows", func(t *testing.T) *heif.Image {
			return gridOf(t, 2, 1, 16, 13, 16, 26, colourTile(16, 13))
		}},
		{"tiles of different bit depths", func(t *testing.T) *heif.Image {
			return gridOf(t, 1, 2, 16, 12, 32, 12, func(r, c int) image.Image {
				m := colourTile(16, 12)(r, c)
				if c == 0 {
					return m
				}
				m16 := image.NewRGBA64(m.Bounds())
				for y := range 12 {
					for x := range 16 {
						m16.Set(x, y, m.At(x, y))
					}
				}
				return m16
			})
		}},
		{"monochrome and colour tiles", func(t *testing.T) *heif.Image {
			return gridOf(t, 1, 2, 16, 12, 32, 12, func(r, c int) image.Image {
				if c == 0 {
					return grayTile(16, 12)(r, c)
				}
				return colourTile(16, 12)(r, c)
			})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var ue UnsupportedError
			if _, err := parseImage(c.grid(t)); !errors.As(err, &ue) {
				t.Errorf("parseImage: %v, want an UnsupportedError", err)
			}
		})
	}
}

// TestGridAlphaFrameSize checks that the frame size of a file whose
// alpha grid has tiles that are together larger than the colour image,
// cropped to its size, is that of the alpha tiles, which Decode decodes,
// so that a budget checked against it covers them.
func TestGridAlphaFrameSize(t *testing.T) {
	color := gridTile(t, colourTile(32, 24)(0, 0))
	alpha := gridOf(t, 1, 1, 48, 40, 32, 24, grayTile(48, 40))
	f, err := parse(&heif.File{Primary: color, Alpha: alpha}, false)
	if err != nil {
		t.Fatal(err)
	}
	if w, h := f.frameSize(); w != 48 || h != 40 {
		t.Errorf("frameSize %d × %d, want the 48 × 40 of the alpha tiles", w, h)
	}
	m, err := decode(f)
	if err != nil {
		t.Fatal(err)
	}
	if b := m.Bounds(); b.Dx() != 32 || b.Dy() != 24 {
		t.Errorf("image of %v, want 32 × 24", b)
	}
}
