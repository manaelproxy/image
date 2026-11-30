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

package hdrcolor

import (
	"fmt"
)

// maxHeadroom is the greatest headroom that ToneMap takes: the ratio of
// the greatest luminance parameter of the package to the least.
const maxHeadroom = maxNits / minNits

// ToneMap compresses the samples of m, in place, from SDR black to a peak
// of headroom times SDR white into the range of SDR, so that SRGB keeps
// the highlights below that peak rather than clip them. headroom is the
// ratio of the luminance of the peak of the content to that of SDR white,
// from 1 to 10^7: an HDR rendition mastered to a peak of 1000 cd/m², with
// SDR white at ReferenceWhite, has a headroom of 1000/203.
//
// It is the global operator of Reinhard et al., "Photographic Tone
// Reproduction for Digital Images" (2002), equation 4, with the peak as
// the luminance that is mapped to white: the luminance Y of each pixel,
// from the coefficients of m's primaries, becomes
//
//	Y' = Y · (1 + Y/headroom²) / (1 + Y)
//
// and every channel of the pixel is scaled by Y'/Y, which keeps its
// chromaticity. The curve keeps the shadows nearly as they are, maps
// Y = headroom to 1.0 and is increasing. A pixel whose luminance is 0 or
// less is black or outside the gamut and is left as it is. A headroom of 1
// changes nothing. The curve is the same for every pixel and every image:
// it reads no statistics of the image and no metadata, adapts to no
// display, and is not adapted to the gamut. PATENTS.md records why it is
// applied to the luminance, where libultrahdr applies the same curve to
// the greatest channel.
//
// ToneMap does not clip: a channel of a saturated colour whose luminance
// is below the peak can still be above 1.0, and a negative channel, of a
// colour outside the gamut, stays negative, scaled with the others. The
// SDR rendition of an HDR image is ToneMap, then ConvertPrimaries to the
// primaries of the SDR image, if they differ, then SRGB, which clips what
// remains outside [0, 1] and counts it.
//
// ToneMap returns an error, before it changes any sample, for a headroom
// outside its range and for a sample that is NaN or infinite. Its result
// is computed in float64 and rounded to float32, and the scale Y'/Y is at
// most 1, so a finite sample stays finite.
func ToneMap(m *Image, headroom float64) error {
	if !(headroom >= 1 && headroom <= maxHeadroom) {
		return fmt.Errorf("hdrcolor: headroom %g is not in [1, %g]", headroom, maxHeadroom)
	}
	if err := m.Check(); err != nil {
		return err
	}
	if err := m.checkFinite(); err != nil {
		return err
	}
	lum := m.Primaries.Luminance()
	k := 1 / (headroom * headroom)
	for y := range m.Rect.Dy() {
		row := m.row(y)
		for i := 0; i < len(row); i += 3 {
			s := row[i : i+3 : i+3]
			yy := lum[0]*float64(s[0]) + lum[1]*float64(s[1]) + lum[2]*float64(s[2])
			if !(yy > 0) {
				continue
			}
			scale := (1 + yy*k) / (1 + yy)
			for c := range 3 {
				s[c] = float32(float64(s[c]) * scale)
			}
		}
	}
	return nil
}
