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
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
)

// nagoyaCastlePNG is a photograph of Nagoya Castle, dedicated to the
// public domain under CC0 1.0. THIRD_PARTY.md records its origin and how it
// was prepared.
//
//go:embed testdata/nagoya-castle.png
var nagoyaCastlePNG []byte

// Kind classifies a corpus image by the content a codec has to handle.
type Kind int

const (
	// Photo is continuous-tone content with detail at every scale and fine
	// grain, standing in for natural photographs.
	Photo Kind = iota + 1
	// Illustration is flat colour with hard edges, thin lines and a small
	// palette.
	Illustration
	// Gradient is smooth ramps, where banding shows.
	Gradient
	// Alpha is content whose alpha channel matters: opaque images stored
	// with alpha, binary masks, ramps, full transparency and premultiplied
	// colour.
	Alpha
	// OddSize is dimensions that are not multiples of a block or
	// subsampling size, down to 1×1, and bounds that do not start at the
	// origin.
	OddSize
)

func (k Kind) String() string {
	switch k {
	case Photo:
		return "photo"
	case Illustration:
		return "illustration"
	case Gradient:
		return "gradient"
	case Alpha:
		return "alpha"
	case OddSize:
		return "odd-size"
	}
	return fmt.Sprintf("Kind(%d)", int(k))
}

// Case is one image of the corpus.
type Case struct {
	// Name is unique within the corpus and stable, so that it can name a
	// subtest or a benchmark.
	Name string
	Kind Kind
	// Source records the provenance of the image: the generator and its
	// parameters, or the file it was read from.
	Source string
	Image  image.Image
}

// Corpus returns the corpus. The images are built or decoded afresh on
// every call, so a test may modify them.
func Corpus() []Case {
	var cs []Case
	add := func(name string, kind Kind, source string, m image.Image) {
		cs = append(cs, Case{Name: name, Kind: kind, Source: "generated: " + source, Image: m})
	}

	castle, err := png.Decode(bytes.NewReader(nagoyaCastlePNG))
	if err != nil {
		panic("imagetest: decoding the embedded photograph: " + err.Error())
	}
	cs = append(cs, Case{
		Name:   "photo-nagoya-castle",
		Kind:   Photo,
		Source: "file: testdata/nagoya-castle.png, a photograph under CC0 1.0 (see THIRD_PARTY.md)",
		Image:  castle,
	})

	add("photo-rgba", Photo, "photo(256x192, seed 1) as *image.RGBA",
		toRGBA(photo(256, 192, 1)))
	add("photo-ycbcr420", Photo, "photo(256x192, seed 2) as *image.YCbCr 4:2:0",
		photoYCbCr(256, 192, 2))
	add("photo-gray", Photo, "photo(256x192, seed 3) luma as *image.Gray",
		toGray(photo(256, 192, 3)))

	add("illustration-nrgba", Illustration, "illustration(256x192, seed 4) as *image.NRGBA",
		illustration(256, 192, 4))
	add("illustration-paletted", Illustration, "illustration(256x192, seed 5) as *image.Paletted",
		toPaletted(illustration(256, 192, 5), illustrationPalette))

	add("gradient-horizontal", Gradient, "gradientRGB(256x64) as *image.RGBA",
		gradientRGB(256, 64))
	add("gradient-gray-vertical", Gradient, "gradientGray(64x256) as *image.Gray",
		gradientGray(64, 256))
	add("gradient-radial", Gradient, "gradientRadial(128x128) as *image.NRGBA",
		gradientRadial(128, 128))
	add("gradient-dark", Gradient, "gradientDark(256x64) as *image.NRGBA",
		gradientDark(256, 64))

	add("alpha-opaque-nrgba", Alpha, "photo(128x96, seed 6) as *image.NRGBA with alpha 255",
		photo(128, 96, 6))
	add("alpha-binary", Alpha, "illustration(128x96, seed 7) with a circular 0/255 mask over hidden colour",
		alphaBinary(128, 96, 7))
	add("alpha-ramp", Alpha, "photo(128x96, seed 8) with a horizontal alpha ramp",
		alphaRamp(128, 96, 8))
	add("alpha-transparent", Alpha, "noise(64x48, seed 9) with alpha 0 everywhere",
		alphaTransparent(64, 48, 9))
	add("alpha-premultiplied", Alpha, "photo(128x96, seed 10) with a vertical alpha ramp as *image.RGBA",
		toRGBA(alphaRampVertical(128, 96, 10)))
	add("alpha-columns", Alpha, "photo(96x64, seed 19) with random alpha repeated down each column, plus noise",
		alphaColumns(96, 64, 19))
	add("alpha-columns-rows", Alpha, "photo(96x64, seed 20) with alpha the sum of random columns and rows, plus noise",
		alphaColumnsRows(96, 64, 20))

	for i, d := range []image.Point{{1, 1}, {1, 37}, {37, 1}, {3, 5}, {17, 13}, {129, 67}} {
		seed := uint64(11 + i)
		add(fmt.Sprintf("odd-%dx%d", d.X, d.Y), OddSize,
			fmt.Sprintf("photo(%dx%d, seed %d) as *image.NRGBA", d.X, d.Y, seed),
			photo(d.X, d.Y, seed))
	}
	add("odd-ycbcr420-15x9", OddSize, "photo(15x9, seed 17) as *image.YCbCr 4:2:0",
		photoYCbCr(15, 9, 17))
	add("odd-offset-bounds", OddSize, "photo(80x60, seed 18) as *image.NRGBA, SubImage (5,3)-(68,44)",
		photo(80, 60, 18).SubImage(image.Rect(5, 3, 68, 44)))

	return cs
}

