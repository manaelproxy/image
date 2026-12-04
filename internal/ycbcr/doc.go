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

// Package ycbcr converts between images and the Y′CbCr samples that an
// AV1 frame codes, by the matrix coefficients and range of ITU-T H.273
// (07/2024), Section 8.3, so that the samples mean what the colour
// description of the frame says they mean.
//
// FromImage converts an image.Image to the 8-bit planes that av1.Encode
// takes: 4:2:0 Y′CbCr, or a monochrome plane for a greyscale image, and
// the plane of the alpha auxiliary image (AVIF, Section 4.1) for an
// image that is not opaque. ToPlanes converts it by the same equations
// to the 8-bit or 10-bit Planes that av1.EncodePlanes takes, rounding
// each sample once from the 16-bit colour values of image/color.
//
// ToImage converts the other way, the 8-bit, 10-bit and 12-bit 4:2:0,
// 4:2:2, 4:4:4 and monochrome samples that the AV1 decoding process
// outputs, with the
// alpha image, straight or premultiplied, to the image types that
// README.md specifies for the AVIF decoder; Describe chooses the colour
// description that applies to them. ToImage keeps the samples as they
// are where the standard library's colour model reads them by the same
// equations, and returns an UnsupportedError for samples it would
// otherwise misread, such as those of an HDR transfer function.
// ColorModel returns the colour model of the image that ToImage would
// return, or its error, from the format of the planes alone, which
// avif.DecodeConfig reports before any sample is decoded. ToHDRImage and
// HDRColorModel do the same for the PQ and HLG transfer functions too,
// for avif.DecodeHDR, which returns the image with the transfer function
// it is in, so that the caller does not take its signal for SDR.
//
// The arithmetic is in integers, and evaluates the equations of H.273
// exactly before rounding them as H.273 does, so the results are the
// same on every platform.
package ycbcr
