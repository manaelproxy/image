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

//go:build interop

package interop

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// The pinned reference releases. scripts/install-reference-codecs.sh
// installs exactly these, and is updated with them.
const (
	libwebpVersion     = "1.6.0"
	libavifVersion     = "1.4.2"
	libjxlVersion      = "0.13.0"
	libultrahdrVersion = "2.0.2"
	ffmpegVersion      = "9.1"
)

// refTool is one reference executable.
type refTool struct {
	name    string
	env     string   // environment variable that overrides the path
	version string   // the pinned release, or "" for a tool that cannot report it
	verArgs []string // arguments that print the version

	once sync.Once
	path string
	err  error
}

var (
	cwebp    = &refTool{name: "cwebp", env: "CWEBP", version: libwebpVersion, verArgs: []string{"-version"}}
	dwebp    = &refTool{name: "dwebp", env: "DWEBP", version: libwebpVersion, verArgs: []string{"-version"}}
	img2webp = &refTool{name: "img2webp", env: "IMG2WEBP", version: libwebpVersion, verArgs: []string{"-version"}}
	webpmux  = &refTool{name: "webpmux", env: "WEBPMUX", version: libwebpVersion, verArgs: []string{"-version"}}
	animDump = &refTool{name: "anim_dump", env: "ANIM_DUMP", version: libwebpVersion, verArgs: []string{"-version"}}
	avifenc  = &refTool{name: "avifenc", env: "AVIFENC", version: libavifVersion, verArgs: []string{"--version"}}
	avifdec  = &refTool{name: "avifdec", env: "AVIFDEC", version: libavifVersion, verArgs: []string{"--version"}}
	// avifgainmaputil has no version option. It comes from the same
	// archive as avifenc and avifdec, whose versions are checked, and is
	// not checked itself.
	avifgainmaputil = &refTool{name: "avifgainmaputil", env: "AVIFGAINMAPUTIL"}
	cjxl            = &refTool{name: "cjxl", env: "CJXL", version: libjxlVersion, verArgs: []string{"--version"}}
	djxl            = &refTool{name: "djxl", env: "DJXL", version: libjxlVersion, verArgs: []string{"--version"}}
	// jxlinfo has no version option. It comes from the same archive as
	// cjxl and djxl, whose versions are checked, and is not checked
	// itself.
	jxlinfo = &refTool{name: "jxlinfo", env: "JXLINFO"}
	// ultrahdr_app has no version option; without arguments it prints
	// its usage, which starts with the library's version.
	ultrahdrApp = &refTool{name: "ultrahdr_app", env: "ULTRAHDR_APP", version: libultrahdrVersion}
	ffmpeg      = &refTool{name: "ffmpeg", env: "FFMPEG", version: ffmpegVersion, verArgs: []string{"-version"}}
)

// avifVersionRE matches libavif's "Version: 1.4.2 (codecs...)" line,
// uhdrVersionRE ultrahdr_app's "lib version: v2.0.2", ffmpegVersionRE
// FFmpeg's "ffmpeg version 9.1", whose releases may have two numbers,
// jxlVersionRE libjxl's "cjxl v0.13.0 5a7da83 [...] {Clang 21.1.8}", whose
// compiler version would otherwise be taken, and semverRE libwebp's bare
// "1.6.0".
var (
	avifVersionRE   = regexp.MustCompile(`Version:\s*v?(\d+\.\d+\.\d+)`)
	uhdrVersionRE   = regexp.MustCompile(`lib version: v(\d+\.\d+\.\d+)`)
	ffmpegVersionRE = regexp.MustCompile(`^ffmpeg version n?(\d+\.\d+(?:\.\d+)?)\b`)
	jxlVersionRE    = regexp.MustCompile(`^[cd]jxl v(\d+\.\d+\.\d+)\b`)
	semverRE        = regexp.MustCompile(`\b(\d+\.\d+\.\d+)\b`)
)

// parseVersion returns the first release number in a tool's version output.
func parseVersion(out []byte) string {
	if m := avifVersionRE.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	if m := uhdrVersionRE.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	if m := ffmpegVersionRE.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	if m := jxlVersionRE.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	if m := semverRE.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return ""
}

// resolve finds the tool and checks its version, once per process. With the
// interop tag the tests are asked for explicitly, so a missing or unpinned
// tool fails them instead of skipping.
func (rt *refTool) resolve(tb testing.TB) string {
	tb.Helper()
	rt.once.Do(func() {
		rt.path = os.Getenv(rt.env)
		if rt.path == "" {
			if rt.path, rt.err = exec.LookPath(rt.name); rt.err != nil {
				rt.err = fmt.Errorf("%s not found; run scripts/install-reference-codecs.sh and add .tools/bin to PATH, or set %s: %w", rt.name, rt.env, rt.err)
				return
			}
		}
		if rt.version == "" {
			return
		}
		// The exit status of a version query is not relied on; the
		// output is.
		out, _ := exec.Command(rt.path, rt.verArgs...).CombinedOutput()
		got := parseVersion(out)
		if got != rt.version && os.Getenv("INTEROP_UNPINNED") != "1" {
			rt.err = fmt.Errorf("%s is version %q, want the pinned %s (set INTEROP_UNPINNED=1 to allow it); output:\n%s", rt.path, got, rt.version, out)
		}
	})
	if rt.err != nil {
		tb.Fatal(rt.err)
	}
	return rt.path
}

// run runs the tool in dir and returns its standard output.
func (rt *refTool) run(tb testing.TB, dir string, args ...string) []byte {
	tb.Helper()
	out, err := rt.tryRun(tb, dir, args...)
	if err != nil {
		tb.Fatal(err)
	}
	return out
}