// Opaque reports whether every pixel of m has full alpha.
func Opaque(m image.Image) bool {
	if o, ok := m.(interface{ Opaque() bool }); ok {
		return o.Opaque()
	}
	b := m.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if _, _, _, a := m.At(x, y).RGBA(); a != 0xffff {
				return false
			}
		}
	}
	return true
}

// rng is SplitMix64. It is used instead of math/rand so that the corpus
// cannot change with the Go release.
type rng struct{ s uint64 }

func newRNG(seed uint64) *rng { return &rng{s: seed} }

func (r *rng) next() uint64 {
	r.s += 0x9e3779b97f4a7c15
	z := r.s
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	return z ^ z>>31
}

// intn returns a value in [0, n). The modulo bias is irrelevant here.
func (r *rng) intn(n int) int { return int(r.next() % uint64(n)) }

// noiseField is smooth value noise: random values on a lattice with the
// given cell size, interpolated with a smoothstep in integer arithmetic.
type noiseField struct {
	cell, cols int
	v          []int32
}

func newNoiseField(w, h, cell int, r *rng) *noiseField {
	cols := w/cell + 2
	rows := h/cell + 2
	f := &noiseField{cell: cell, cols: cols, v: make([]int32, cols*rows)}
	for i := range f.v {
		f.v[i] = int32(r.intn(256))
	}
	return f
}

// smooth maps t in [0, 256] to 3t² − 2t³, also in [0, 256].
func smooth(t int32) int32 { return t * t * (768 - 2*t) >> 16 }

// at returns the noise value at (x, y), in [0, 255].
func (f *noiseField) at(x, y int) int32 {
	gx, gy := x/f.cell, y/f.cell
	tx := smooth(int32(x%f.cell) * 256 / int32(f.cell))
	ty := smooth(int32(y%f.cell) * 256 / int32(f.cell))
	i := gy*f.cols + gx
	v00, v10 := f.v[i], f.v[i+1]
	v01, v11 := f.v[i+f.cols], f.v[i+f.cols+1]
	top := v00*(256-tx) + v10*tx
	bottom := v01*(256-tx) + v11*tx
	return (top*(256-ty) + bottom*ty) >> 16
}

// photoPlanes returns the luma and chroma planes of photo content: five
// octaves of value noise for luma, whose spectrum falls off with frequency
// as in natural images, two coarse fields for chroma, and grain.
func photoPlanes(w, h int, seed uint64) (yp, cb, cr []uint8) {
	r := newRNG(seed)
	var octaves [5]*noiseField
	for i := range octaves {
		octaves[i] = newNoiseField(w, h, 64>>i, r)
	}
	cbField := newNoiseField(w, h, 48, r)
	crField := newNoiseField(w, h, 40, r)

	yp = make([]uint8, w*h)
	cb = make([]uint8, w*h)
	cr = make([]uint8, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var l int32
			for i, f := range octaves {
				l += f.at(x, y) << (4 - i)
			}
			l = l/31 + int32(r.intn(9)) - 4
			i := y*w + x
			yp[i] = clamp8(l)
			cb[i] = clamp8(128 + (cbField.at(x, y)-128)*3/8)
			cr[i] = clamp8(128 + (crField.at(x, y)-128)*3/8)
		}
	}
	return yp, cb, cr
}

