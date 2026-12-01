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

import (
	"errors"
	"fmt"
	"image"
	"math/rand/v2"
	"slices"
	"testing"
)

// upscaleRef is the loop of the upscaling process of Section 7.16 for
// one plane, as the specification writes it, sample by sample with each
// tap clamped, for upscalePlane to be checked against.
func upscaleRef(frame *plane, downscaledPlaneW, upscaledPlaneW, planeH, miW, bitDepth int) []uint16 {
	stepX := ((downscaledPlaneW << superresScaleBits) + (upscaledPlaneW / 2)) / upscaledPlaneW
	err := (upscaledPlaneW * stepX) - (downscaledPlaneW << superresScaleBits)
	initialSubpelX := (-((upscaledPlaneW-downscaledPlaneW)<<(superresScaleBits-1))+upscaledPlaneW/2)/upscaledPlaneW +
		(1 << (superresExtraBits - 1)) - err/2
	initialSubpelX &= superresScaleMask
	minX, maxX := 0, miW*4-1
	out := make([]uint16, upscaledPlaneW*planeH)
	for y := range planeH {
		for x := range upscaledPlaneW {
			srcX := -(1 << superresScaleBits) + initialSubpelX + x*stepX
			srcXPx := srcX >> superresScaleBits
			srcXSubpel := (srcX & superresScaleMask) >> superresExtraBits
			sum := int32(0)
			for k := range superresFilterTaps {
				sampleX := min(max(srcXPx+(k-superresFilterOffset), minX), maxX)
				px := int32(frame.pix[y*frame.stride+sampleX])
				sum += px * upscaleFilter[srcXSubpel][k]
			}
			out[y*upscaledPlaneW+x] = uint16(min(max(round2(sum, upscaleFilterBits), 0), 1<<bitDepth-1))
		}
	}
	return out
}

// TestUpscalePlaneReference checks upscalePlane against upscaleRef for
// planes of random samples, at every SuperresDenom, at widths from 1 to
// 300 luma samples, for luma and for 4:2:0 chroma, at 8 and 10 bits,
// including samples at the largest value, which the filter's negative
// taps take past it, and at 0, which they take below it.
func TestUpscalePlaneReference(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for denom := superresDenomMin; denom <= 2*superresNum; denom++ {
		for _, bitDepth := range []int{8, 10} {
			for upscaledWidth := 1; upscaledWidth <= 300; upscaledWidth += 1 + upscaledWidth/16 {
				frameWidth := (upscaledWidth*superresNum + denom/2) / denom
				miCols := 2 * ((frameWidth + 7) >> 3)
				for subX := range 2 {
					downW, upW := (frameWidth+subX)>>subX, (upscaledWidth+subX)>>subX
					const h = 3
					stride := miCols * 4 >> subX
					src := plane{pix: make([]uint16, stride*h), stride: stride}
					maxV := 1<<bitDepth - 1
					for i := range src.pix {
						switch r.IntN(4) {
						case 0:
							src.pix[i] = uint16(maxV)
						case 1:
							src.pix[i] = 0
						default:
							src.pix[i] = uint16(r.IntN(maxV + 1))
						}
					}
					got := upscalePlane(&src, downW, upW, h, (miCols>>subX)*4-1, bitDepth)
					want := upscaleRef(&src, downW, upW, h, miCols>>subX, bitDepth)
					if got.stride != upW || !slices.Equal(got.pix, want) {
						t.Fatalf("denom %d, %d bits, UpscaledWidth %d, subX %d: got %v (stride %d), want %v",
							denom, bitDepth, upscaledWidth, subX, got.pix, got.stride, want)
					}
				}
			}
		}
	}
}

