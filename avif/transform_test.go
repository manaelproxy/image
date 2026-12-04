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
	"errors"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"testing"

	"manael.org/x/image/internal/heif"
)

// transformRef is a plain model of the transformative properties: the
// size of the image they output, and for each of its pixels the pixel
// of the frame it comes from, by applying each property in turn as its
// definition reads.
type transformRef struct {
	w, h int
	at   func(x, y int) (int, int)
}

func newTransformRef(w, h int) transformRef {
	return transformRef{w, h, func(x, y int) (int, int) { return x, y }}
}

func (r transformRef) crop(c image.Rectangle) transformRef {
	return transformRef{c.Dx(), c.Dy(), func(x, y int) (int, int) { return r.at(c.Min.X+x, c.Min.Y+y) }}
}

// rotate turns the image anticlockwise by 90 degrees n times: the top
// row of the image turned once is the right column of the image given.
func (r transformRef) rotate(n int) transformRef {
	for range n {
		prev := r
		r = transformRef{prev.h, prev.w, func(x, y int) (int, int) { return prev.at(prev.w-1-y, x) }}
	}
	return r
}

// mirror exchanges top and bottom for axis 0, and left and right for
// axis 1.
func (r transformRef) mirror(axis int) transformRef {
	if axis == 0 {
		return transformRef{r.w, r.h, func(x, y int) (int, int) { return r.at(x, r.h-1-y) }}
	}
	return transformRef{r.w, r.h, func(x, y int) (int, int) { return r.at(r.w-1-x, y) }}
}

// apply transforms src as the model places it, as an image of the
// 16-bit RGBA of its pixels.
func (r transformRef) apply(src image.Image) image.Image {
	out := image.NewRGBA64(image.Rect(0, 0, r.w, r.h))
	for y := range r.h {
		for x := range r.w {
			out.Set(x, y, src.At(r.at(x, y)))
		}
	}
	return out
}

// subsampled reports whether the pixels of the output that one chroma
// sample of the ratio out covers, from the top left, all take their
// chroma from one chroma sample of a frame of the ratio in, so that the
// chroma stays aligned, by trying every pixel.
func (r transformRef) subsampled(in, out image.YCbCrSubsampleRatio) bool {
	ix, iy := ratioShifts(in)
	ox, oy := ratioShifts(out)
	blocks := make(map[image.Point]image.Point)
	for y := range r.h {
		for x := range r.w {
			sx, sy := r.at(x, y)
			b, s := image.Pt(x>>ox, y>>oy), image.Pt(sx>>ix, sy>>iy)
			if c, ok := blocks[b]; ok && c != s {
				return false
			}
			blocks[b] = s
		}
	}
	return true
}

// ratioShifts returns the shifts from a luma position to the chroma
// sample that covers it, for the subsampling ratio r.
func ratioShifts(r image.YCbCrSubsampleRatio) (x, y int) {
	switch r {
	case image.YCbCrSubsampleRatio420:
		return 1, 1
	case image.YCbCrSubsampleRatio422:
		return 1, 0
	case image.YCbCrSubsampleRatio440:
		return 0, 1
	}
	return 0, 0
}

// clap returns a 'clap' property of the rectangle c in an image of w × h
// pixels, its offsets in halves of a pixel, as avifenc --crop writes
// them.
func clap(c image.Rectangle, w, h int) heif.Transform {
	return heif.Transform{Kind: heif.CleanApertureTransform, Aperture: heif.CleanAperture{
		WidthN: uint32(c.Dx()), WidthD: 1, HeightN: uint32(c.Dy()), HeightD: 1,
		HorizOffN: int32(2*c.Min.X + c.Dx() - w), HorizOffD: 2,
		VertOffN: int32(2*c.Min.Y + c.Dy() - h), VertOffD: 2,
	}}
}

// testImages returns an image of w × h pixels of each type that ToImage
// returns, with random samples.
func testImages(rng *rand.Rand, w, h int) []image.Image {
	r := image.Rect(0, 0, w, h)
	fill := func(b []byte) {
		for i := range b {
			b[i] = byte(rng.Uint32())
		}
	}
	gray, gray16 := image.NewGray(r), image.NewGray16(r)
	nrgba, nrgba64 := image.NewNRGBA(r), image.NewNRGBA64(r)
	rgba, rgba64 := image.NewRGBA(r), image.NewRGBA64(r)
	images := []image.Image{gray, gray16, nrgba, nrgba64, rgba, rgba64}
	for _, b := range [][]byte{gray.Pix, gray16.Pix, nrgba.Pix, nrgba64.Pix, rgba.Pix, rgba64.Pix} {
		fill(b)
	}
	for _, ratio := range []image.YCbCrSubsampleRatio{image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio444} {
		ycc := image.NewYCbCr(r, ratio)
		nycca := image.NewNYCbCrA(r, ratio)
		for _, b := range [][]byte{ycc.Y, ycc.Cb, ycc.Cr, nycca.Y, nycca.Cb, nycca.Cr, nycca.A} {
			fill(b)
		}
		images = append(images, ycc, nycca)
	}
	return images
}

