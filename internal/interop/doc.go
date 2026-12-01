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

// Package interop holds the differential tests and benchmarks that check
// the codecs against the reference implementations, libwebp's cwebp,
// dwebp, img2webp, webpmux and anim_dump, libavif's avifenc and avifdec,
// libjxl's cjxl, djxl and jxlinfo, libultrahdr's ultrahdr_app, and
// FFmpeg's ffmpeg, and against the files of the libjxl conformance suite.
//
// Those tests run external executables, so they build only with the
// interop build tag and are never part of go test ./...:
//
//	scripts/install-reference-codecs.sh
//	PATH="$PWD/.tools/bin:$PATH" go test -tags interop ./internal/interop/
//
// The script installs the pinned releases and the pinned commit of the
// conformance suite, and the tests fail on any other version unless
// INTEROP_UNPINNED=1 is set. CWEBP, DWEBP, IMG2WEBP, WEBPMUX, ANIM_DUMP,
// AVIFENC, AVIFDEC, CJXL, DJXL, JXLINFO, ULTRAHDR_APP and FFMPEG override
// where each tool is found, and JXL_CONFORMANCE where the conformance
// suite is. The files without the tag hold fixtures that are checked by
// the ordinary tests.
package interop