func photo(w, h int, seed uint64) *image.NRGBA {
	yp, cb, cr := photoPlanes(w, h, seed)
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range yp {
		rr, gg, bb := color.YCbCrToRGB(yp[i], cb[i], cr[i])
		copy(m.Pix[4*i:], []uint8{rr, gg, bb, 0xff})
	}
	return m
}

// photoYCbCr returns photo content stored as 4:2:0 YCbCr, as decoded from
// a JPEG, with each chroma sample taken from the top-left pixel it covers.
func photoYCbCr(w, h int, seed uint64) *image.YCbCr {
	yp, cb, cr := photoPlanes(w, h, seed)
	m := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := 0; y < h; y++ {
		copy(m.Y[y*m.YStride:], yp[y*w:(y+1)*w])
	}
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x += 2 {
			ci := m.COffset(x, y)
			m.Cb[ci] = cb[y*w+x]
			m.Cr[ci] = cr[y*w+x]
		}
	}
	return m
}

var illustrationPalette = color.Palette{
	color.NRGBA{0xf4, 0xf1, 0xe8, 0xff}, // background
	color.NRGBA{0x1d, 0x1d, 0x1b, 0xff},
	color.NRGBA{0xe6, 0x39, 0x46, 0xff},
	color.NRGBA{0x2a, 0x9d, 0x8f, 0xff},
	color.NRGBA{0x26, 0x46, 0x53, 0xff},
	color.NRGBA{0xe9, 0xc4, 0x6a, 0xff},
	color.NRGBA{0x45, 0x7b, 0x9d, 0xff},
	color.NRGBA{0xff, 0x00, 0x00, 0xff}, // saturated red, which chroma subsampling smears
}

// illustration draws filled rectangles and circles, 1-pixel lines and a
// 1-pixel checkerboard from illustrationPalette.
func illustration(w, h int, seed uint64) *image.NRGBA {
	r := newRNG(seed)
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	set := func(x, y int, c color.Color) {
		if x >= 0 && y >= 0 && x < w && y < h {
			m.Set(x, y, c)
		}
	}
	pick := func() color.Color { return illustrationPalette[1+r.intn(len(illustrationPalette)-1)] }
	for i := 0; i < w*h; i++ {
		m.Set(i%w, i/w, illustrationPalette[0])
	}
	for n := 0; n < 10; n++ {
		c := pick()
		x0, y0 := r.intn(w), r.intn(h)
		if n%2 == 0 {
			x1, y1 := x0+1+r.intn(w/3+1), y0+1+r.intn(h/3+1)
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					set(x, y, c)
				}
			}
			continue
		}
		rad := 2 + r.intn(min(w, h)/5+1)
		for y := y0 - rad; y <= y0+rad; y++ {
			for x := x0 - rad; x <= x0+rad; x++ {
				if (x-x0)*(x-x0)+(y-y0)*(y-y0) <= rad*rad {
					set(x, y, c)
				}
			}
		}
	}
	for n := 0; n < 8; n++ {
		c := pick()
		x0, y0 := r.intn(w), r.intn(h)
		switch n % 3 {
		case 0:
			for x := 0; x < w; x++ {
				set(x, y0, c)
			}
		case 1:
			for y := 0; y < h; y++ {
				set(x0, y, c)
			}
		default:
			for i := 0; i < w; i++ {
				set(x0+i, y0+i, c)
			}
		}
	}
	cx, cy := w/2, h/2
	for y := 0; y < min(16, h-cy); y++ {
		for x := 0; x < min(32, w-cx); x++ {
			if (x+y)%2 == 0 {
				set(cx+x, cy+y, illustrationPalette[1])
			} else {
				set(cx+x, cy+y, illustrationPalette[7])
			}
		}
	}
	return m
}

func gradientRGB(w, h int) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(x * 255 / max(w-1, 1))
			m.SetRGBA(x, y, color.RGBA{v, 255 - v, uint8(y * 255 / max(h-1, 1)), 0xff})
		}
	}
	return m
}

func gradientGray(w, h int) *image.Gray {
	m := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.SetGray(x, y, color.Gray{uint8(y * 255 / max(h-1, 1))})
		}
	}
	return m
}