// TestPlace checks the image that Decode returns for each combination of
// a clean aperture, a rotation and a mirror, in each order, applied to
// images of every type that ToImage returns and of small sizes, odd and
// even, against transformRef: the same type with the same pixels,
// 4:2:0, 4:2:2 and 4:4:0 chroma kept exactly where every block of pixels
// that one chroma sample covers comes from one chroma sample of the
// frame, the subsampled axes of 4:2:2 following a rotation, and 4:4:4
// otherwise, and the size that DecodeConfig reports.
func TestPlace(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	type step struct {
		name  string
		t     func(w, h int) heif.Transform
		apply func(transformRef) transformRef
	}
	crop := func(x, y, dw, dh int) step {
		rect := func(w, h int) image.Rectangle { return image.Rect(x, y, w-dw, h-dh) }
		return step{
			fmt.Sprintf("clap(%d,%d,-%d,-%d)", x, y, dw, dh),
			func(w, h int) heif.Transform { return clap(rect(w, h), w, h) },
			func(r transformRef) transformRef { return r.crop(rect(r.w, r.h)) },
		}
	}
	var steps [3][]step
	for _, c := range [][4]int{{0, 0, 1, 0}, {0, 0, 0, 1}, {1, 0, 0, 0}, {0, 1, 1, 1}, {1, 1, 0, 1}} {
		steps[0] = append(steps[0], crop(c[0], c[1], c[2], c[3]))
	}
	for n := 1; n <= 3; n++ {
		steps[1] = append(steps[1], step{
			fmt.Sprintf("irot(%d)", n),
			func(int, int) heif.Transform { return heif.Transform{Kind: heif.RotationTransform, Angle: uint8(n)} },
			func(r transformRef) transformRef { return r.rotate(n) },
		})
	}
	for axis := range 2 {
		steps[2] = append(steps[2], step{
			fmt.Sprintf("imir(%d)", axis),
			func(int, int) heif.Transform { return heif.Transform{Kind: heif.MirrorTransform, Axis: uint8(axis)} },
			func(r transformRef) transformRef { return r.mirror(axis) },
		})
	}
	// Every choice of at most one step of each kind, in every order.
	var combos [][]step
	var choose func(kind int, chosen []step)
	choose = func(kind int, chosen []step) {
		if kind == len(steps) {
			permute(chosen, func(p []step) { combos = append(combos, append([]step(nil), p...)) })
			return
		}
		choose(kind+1, chosen)
		for _, s := range steps[kind] {
			choose(kind+1, append(chosen, s))
		}
	}
	choose(0, nil)
	for w := 2; w <= 5; w++ {
		for h := 2; h <= 5; h++ {
			images := testImages(rng, w, h)
			for _, combo := range combos {
				name := fmt.Sprintf("%dx%d", w, h)
				ref := newTransformRef(w, h)
				var ts []heif.Transform
				for _, s := range combo {
					name += "/" + s.name
					ts = append(ts, s.t(ref.w, ref.h))
					ref = s.apply(ref)
				}
				if ref.w <= 0 || ref.h <= 0 {
					continue
				}
				p, err := place(w, h, ts, true)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if p.width != ref.w || p.height != ref.h {
					t.Fatalf("%s: placed %d × %d, want %d × %d", name, p.width, p.height, ref.w, ref.h)
				}
				for _, src := range images {
					got := p.apply(src)
					if err := sameColors(got, ref.apply(src)); err != nil {
						t.Fatalf("%s: %T: %v", name, src, err)
					}
					if fmt.Sprintf("%T", got) != fmt.Sprintf("%T", src) {
						t.Fatalf("%s: %T, want %T", name, got, src)
					}
					var in, out image.YCbCrSubsampleRatio
					switch m := got.(type) {
					case *image.YCbCr:
						in, out = src.(*image.YCbCr).SubsampleRatio, m.SubsampleRatio
					case *image.NYCbCrA:
						in, out = src.(*image.NYCbCrA).SubsampleRatio, m.SubsampleRatio
					default:
						continue
					}
					if err := checkRatio(ref, in, out); err != nil {
						t.Fatalf("%s: %T: %v", name, got, err)
					}
				}
			}
		}
	}
}