// TestUpscalePlaneValues checks upscalePlane against values worked out
// by hand from Section 7.16 for a ramp of 8 samples, 0, 16, ..., 112,
// upscaled to 16 with SuperresDenom 16. Then stepX is ((8 << 14) + 8) /
// 16 = 8192, err is 0, and initialSubpelX is (-(8 << 13) + 8) / 16 + 128
// = -4095 + 128 = -3967, which & SUPERRES_SCALE_MASK makes 12417. For x
// = 0, srcX is -16384 + 12417 = -3967, so that srcXPx is -1 and
// srcXSubpel 12417 >> 8 = 48: the taps read columns -4 to 3, clamped to
// 0, 0, 0, 0, 0, 1, 2, 3, and Upscale_Filter[ 48 ] = { -1, 4, -12, 38,
// 112, -17, 5, -1 } sums them to 112 · 0 - 17 · 16 + 5 · 32 - 48 = -160,
// which Round2 by 7 makes -1 and Clip1 0. For x = 1, srcX is 4225,
// srcXPx 0 and srcXSubpel 16: the taps read columns -3 to 4, 0, 0, 0,
// 0, 16, 32, 48, 64, which Upscale_Filter[ 16 ] = { -1, 5, -17, 112, 38,
// -12, 4, -1 } sums to 608 - 384 + 192 - 64 = 352, and Round2 makes 3.
// For x = 2, srcX is 12417, with the same taps as x = 1 and the filter
// of x = 0, whose sum is 1792 - 544 + 240 - 64 = 1424, and Round2 makes
// 11. A plane of one value stays that value, since each row of
// Upscale_Filter sums to 128.
func TestUpscalePlaneValues(t *testing.T) {
	src := plane{pix: make([]uint16, 8), stride: 8}
	for i := range src.pix {
		src.pix[i] = uint16(16 * i)
	}
	got := upscalePlane(&src, 8, 16, 1, 7, 8)
	if want := []uint16{0, 3, 11}; !slices.Equal(got.pix[:3], want) {
		t.Errorf("first samples %v, want %v", got.pix[:3], want)
	}
	for i, row := range upscaleFilter {
		sum := int32(0)
		for _, c := range row {
			sum += c
		}
		if sum != 128 {
			t.Errorf("Upscale_Filter[ %d ] sums to %d, want 128", i, sum)
		}
	}
	for i := range src.pix {
		src.pix[i] = 1023
	}
	got = upscalePlane(&src, 8, 13, 1, 7, 10)
	for x, v := range got.pix {
		if v != 1023 {
			t.Fatalf("sample %d of a plane of 1023 upscaled is %d", x, v)
		}
	}
}

// TestSuperresWidths checks the requirement of Section 7.16 that superres
// widens every plane, at widths too small for it, and that a frame
// header that breaks it is neither written nor read.
func TestSuperresWidths(t *testing.T) {
	for _, tc := range []struct {
		upscaledWidth, denom int
		mono, want           bool
	}{
		{1, 16, false, false},
		{1, 16, true, false},
		{3, 9, true, false},  // FrameWidth (24 + 4) / 9 = 3
		{3, 16, false, true}, // FrameWidth 2, chroma 1 widened to 2
		{2, 16, true, true},  // FrameWidth 1
		{2, 16, false, false},
		{16, 9, false, true}, // FrameWidth 14, chroma 7 widened to 8
		{17, 9, false, true}, // FrameWidth 15, chroma 8 widened to 9
		{100, 8, false, true},
	} {
		t.Run(fmt.Sprintf("%d/%d/mono=%v", tc.upscaledWidth, tc.denom, tc.mono), func(t *testing.T) {
			cc := &ColorConfig{BitDepth: 8, MonoChrome: tc.mono, SubsamplingX: true, SubsamplingY: true}
			hdr := &FrameHeader{
				UpscaledWidth: tc.upscaledWidth, UseSuperres: tc.denom != superresNum, SuperresDenom: tc.denom,
				FrameWidth: (tc.upscaledWidth*superresNum + tc.denom/2) / tc.denom,
			}
			if got := superresWidths(cc, hdr); got != tc.want {
				t.Errorf("superresWidths = %v, want %v", got, tc.want)
			}
			if tc.denom == superresNum {
				return
			}
			var img image.Image = image.NewYCbCr(image.Rect(0, 0, tc.upscaledWidth, 4), image.YCbCrSubsampleRatio420)
			if tc.mono {
				img = image.NewGray(image.Rect(0, 0, tc.upscaledWidth, 4))
			}
			_, err := encode(img, encodeParams{baseQIdx: testBaseQIdx, superresDenom: tc.denom})
			var fe FormatError
			if tc.want && err != nil || !tc.want && !errors.As(err, &fe) {
				t.Errorf("encode: %v; want an error %v", err, !tc.want)
			}
		})
	}
}