func gradientRadial(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	cx, cy := w/2, h/2
	rmax := isqrt(cx*cx + cy*cy)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			d := min(isqrt((x-cx)*(x-cx)+(y-cy)*(y-cy))*255/rmax, 255)
			m.SetNRGBA(x, y, color.NRGBA{uint8(255 - d), uint8(d / 2), uint8(d), 0xff})
		}
	}
	return m
}

// gradientDark is a low-contrast ramp of 33 levels, where a codec that
// quantizes too coarsely produces visible bands.
func gradientDark(w, h int) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			v := uint8(16 + x*32/max(w-1, 1))
			m.SetNRGBA(x, y, color.NRGBA{v, v, v + 4, 0xff})
		}
	}
	return m
}

// alphaBinary masks an illustration with a circle. Outside it alpha is 0,
// but the colour is kept, so that an encoder that preserves invisible
// colour can be told apart from one that does not.
func alphaBinary(w, h int, seed uint64) *image.NRGBA {
	m := illustration(w, h, seed)
	cx, cy, rad := w/2, h/2, min(w, h)*2/5
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if (x-cx)*(x-cx)+(y-cy)*(y-cy) > rad*rad {
				m.Pix[m.PixOffset(x, y)+3] = 0
			}
		}
	}
	return m
}

func alphaRamp(w, h int, seed uint64) *image.NRGBA {
	m := photo(w, h, seed)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Pix[m.PixOffset(x, y)+3] = uint8(x * 255 / max(w-1, 1))
		}
	}
	return m
}

func alphaRampVertical(w, h int, seed uint64) *image.NRGBA {
	m := photo(w, h, seed)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Pix[m.PixOffset(x, y)+3] = uint8(y * 255 / max(h-1, 1))
		}
	}
	return m
}

func alphaTransparent(w, h int, seed uint64) *image.NRGBA {
	r := newRNG(seed)
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(m.Pix); i += 4 {
		v := r.next()
		m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3] = uint8(v), uint8(v>>8), uint8(v>>16), 0
	}
	return m
}

// alphaColumns gives photo(w, h, seed) an alpha of one random value for
// each column, with 0 or 1 of noise added at each pixel: alpha that a
// predictor from the pixel above codes best, for which an encoder of the
// 'ALPH' chunk of WebP chooses its vertical filter.
func alphaColumns(w, h int, seed uint64) *image.NRGBA {
	m := photo(w, h, seed)
	r := newRNG(seed)
	cols := make([]int, w)
	for x := range cols {
		cols[x] = r.intn(255)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Pix[m.PixOffset(x, y)+3] = uint8(cols[x] + r.intn(2))
		}
	}
	return m
}

// alphaColumnsRows gives photo(w, h, seed) an alpha that is the sum of a
// random value for each column and one for each row, at most 126 each,
// with 0 to 3 of noise added at each pixel: alpha that the gradient
// predictor, left plus above less above-left, codes best, for which an
// encoder of the 'ALPH' chunk of WebP chooses its gradient filter.
func alphaColumnsRows(w, h int, seed uint64) *image.NRGBA {
	m := photo(w, h, seed)
	r := newRNG(seed)
	cols, rows := make([]int, w), make([]int, h)
	for x := range cols {
		cols[x] = r.intn(127)
	}
	for y := range rows {
		rows[y] = r.intn(127)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			m.Pix[m.PixOffset(x, y)+3] = uint8(cols[x] + rows[y] + r.intn(4))
		}
	}
	return m
}

func toRGBA(src image.Image) *image.RGBA {
	b := src.Bounds()
	m := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			m.Set(x, y, src.At(x, y))
		}
	}
	return m
}

func toGray(src image.Image) *image.Gray {
	b := src.Bounds()
	m := image.NewGray(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			m.Set(x, y, src.At(x, y))
		}
	}
	return m
}

// toPaletted converts src, whose colours must all be in p, to an
// *image.Paletted.
func toPaletted(src image.Image, p color.Palette) *image.Paletted {
	b := src.Bounds()
	m := image.NewPaletted(b, p)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			m.SetColorIndex(x, y, uint8(p.Index(src.At(x, y))))
		}
	}
	return m
}

func clamp8(v int32) uint8 {
	return uint8(min(max(v, 0), 255))
}

// isqrt returns ⌊√n⌋ for n ≥ 0.
func isqrt(n int) int {
	x := 0
	for b := 1 << 30; b > 0; b >>= 2 {
		if x+b <= n {
			n -= x + b
			x = x>>1 + b
		} else {
			x >>= 1
		}
	}
	return x
}