// tryRun runs the tool in dir and returns its standard output, or, when
// the tool fails, an error that holds its output.
func (rt *refTool) tryRun(tb testing.TB, dir string, args ...string) ([]byte, error) {
	tb.Helper()
	cmd := exec.Command(rt.resolve(tb), args...)
	cmd.Dir = dir
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%s %s: %w\n%s%s", rt.name, strings.Join(args, " "), err, stdout.Bytes(), stderr.Bytes())
	}
	return stdout.Bytes(), nil
}

// writeInputPNG writes m to dir/name as an 8-bit RGBA PNG starting at the
// origin, the input format both cwebp and avifenc read. image/png writes it
// as RGB when m is opaque, so that the tools do not see an alpha channel
// that is not there.
func writeInputPNG(tb testing.TB, dir, name string, m image.Image) string {
	tb.Helper()
	b := m.Bounds()
	nrgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(nrgba, nrgba.Rect, m, b.Min, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, nrgba); err != nil {
		tb.Fatal(err)
	}
	return writeFile(tb, dir, name, buf.Bytes())
}

func writeFile(tb testing.TB, dir, name string, data []byte) string {
	tb.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		tb.Fatal(err)
	}
	return p
}

func readFile(tb testing.TB, p string) []byte {
	tb.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		tb.Fatal(err)
	}
	return data
}

func readPNG(tb testing.TB, p string) image.Image {
	tb.Helper()
	m, err := png.Decode(bytes.NewReader(readFile(tb, p)))
	if err != nil {
		tb.Fatalf("decoding %s: %v", p, err)
	}
	return m
}

// cwebpEncode encodes m with cwebp and the given options.
func cwebpEncode(tb testing.TB, m image.Image, opts ...string) []byte {
	tb.Helper()
	dir := tb.TempDir()
	writeInputPNG(tb, dir, "in.png", m)
	cwebp.run(tb, dir, append(append([]string{"-quiet"}, opts...), "-o", "out.webp", "--", "in.png")...)
	return readFile(tb, filepath.Join(dir, "out.webp"))
}

// dwebpDecode decodes data with dwebp to RGBA, with dwebp's default fancy
// upsampling of chroma.
func dwebpDecode(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.webp", data)
	dwebp.run(tb, dir, "-quiet", "-o", "out.png", "--", "in.webp")
	return readPNG(tb, filepath.Join(dir, "out.png"))
}

// dwebpDecodeYUV decodes the lossy data of a w × h file with dwebp to its
// Y, U and V planes, as the VP8 decoding process of RFC 6386 produces them.
// The planes are stored one after the other, the chroma planes at half
// size rounded up; any alpha plane after them is ignored.
func dwebpDecodeYUV(tb testing.TB, data []byte, w, h int) *image.YCbCr {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.webp", data)
	dwebp.run(tb, dir, "-quiet", "-yuv", "-o", "out.yuv", "--", "in.webp")
	raw := readFile(tb, filepath.Join(dir, "out.yuv"))

	m := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	cw, ch := (w+1)/2, (h+1)/2
	if want := w*h + 2*cw*ch; len(raw) < want {
		tb.Fatalf("dwebp -yuv wrote %d bytes, want at least %d for %dx%d", len(raw), want, w, h)
	}
	for y := 0; y < h; y++ {
		copy(m.Y[y*m.YStride:], raw[y*w:(y+1)*w])
	}
	u, v := raw[w*h:], raw[w*h+cw*ch:]
	for y := 0; y < ch; y++ {
		copy(m.Cb[y*m.CStride:], u[y*cw:(y+1)*cw])
		copy(m.Cr[y*m.CStride:], v[y*cw:(y+1)*cw])
	}
	return m
}

// avifencEncode encodes m with avifenc and the given options.
func avifencEncode(tb testing.TB, m image.Image, opts ...string) []byte {
	tb.Helper()
	dir := tb.TempDir()
	writeInputPNG(tb, dir, "in.png", m)
	avifenc.run(tb, dir, append(opts, "in.png", "out.avif")...)
	return readFile(tb, filepath.Join(dir, "out.avif"))
}

// avifdecDecode decodes data with avifdec to 8-bit RGBA.
func avifdecDecode(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	dir := tb.TempDir()
	writeFile(tb, dir, "in.avif", data)
	avifdec.run(tb, dir, "-d", "8", "in.avif", "out.png")
	return readPNG(tb, filepath.Join(dir, "out.png"))
}

// decoder is a Go decoder under test.
type decoder struct {
	name   string
	decode func(io.Reader) (image.Image, error)
}

// errHang is returned by decodeSafely when a decoder does not return.
var errHang = errors.New("decoder did not return within the time limit")

// panicError is returned by decodeSafely when a decoder panics.
type panicError struct{ value any }

func (e panicError) Error() string { return fmt.Sprintf("decoder panicked: %v", e.value) }

// isFault reports whether err from decodeSafely is a panic or a hang, which
// no input may cause, rather than an ordinary decoding error.
func isFault(err error) bool {
	var p panicError
	return errors.Is(err, errHang) || errors.As(err, &p)
}

// decodeSafely runs d on data and turns a panic into a panicError and a
// hang into errHang, so that one bad input reports a failure instead of
// ending the test binary. A hung decoder's goroutine is left running.
func decodeSafely(d decoder, data []byte) (image.Image, error) {
	type result struct {
		m   image.Image
		err error
	}
	done := make(chan result, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- result{err: panicError{r}}
			}
		}()
		m, err := d.decode(bytes.NewReader(data))
		done <- result{m, err}
	}()
	select {
	case r := <-done:
		return r.m, r.err
	case <-time.After(10 * time.Second):
		return nil, errHang
	}
}
