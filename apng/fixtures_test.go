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

package apng

// The tests decode datastreams that internal/apngtest writes from the
// specification itself, sharing no code with the decoder. These short
// names keep the tables of chunks readable.

import "manael.org/x/image/internal/apngtest"

type (
	chunk     = apngtest.Chunk
	format    = apngtest.Format
	control   = apngtest.Control
	frame     = apngtest.Frame
	animation = apngtest.Animation
)

var (
	pngFile   = apngtest.File
	be32      = apngtest.BE32
	ihdr      = apngtest.IHDR
	actl      = apngtest.ACTL
	fctl      = apngtest.FCTL
	fdat      = apngtest.FDAT
	idat      = apngtest.IDAT
	iend      = apngtest.IEND
	imageData = apngtest.ImageData
	nrgba64At = apngtest.NRGBA64At
	solid     = apngtest.Solid
	gradient  = apngtest.Gradient
	rgba8     = apngtest.RGBA8
)