// permute calls f with every order of s.
func permute[T any](s []T, f func([]T)) {
	var rec func(k int)
	rec = func(k int) {
		if k == len(s) {
			f(s)
			return
		}
		for i := k; i < len(s); i++ {
			s[k], s[i] = s[i], s[k]
			rec(k + 1)
			s[k], s[i] = s[i], s[k]
		}
	}
	rec(0)
}

// sameColors reports how got differs from want in its bounds, which
// must be at the origin, or in the 16-bit RGBA of any pixel.
func sameColors(got, want image.Image) error {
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

// checkRatio reports how the subsampling ratio out, of an image that
// ref places from a frame of the ratio in, is not the one that keeps the
// chroma as it is: out must keep the chroma aligned, subsample as many
// axes as in does, and be 4:4:4 only when no ratio that does is aligned,
// leaving out a ratio that subsamples an axis one pixel long, which
// holds no fewer chroma samples than 4:4:4.
func checkRatio(ref transformRef, in, out image.YCbCrSubsampleRatio) error {
	axes := func(r image.YCbCrSubsampleRatio) int { x, y := ratioShifts(r); return x + y }
	if !ref.subsampled(in, out) {
		return fmt.Errorf("%v chroma is not aligned with the %v chroma of the frame", out, in)
	}
	if axes(out) == axes(in) {
		return nil
	}
	if out != image.YCbCrSubsampleRatio444 {
		return fmt.Errorf("%v from %v", out, in)
	}
	for _, r := range []image.YCbCrSubsampleRatio{image.YCbCrSubsampleRatio420, image.YCbCrSubsampleRatio422, image.YCbCrSubsampleRatio440} {
		x, y := ratioShifts(r)
		if x == 1 && ref.w == 1 || y == 1 && ref.h == 1 {
			continue
		}
		if axes(r) == axes(in) && ref.subsampled(in, r) {
			return fmt.Errorf("4:4:4 where %v chroma stays aligned", r)
		}
	}
	return nil
}

// TestPlaceSinglePixelAxis checks that an image one pixel wide or high
// keeps 4:2:0 chroma whatever the transform does along that axis, since
// none of its blocks spans two chroma samples there.
func TestPlaceSinglePixelAxis(t *testing.T) {
	for _, tc := range []struct {
		name string
		w, h int
		ts   []heif.Transform
	}{
		{"mirrored column", 1, 4, []heif.Transform{{Kind: heif.MirrorTransform, Axis: 1}}},
		{"rotated row", 4, 1, []heif.Transform{{Kind: heif.RotationTransform, Angle: 1}}},
		{"column at an odd origin", 3, 4, []heif.Transform{clap(image.Rect(1, 0, 2, 4), 3, 4)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := place(tc.w, tc.h, tc.ts, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, ok := p.chroma(true, true); !ok {
				t.Errorf("placement %+v takes 4:2:0 chroma to 4:4:4", p)
			}
		})
	}
}

// TestCleanAperture checks the rectangle of a clean aperture, by the
// semantics of the CleanApertureBox, and the errors for one outside the
// image or not of whole pixels, at the extremes of its fields too.
func TestCleanAperture(t *testing.T) {
	type ap = heif.CleanAperture
	for _, tc := range []struct {
		name string
		a    ap
		w, h int
		want image.Rectangle
		err  error
	}{
		{"whole image", ap{WidthN: 17, WidthD: 1, HeightN: 13, HeightD: 1, HorizOffD: 1, VertOffD: 1}, 17, 13, image.Rect(0, 0, 17, 13), nil},
		{"centred", ap{WidthN: 15, WidthD: 1, HeightN: 11, HeightD: 1, HorizOffD: 1, VertOffD: 1}, 17, 13, image.Rect(1, 1, 16, 12), nil},
		{"top left", ap{WidthN: 12, WidthD: 1, HeightN: 9, HeightD: 1, HorizOffN: -5, HorizOffD: 2, VertOffN: -4, VertOffD: 2}, 17, 13, image.Rect(0, 0, 12, 9), nil},
		{"bottom right", ap{WidthN: 24, WidthD: 2, HeightN: 9, HeightD: 1, HorizOffN: 5, HorizOffD: 2, VertOffN: 2, VertOffD: 1}, 17, 13, image.Rect(5, 4, 17, 13), nil},
		{"one pixel", ap{WidthN: 1, WidthD: 1, HeightN: 1, HeightD: 1, HorizOffN: -8, HorizOffD: 1, VertOffN: 6, VertOffD: 1}, 17, 13, image.Rect(0, 12, 1, 13), nil},
		{"fractional width", ap{WidthN: 31, WidthD: 2, HeightN: 13, HeightD: 1, HorizOffD: 1, VertOffD: 1}, 17, 13, image.Rectangle{}, UnsupportedError("")},
		{"fractional height", ap{WidthN: 17, WidthD: 1, HeightN: 25, HeightD: 2, HorizOffD: 1, VertOffD: 1}, 17, 13, image.Rectangle{}, UnsupportedError("")},
		{"fractional offset", ap{WidthN: 16, WidthD: 1, HeightN: 13, HeightD: 1, HorizOffN: 1, HorizOffD: 3, VertOffD: 1}, 17, 13, image.Rectangle{}, UnsupportedError("")},
		{"half-pixel edge", ap{WidthN: 16, WidthD: 1, HeightN: 13, HeightD: 1, HorizOffD: 1, VertOffD: 1}, 17, 13, image.Rectangle{}, UnsupportedError("")},
		{"wider than the image", ap{WidthN: 19, WidthD: 1, HeightN: 13, HeightD: 1, HorizOffD: 1, VertOffD: 1}, 17, 13, image.Rectangle{}, FormatError("")},
		{"past the right", ap{WidthN: 15, WidthD: 1, HeightN: 13, HeightD: 1, HorizOffN: 2, HorizOffD: 1, VertOffD: 1}, 17, 13, image.Rectangle{}, FormatError("")},
		{"past the top", ap{WidthN: 17, WidthD: 1, HeightN: 11, HeightD: 1, HorizOffD: 1, VertOffN: -2, VertOffD: 1}, 17, 13, image.Rectangle{}, FormatError("")},
		{"largest fields", ap{WidthN: math.MaxUint32, WidthD: 1, HeightN: math.MaxUint32, HeightD: 1, HorizOffN: math.MinInt32, HorizOffD: 1, VertOffN: math.MaxInt32, VertOffD: 1}, 17, 13, image.Rectangle{}, FormatError("")},
		{"largest denominators", ap{WidthN: math.MaxUint32, WidthD: math.MaxUint32, HeightN: 1, HeightD: 1, HorizOffN: math.MinInt32, HorizOffD: math.MaxUint32, VertOffN: math.MaxInt32, VertOffD: math.MaxUint32}, 17, 13, image.Rectangle{}, UnsupportedError("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := cleanAperture(&tc.a, tc.w, tc.h)
			switch want := tc.err.(type) {
			case nil:
				if err != nil || got != tc.want {
					t.Errorf("%v, %v; want %v", got, err, tc.want)
				}
			case FormatError:
				if !errors.As(err, &want) {
					t.Errorf("%v, %v; want a FormatError", got, err)
				}
			case UnsupportedError:
				if !errors.As(err, &want) {
					t.Errorf("%v, %v; want an UnsupportedError", got, err)
				}
			}
		})
	}
}

// TestPlaceAnchored checks the requirement of AVIF Section 2.2.3 that a
// clean aperture be anchored at the top left of its input image unless
// the un-cropped image is another item of the file, for a 'clap' that
// follows a rotation too, whose input is the rotated image.
func TestPlaceAnchored(t *testing.T) {
	rot := heif.Transform{Kind: heif.RotationTransform, Angle: 1}
	for _, tc := range []struct {
		name      string
		ts        []heif.Transform
		uncropped bool
		ok        bool
	}{
		{"anchored", []heif.Transform{clap(image.Rect(0, 0, 4, 3), 6, 5)}, false, true},
		{"not anchored", []heif.Transform{clap(image.Rect(2, 0, 6, 5), 6, 5)}, false, false},
		{"not anchored with the un-cropped image", []heif.Transform{clap(image.Rect(2, 0, 6, 5), 6, 5)}, true, true},
		{"anchored after a rotation", []heif.Transform{rot, clap(image.Rect(0, 0, 4, 3), 5, 6)}, false, true},
		{"not anchored after a rotation", []heif.Transform{rot, clap(image.Rect(0, 1, 5, 6), 5, 6)}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := place(6, 5, tc.ts, tc.uncropped)
			var fe FormatError
			if tc.ok && err != nil || !tc.ok && !errors.As(err, &fe) {
				t.Errorf("place: %v, want ok %t", err, tc.ok)
			}
		})
	}
}
