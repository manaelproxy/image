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

// Package hdrcolor holds the colour handling that HDR images share, whatever
// format holds them: linear-light RGB samples, the primaries they are
// relative to, the SDR white point and its luminance, the sRGB, PQ and HLG
// transfer functions, conversion between primaries, and tone mapping to
// SDR. It is internal, for the codecs of the module: internal/gainmap
// applies and generates gain maps on its images, and the ultrahdr, png,
// avif and jpegxl packages expose them as their LinearImage. It knows no
// file format; a codec converts its own colour description, such as an
// ICC profile or the code points of ITU-T H.273, into Primaries and a
// transfer function.
//
// The package is written from free specifications, cited by section or
// table: ITU-R BT.2100 for PQ, HLG and the BT.2100 primaries, ITU-R
// BT.709 for the BT.709 primaries, Report ITU-R BT.2408 for the luminance
// of SDR white in HDR, CSS Color Module Level 4 for the sRGB transfer
// function and the Display P3 primaries, and ITU-T T.871 for JFIF's
// YCbCr, with libultrahdr where they leave a choice to the
// implementation, and the tone mapping curve from Reinhard et al. (2002),
// as CONTRIBUTING.md lists under "HDR colour".
//
// # Samples
//
// An Image holds linear-light RGB samples as float32, with the colour
// primaries they are relative to. A sample value of 1.0 is the SDR white
// point, the brightest white of an SDR rendition: the samples are relative
// to it, not to an absolute luminance, as the gain map formulas relate the
// SDR and HDR renditions to each other. The conversions to and from PQ and
// HLG, which do carry absolute luminance, take the luminance of that white
// as a parameter, and ReferenceWhite, 203 cd/m², is the HDR Reference
// White of ITU-R BT.2100 and BT.2408, which libultrahdr also uses. HLG is
// scene light, which the HLG OOTF of BT.2100 renders for a display of a
// given nominal peak luminance, so its conversions take that peak too;
// 1000 cd/m² is the display on which BT.2408 places Reference White at an
// HLG signal of 75%.
//
// Every Primaries has the D65 white point, so converting between them
// changes no white, and the luminance of a pixel is computed from the
// coefficients that its primaries give.
//
// # Clipping, gamut and tone mapping
//
// Nothing is done to a sample implicitly. Samples are not clipped: an HDR
// rendition goes above 1.0 where it is brighter than SDR white, and can go
// below 0.0, outside the gamut of its primaries. The three steps that
// change colours other than by conversion are separate, and each is
// called by name:
//
//   - ConvertPrimaries converts the gamut, by a matrix in linear light,
//     and keeps colours outside the new gamut as samples below 0 or
//     above white, so that converting back restores them.
//   - ToneMap compresses the luminance of an HDR image into the range of
//     SDR by a global curve, keeping chromaticity, without clipping.
//   - Image.SRGB, Image.PQ and Image.HLG clip to the range that their
//     signal can carry, and return how many samples they clipped, so
//     that the caller knows.
//
// The SDR rendition of an HDR image is ToneMap, ConvertPrimaries and
// Image.SRGB, in that order; Image.SRGB alone clips the highlights.
//
// # Validation
//
// The functions return an error for Primaries other than the named ones,
// for a luminance, a display peak or a headroom outside the range they
// document, and for a sample that is NaN or infinite, which is no colour.
// Those that change samples in place, ConvertPrimaries and ToneMap, check
// every sample before they change any, so that an error leaves the image
// as it was.
//
// # Precision
//
// Samples are stored as float32 and computed in float64, so a conversion
// rounds its result once, to half a unit in the last place of a float32,
// about 6e-8 relative. FromSRGB converts the 8-bit samples of an
// *image.Gray or *image.NRGBA through a table of their values, and other
// samples by interpolation in a table whose error is below 3e-8. Image.SRGB, Image.PQ and Image.HLG quantise to 16 bits, and
// FromPQ and FromHLG invert them to within that quantisation: the tests
// check a relative error of 2e-4 on a round trip.
//
// FromFunc converts samples that a codec holds in floating point, such as
// those of a JPEG XL image, which lie outside [0, 1] where they code
// colours outside the gamut or brighter than its range: it takes each
// pixel from a function, in the transfer function given, and converts
// linear and sRGB samples unclamped, sRGB by the odd extension of its
// curve that SRGBToLinear gives, so that those samples keep their values.
// PQ and HLG signals are clamped to the domain of their functions.
//
// # Alpha
//
// An Image has no alpha channel. FromSRGB, FromPQ and FromHLG take the
// colour of each pixel without its alpha and drop the alpha, so that a
// translucent pixel converts to the colour it would have if it were
// opaque: the stored colour of an *image.NRGBA, *image.NRGBA64 or
// *image.NYCbCrA, whose colour is not premultiplied, and for other images the colour that
// color.NRGBA64Model divides out of the premultiplied one, which keeps
// less precision where alpha is small and none where it is 0, so that a
// transparent pixel converts to black. The images that Image.SRGB,
// Image.PQ and Image.HLG return are opaque. A caller that keeps alpha
// carries it beside the Image.
//
// # Memory
//
// The conversions allocate their result, 12 bytes per pixel for an Image
// and 8 for an *image.RGBA64, and check its size against MaxBuffer before
// they read a pixel; ConvertPrimaries and ToneMap allocate nothing. Each
// does a fixed amount of work per pixel.
package hdrcolor
