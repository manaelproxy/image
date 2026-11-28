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
	"image"
	"math"
	"testing"
)

// ReportCompression reports, as custom metrics of b, the size of an encoded
// image and the quality of decoded, its decoding, against the source src:
//
//   - "bytes" and "bits/px", the encoded size;
//   - "PSNR-dB", from PSNR, left out for lossless output, where it is
//     infinite;
//   - "SSIM", from SSIM.
//
// Encoders are compared at comparable quality by these pairs of size and
// quality, not by their quality settings, which mean different things to
// different encoders. Time and allocations come from the benchmark itself.
func ReportCompression(b *testing.B, src image.Image, size int, decoded image.Image) {
	b.Helper()
	px := float64(src.Bounds().Dx() * src.Bounds().Dy())
	b.ReportMetric(float64(size), "bytes")
	b.ReportMetric(float64(size)*8/px, "bits/px")
	psnr, err := PSNR(src, decoded)
	if err != nil {
		b.Fatalf("PSNR: %v", err)
	}
	if !math.IsInf(psnr, 1) {
		b.ReportMetric(psnr, "PSNR-dB")
	}
	ssim, err := SSIM(src, decoded)
	if err != nil {
		b.Fatalf("SSIM: %v", err)
	}
	b.ReportMetric(ssim, "SSIM")
}
