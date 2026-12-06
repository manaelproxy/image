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
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"manael.org/x/image/internal/av1"
	"manael.org/x/image/internal/imagetest"
	"manael.org/x/image/internal/jxl"
	"manael.org/x/image/jpegxl"
	"manael.org/x/image/png"
	"manael.org/x/image/webp"
)

// The benchmarks report, for each encoder and corpus image, the time and
// allocations of encoding, the output size, and the PSNR and SSIM of the
// output decoded by the reference decoder; and for each decoder, the time
// and allocations of decoding reference-encoded files. Run them with
//
//	go test -tags interop -run '^$' -bench . -count 6 ./internal/interop/ | tee new.txt
//
// and compare runs with golang.org/x/perf/cmd/benchstat. Compare encoders by
// size against SSIM rather than by their quality settings, which mean
// different things to different encoders; BenchmarkWebPSize does so for
// webp.Encode against cwebp, BenchmarkAVIFSize for av1.Encode against
// avifenc, and BenchmarkJXLSize for jxl.EncodeLossyImage against cjxl,
// and each gives the ratio of their sizes at equal SSIM. The time of a
// reference tool includes starting its process and reading and writing
// files, so it is an upper bound, and its allocations are those of the
// harness only.

// benchCorpus is the part of the corpus that is benchmarked: the larger
// images of each kind, where per-image overhead does not dominate.
func benchCorpus() []imagetest.Case {
	var cs []imagetest.Case
	for _, c := range imagetest.Corpus() {
		b := c.Image.Bounds()
		if b.Dx()*b.Dy() >= 128*96 {
			cs = append(cs, c)
		}
	}
	return cs
}

// benchEncoder is an encoder under benchmark. encode is called in the
// timed loop; the input is prepared once, outside it.
type benchEncoder struct {
	name    string
	prepare func(b *testing.B, m image.Image) (encode func() []byte)
	decode  func(b *testing.B, data []byte) image.Image
}

// toolEncoder runs rt with the arguments that args returns for the input
// and output file names.
func toolEncoder(rt *refTool, out string, args func(in, out string) []string) func(*testing.B, image.Image) func() []byte {
	return func(b *testing.B, m image.Image) func() []byte {
		dir := b.TempDir()
		writeInputPNG(b, dir, "in.png", m)
		cmdArgs := args("in.png", out)
		return func() []byte {
			rt.run(b, dir, cmdArgs...)
			return readFile(b, filepath.Join(dir, out))
		}
	}
}

func cwebpEncoder(opts ...string) func(*testing.B, image.Image) func() []byte {
	return toolEncoder(cwebp, "out.webp", func(in, out string) []string {
		return append(append([]string{"-quiet"}, opts...), "-o", out, "--", in)
	})
}

func avifencEncoder(opts ...string) func(*testing.B, image.Image) func() []byte {
	return toolEncoder(avifenc, "out.avif", func(in, out string) []string {
		return append(append([]string{}, opts...), in, out)
	})
}

func webpBenchEncoders() []benchEncoder {
	decode := func(b *testing.B, data []byte) image.Image { return dwebpDecode(b, data) }
	encs := []benchEncoder{
		{name: "stored-vp8l-fixture", prepare: func(b *testing.B, m image.Image) func() []byte {
			var buf bytes.Buffer
			return func() []byte {
				buf.Reset()
				if err := encodeStoredWebP(&buf, m); err != nil {
					b.Fatal(err)
				}
				return buf.Bytes()
			}
		}, decode: decode},
		{name: "webp-lossless", prepare: func(b *testing.B, m image.Image) func() []byte {
			return func() []byte { return encodeWebP(b, m, &webp.Options{Lossless: true}) }
		}, decode: decode},
		{name: "cwebp-lossless", prepare: cwebpEncoder("-lossless"), decode: decode},
		{name: "cwebp-lossless-exact", prepare: cwebpEncoder("-lossless", "-exact"), decode: decode},
	}
	for _, q := range []string{"50", "75", "90"} {
		encs = append(encs, benchEncoder{
			name:    "cwebp-q" + q,
			prepare: cwebpEncoder("-q", q),
			decode:  decode,
		})
	}
	for _, q := range []int{50, 75, 90} {
		encs = append(encs, benchEncoder{
			name: fmt.Sprintf("webp-q%d", q),
			prepare: func(b *testing.B, m image.Image) func() []byte {
				return func() []byte { return encodeWebP(b, m, &webp.Options{Quality: q}) }
			},
			decode: decode,
		})
	}
	return encs
}

// avifBenchEncoders are avifenc at its default speed, and av1.Encode at
// the same quality settings, both on GOMAXPROCS threads: av1.Encode
// searches in up to that many goroutines, and avifenc is given as many
// with -j, read as each sub-benchmark starts. To compare at a given
// number, set GOMAXPROCS in the environment rather than with -cpu: the
// testing package takes the first measurement of a sub-benchmark that
// uses b.Loop before it applies -cpu. avifenc writes 4:2:0, which is all
// that av1.Encode codes, rather than its default of 4:4:4 for a PNG.
// av1.Encode, which the figures in docs/benchmarks.md measure, is given the image
// converted to 4:2:0 outside the timed loop, as toYCbCr420 converts it,
// and its output is wrapped in a file by av1AVIF inside it, rather than
// encoded with avif.Encode, which converts the image with internal/ycbcr
// and adds an alpha image. At quality 75 both also code 10-bit frames,
// avifenc with -d 10 and av1.EncodePlanes from the 10-bit planes that
// toPlanes10 converts outside the timed loop; avifdec decodes them to
// 8 bits to be scored against the image.
func avifBenchEncoders() []benchEncoder {
	decode := func(b *testing.B, data []byte) image.Image { return avifdecDecode(b, data) }
	var encs []benchEncoder
	for _, q := range []string{"50", "75", "90"} {
		encs = append(encs, benchEncoder{
			name: "avifenc-q" + q,
			prepare: func(b *testing.B, m image.Image) func() []byte {
				threads := strconv.Itoa(runtime.GOMAXPROCS(0))
				return avifencEncoder("-q", q, "-y", "420", "-s", "6", "-j", threads)(b, m)
			},
			decode: decode,
		})
	}
	for _, q := range []int{50, 75, 90} {
		encs = append(encs, benchEncoder{
			name: fmt.Sprintf("av1-q%d", q),
			prepare: func(b *testing.B, m image.Image) func() []byte {
				img := toYCbCr420(m)
				return func() []byte { return encodeAV1(b, img, q) }
			},
			decode: decode,
		})
	}
	// 10-bit frames at the default quality, which avifenc codes at the
	// same base_q_idx as an 8-bit one.
	encs = append(encs, benchEncoder{
		name: "avifenc-d10-q75",
		prepare: func(b *testing.B, m image.Image) func() []byte {
			threads := strconv.Itoa(runtime.GOMAXPROCS(0))
			return avifencEncoder("-q", "75", "-d", "10", "-y", "420", "-s", "6", "-j", threads)(b, m)
		},
		decode: decode,
	}, benchEncoder{
		name: "av1-d10-q75",
		prepare: func(b *testing.B, m image.Image) func() []byte {
			planes := toPlanes10(m, false)
			return func() []byte {
				e, err := av1.EncodePlanes(planes, &av1.Options{Quality: 75})
				if err != nil {
					b.Fatal(err)
				}
				return av1AVIF(b, e)
			}
		},
		decode: decode,
	})
	return encs
}

// jxlBenchEncoders are jxl.EncodeImage and cjxl losslessly, -d 0, and
// jxl.EncodeLossyImage and cjxl lossily at the same quality settings, -q,
// cjxl at its default effort, 7, and at effort 3, on one thread,
// --num_threads 0, as the jxl package encodes. cjxl is given the samples
// that jxl.EncodeImage codes, as jxlInputPAM writes them, which are those
// that jxl.EncodeLossyImage converts to XYB.
func jxlBenchEncoders() []benchEncoder {
	decode := func(b *testing.B, data []byte) image.Image { return djxlImage(b, data) }
	encs := []benchEncoder{
		{name: "jxl-lossless", prepare: func(b *testing.B, m image.Image) func() []byte {
			var buf bytes.Buffer
			return func() []byte {
				buf.Reset()
				if err := jxl.EncodeImage(&buf, m, nil); err != nil {
					b.Fatal(err)
				}
				return buf.Bytes()
			}
		}, decode: decode},
	}
	cjxlEncoder := func(opts ...string) func(*testing.B, image.Image) func() []byte {
		return func(b *testing.B, m image.Image) func() []byte {
			dir := b.TempDir()
			args := append(append(jxlInputPAM(b, dir, "in.pam", m), opts...), "--num_threads=0", "in.pam", "out.jxl")
			return func() []byte {
				cjxl.run(b, dir, args...)
				return readFile(b, filepath.Join(dir, "out.jxl"))
			}
		}
	}
	for _, e := range []string{"7", "3"} {
		encs = append(encs, benchEncoder{
			name:    "cjxl-lossless-e" + e,
			prepare: cjxlEncoder("-d", "0", "-e", e),
			decode:  decode,
		})
	}
	for _, q := range []int{50, 75, 90} {
		encs = append(encs, benchEncoder{
			name: fmt.Sprintf("jxl-q%d", q),
			prepare: func(b *testing.B, m image.Image) func() []byte {
				return func() []byte { return encodeJXLLossy(b, m, q) }
			},
			decode: decode,
		})
		for _, e := range []string{"7", "3"} {
			encs = append(encs, benchEncoder{
				name:    fmt.Sprintf("cjxl-q%d-e%s", q, e),
				prepare: cjxlEncoder("-q", strconv.Itoa(q), "-e", e),
				decode:  decode,
			})
		}
	}
	return encs
}

// encodeJXLLossy encodes m with jxl.EncodeLossyImage at quality.
func encodeJXLLossy(tb testing.TB, m image.Image, quality int) []byte {
	tb.Helper()
	var buf bytes.Buffer
	if err := jxl.EncodeLossyImage(&buf, m, &jxl.LossyOptions{Quality: quality}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// jxlInputPAM writes to dir/name a PAM file of the samples that
// jxl.EncodeImage codes for m, as jxlImageWant gives them, in greyscale
// or RGB, with alpha or not, of 8 or 16 bits, and returns the options
// that make cjxl code them as they are: --premultiply=1 when the alpha is
// associated with the colour, and the arguments that keep cjxl quiet.
func jxlInputPAM(tb testing.TB, dir, name string, m image.Image) []string {
	tb.Helper()
	want, bits, associated := jxlImageWant(m)
	b := m.Bounds()
	tuple := map[int]string{1: "GRAYSCALE", 2: "GRAYSCALE_ALPHA", 3: "RGB", 4: "RGB_ALPHA"}[len(want)]
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "P7\nWIDTH %d\nHEIGHT %d\nDEPTH %d\nMAXVAL %d\nTUPLTYPE %s\nENDHDR\n", b.Dx(), b.Dy(), len(want), 1<<bits-1, tuple)
	for i := range want[0] {
		for _, c := range want {
			if bits == 16 {
				buf.WriteByte(byte(c[i] >> 8))
			}
			buf.WriteByte(byte(c[i]))
		}
	}
	writeFile(tb, dir, name, buf.Bytes())
	if associated {
		return []string{"--quiet", "--premultiply=1"}
	}
	return []string{"--quiet"}
}

// djxlImage decodes data with djxl to an *image.Gray16 for an opaque
// greyscale image, an *image.RGBA64 for one whose alpha is associated
// with the colour, and an *image.NRGBA64 otherwise, from the NumPy array
// of its samples.
func djxlImage(tb testing.TB, data []byte) image.Image {
	tb.Helper()
	p, err := parseJXL(data)
	if err != nil {
		tb.Fatal(err)
	}
	m := &p.headers.Metadata
	npy := djxlNPY(tb, data)
	r := image.Rect(0, 0, npy.width, npy.height)
	n := npy.channels
	if n < 1 || n > 4 {
		tb.Fatalf("djxl decodes %d channels", n)
	}
	at := func(i, c int) uint16 { return uint16(jxlToInt(npy.pix[i*n+c], 16)) }
	if n == 1 {
		g := image.NewGray16(r)
		for i := range npy.width * npy.height {
			g.SetGray16(i%npy.width, i/npy.width, color.Gray16{at(i, 0)})
		}
		return g
	}
	pixel := func(i int) (r, g, b, a uint16) {
		a = 0xffff
		if n%2 == 0 {
			a = at(i, n-1)
		}
		if n <= 2 {
			v := at(i, 0)
			return v, v, v, a
		}
		return at(i, 0), at(i, 1), at(i, 2), a
	}
	if len(m.ExtraChannels) != 0 && m.ExtraChannels[0].AlphaAssociated {
		o := image.NewRGBA64(r)
		for i := range npy.width * npy.height {
			cr, cg, cb, ca := pixel(i)
			o.SetRGBA64(i%npy.width, i/npy.width, color.RGBA64{cr, cg, cb, ca})
		}
		return o
	}
	o := image.NewNRGBA64(r)
	for i := range npy.width * npy.height {
		cr, cg, cb, ca := pixel(i)
		o.SetNRGBA64(i%npy.width, i/npy.width, color.NRGBA64{cr, cg, cb, ca})
	}
	return o
}

// encodeAV1 encodes img with av1.Encode at quality and wraps the output in
// an AVIF file.
func encodeAV1(tb testing.TB, img image.Image, quality int) []byte {
	tb.Helper()
	e, err := av1.Encode(img, &av1.Options{Quality: quality})
	if err != nil {
		tb.Fatal(err)
	}
	return av1AVIF(tb, e)
}

func runEncodeBenchmarks(b *testing.B, encs []benchEncoder) {
	for _, enc := range encs {
		for _, c := range benchCorpus() {
			b.Run(fmt.Sprintf("%s/%s", enc.name, c.Name), func(b *testing.B) {
				encode := enc.prepare(b, c.Image)
				var data []byte
				b.ReportAllocs()
				for b.Loop() {
					data = encode()
				}
				data = bytes.Clone(data)
				imagetest.ReportCompression(b, c.Image, len(data), enc.decode(b, data))
			})
		}
	}
}

func BenchmarkWebPEncode(b *testing.B) { runEncodeBenchmarks(b, webpBenchEncoders()) }

func BenchmarkAVIFEncode(b *testing.B) { runEncodeBenchmarks(b, avifBenchEncoders()) }

func BenchmarkJXLEncode(b *testing.B) { runEncodeBenchmarks(b, jxlBenchEncoders()) }

// sizeQualities are the quality settings at which BenchmarkWebPSize,
// BenchmarkAVIFSize and BenchmarkJXLSize sample each lossy encoder, the
// same for both encoders of a format. The curves are compared at equal
// SSIM, not at equal setting, so the settings only need
// to cover both encoders' range of quality densely enough for linear
// interpolation between them.
var sizeQualities = func() []int {
	var qs []int
	for q := 5; q <= 100; q += 5 {
		qs = append(qs, q)
	}
	return qs
}()

// BenchmarkWebPSize reports, for each image of the benchmark corpus, the
// size of webp.Encode output relative to that of libwebp's cwebp, lossy as
// "lossy-size/cwebp" and lossless as "lossless-size/cwebp": 1.25 means 25%
// larger. Each is a unit of its own, so that benchstat gives each its own
// table, whose geomean is the ratio over the corpus.
//
// The lossy ratio is taken at equal SSIM rather than at equal quality
// setting, with imagetest.SizeRatio over the curves that sizeQualities
// samples, every file decoded by dwebp; "SSIM-min" and "SSIM-max" are the
// range of SSIM that both encoders reach, over which the ratio is the mean.
// cwebp runs with its default options, which include its own changes to
// the colour under alpha 0; SSIM is computed on premultiplied colour, which
// they do not change. The lossless ratio is against cwebp -lossless -exact,
// which keeps the colour under alpha 0 as webp.Encode does.
//
// The metrics depend only on the encoders and the corpus, not on the
// machine or the run, so one iteration of each is enough:
//
//	go test -tags interop -run '^$' -bench WebPSize -benchtime 1x ./internal/interop/
//
// Each iteration encodes and decodes the image many times with the
// reference tools, so its time is not reported; BenchmarkWebPEncode
// reports the time and allocations of the encoders.
func BenchmarkWebPSize(b *testing.B) {
	for _, c := range benchCorpus() {
		b.Run(c.Name, func(b *testing.B) {
			dir := b.TempDir()
			writeInputPNG(b, dir, "in.png", c.Image)
			point := func(data []byte) imagetest.RatePoint {
				ssim, err := imagetest.SSIM(c.Image, dwebpDecode(b, data))
				if err != nil {
					b.Fatal(err)
				}
				return imagetest.RatePoint{Bytes: len(data), SSIM: ssim}
			}
			var lossy, lo, hi, lossless float64
			for b.Loop() {
				var ours, ref []imagetest.RatePoint
				for _, q := range sizeQualities {
					ours = append(ours, point(encodeWebP(b, c.Image, &webp.Options{Quality: q})))
					cwebp.run(b, dir, "-quiet", "-q", strconv.Itoa(q), "-o", "out.webp", "--", "in.png")
					ref = append(ref, point(readFile(b, filepath.Join(dir, "out.webp"))))
				}
				var err error
				lossy, lo, hi, err = imagetest.SizeRatio(ours, ref)
				if err != nil {
					b.Fatalf("webp.Encode %v against cwebp %v: %v", ours, ref, err)
				}

				data := encodeWebP(b, c.Image, &webp.Options{Lossless: true})
				cwebp.run(b, dir, "-quiet", "-lossless", "-exact", "-o", "out.webp", "--", "in.png")
				lossless = float64(len(data)) / float64(len(readFile(b, filepath.Join(dir, "out.webp"))))
			}
			b.ReportMetric(0, "ns/op")
			b.ReportMetric(lossy, "lossy-size/cwebp")
			b.ReportMetric(lo, "SSIM-min")
			b.ReportMetric(hi, "SSIM-max")
			b.ReportMetric(lossless, "lossless-size/cwebp")
		})
	}
}

// BenchmarkAVIFSize reports, for each opaque image of the benchmark corpus,
// the size of av1.Encode output, in the file that av1AVIF wraps it in,
// relative to that of libavif's avifenc as "lossy-size/avifenc": 1.25
// means 25% larger. The ratio is taken at equal SSIM, as BenchmarkWebPSize
// takes it, over the curves that sizeQualities samples with Quality and
// with -q, every file decoded by avifdec; "SSIM-min" and "SSIM-max" are the
// range of SSIM over which it is the mean. avifenc runs at its default
// speed and writes 4:2:0, as avifBenchEncoders runs it. The images with
// alpha are left out: av1.Encode codes no alpha, while avifenc adds an
// alpha image to the file.
//
// As for BenchmarkWebPSize, one iteration is enough:
//
//	go test -tags interop -run '^$' -bench AVIFSize -benchtime 1x ./internal/interop/
func BenchmarkAVIFSize(b *testing.B) {
	for _, c := range benchCorpus() {
		if c.Kind == imagetest.Alpha {
			continue
		}
		b.Run(c.Name, func(b *testing.B) {
			dir := b.TempDir()
			writeInputPNG(b, dir, "in.png", c.Image)
			img := toYCbCr420(c.Image)
			point := func(data []byte) imagetest.RatePoint {
				ssim, err := imagetest.SSIM(c.Image, avifdecDecode(b, data))
				if err != nil {
					b.Fatal(err)
				}
				return imagetest.RatePoint{Bytes: len(data), SSIM: ssim}
			}
			var ratio, lo, hi float64
			for b.Loop() {
				var ours, ref []imagetest.RatePoint
				for _, q := range sizeQualities {
					ours = append(ours, point(encodeAV1(b, img, q)))
					avifenc.run(b, dir, "-q", strconv.Itoa(q), "-y", "420", "-s", "6", "-j", "1", "in.png", "out.avif")
					ref = append(ref, point(readFile(b, filepath.Join(dir, "out.avif"))))
				}
				var err error
				ratio, lo, hi, err = imagetest.SizeRatio(ours, ref)
				if err != nil {
					b.Fatalf("av1.Encode %v against avifenc %v: %v", ours, ref, err)
				}
			}
			b.ReportMetric(0, "ns/op")
			b.ReportMetric(ratio, "lossy-size/avifenc")
			b.ReportMetric(lo, "SSIM-min")
			b.ReportMetric(hi, "SSIM-max")
		})
	}
}

// BenchmarkJXLSize reports, for each image of the benchmark corpus, the
// size of the files that the jxl package writes relative to those of
// cjxl, at its default effort, 7, and at effort 3, each given the
// samples that jxl.EncodeImage codes, as jxlBenchEncoders gives them.
//
// The lossless ratios, of jxl.EncodeImage against cjxl -d 0, are
// "lossless-size/cjxl" and "lossless-size/cjxl-e3". Both are lossless, so
// they are compared at the same quality.
//
// The lossy ratios, of jxl.EncodeLossyImage against cjxl -q, are
// "lossy-size/cjxl" and "lossy-size/cjxl-e3", taken at equal SSIM, as
// BenchmarkWebPSize takes them, over the curves that sizeQualities
// samples, every file decoded by djxl; "SSIM-min" and "SSIM-max", and
// "SSIM-min-e3" and "SSIM-max-e3", are the ranges of SSIM over which each
// is the mean. cjxl chooses its own coding tools, AFV and transforms
// larger than 32 × 32, adaptive quantisation and the restoration filters
// among them, which the encoder leaves out, as the package documentation
// says.
//
// BenchmarkJXLEncode reports the time and allocations of encoding. As for
// BenchmarkWebPSize, one iteration is enough:
//
//	go test -tags interop -run '^$' -bench JXLSize -benchtime 1x ./internal/interop/
func BenchmarkJXLSize(b *testing.B) {
	for _, c := range benchCorpus() {
		b.Run(c.Name, func(b *testing.B) {
			dir := b.TempDir()
			opts := jxlInputPAM(b, dir, "in.pam", c.Image)
			cjxlFile := func(args ...string) []byte {
				cjxl.run(b, dir, append(append(opts, args...), "--num_threads=0", "in.pam", "out.jxl")...)
				return readFile(b, filepath.Join(dir, "out.jxl"))
			}
			point := func(data []byte) imagetest.RatePoint {
				ssim, err := imagetest.SSIM(c.Image, djxlImage(b, data))
				if err != nil {
					b.Fatal(err)
				}
				return imagetest.RatePoint{Bytes: len(data), SSIM: ssim}
			}
			var e7, e3 float64
			var lossy [2]struct{ ratio, lo, hi float64 }
			for b.Loop() {
				var buf bytes.Buffer
				if err := jxl.EncodeImage(&buf, c.Image, nil); err != nil {
					b.Fatal(err)
				}
				ratio := func(effort string) float64 {
					return float64(buf.Len()) / float64(len(cjxlFile("-d", "0", "-e", effort)))
				}
				e7, e3 = ratio("7"), ratio("3")

				var ours []imagetest.RatePoint
				for _, q := range sizeQualities {
					ours = append(ours, point(encodeJXLLossy(b, c.Image, q)))
				}
				for i, effort := range []string{"7", "3"} {
					var ref []imagetest.RatePoint
					for _, q := range sizeQualities {
						ref = append(ref, point(cjxlFile("-q", strconv.Itoa(q), "-e", effort)))
					}
					l := &lossy[i]
					var err error
					l.ratio, l.lo, l.hi, err = imagetest.SizeRatio(ours, ref)
					if err != nil {
						b.Fatalf("jxl.EncodeLossyImage %v against cjxl -e %s %v: %v", ours, effort, ref, err)
					}
				}
			}
			b.ReportMetric(0, "ns/op")
			b.ReportMetric(e7, "lossless-size/cjxl")
			b.ReportMetric(e3, "lossless-size/cjxl-e3")
			b.ReportMetric(lossy[0].ratio, "lossy-size/cjxl")
			b.ReportMetric(lossy[0].lo, "SSIM-min")
			b.ReportMetric(lossy[0].hi, "SSIM-max")
			b.ReportMetric(lossy[1].ratio, "lossy-size/cjxl-e3")
			b.ReportMetric(lossy[1].lo, "SSIM-min-e3")
			b.ReportMetric(lossy[1].hi, "SSIM-max-e3")
		})
	}
}

// BenchmarkWebPEncodeAll compares webp.EncodeAll with img2webp on each
// sequence, losslessly and at quality 75, by time, allocations and size,
// and by the mean SSIM of the canvases that anim_dump assembles against
// those of the source. EncodeAll is given the frames as the sequence codes
// them, while img2webp is given the canvases and chooses the frame
// rectangles, blending and disposal itself, as well as dropping colour
// under alpha 0 unless given -exact, so it has more freedom than EncodeAll
// to make the file small.
func BenchmarkWebPEncodeAll(b *testing.B) {
	type animEncoder struct {
		name    string
		prepare func(*testing.B, *imagetest.Sequence) func() []byte
	}
	tool := func(args ...string) func(*testing.B, *imagetest.Sequence) func() []byte {
		return func(b *testing.B, s *imagetest.Sequence) func() []byte {
			return img2webpCommand(b, s, func(imagetest.SequenceFrame) []string { return args })
		}
	}
	var encs []animEncoder
	for _, enc := range webpAnimEncoders {
		encs = append(encs, animEncoder{enc.name, func(b *testing.B, s *imagetest.Sequence) func() []byte {
			return func() []byte { return encodeAllWebP(b, s, enc.o) }
		}})
	}
	encs = append(encs,
		animEncoder{"img2webp-lossless", tool("-lossless")},
		animEncoder{"img2webp-lossless-exact", tool("-lossless", "-exact")},
		animEncoder{"img2webp-q75", tool("-lossy", "-q", "75")},
	)
	for _, enc := range encs {
		for _, s := range imagetest.Sequences() {
			b.Run(fmt.Sprintf("%s/%s", enc.name, s.Name), func(b *testing.B) {
				encode := enc.prepare(b, &s)
				var data []byte
				b.ReportAllocs()
				for b.Loop() {
					data = encode()
				}
				data = bytes.Clone(data)
				b.ReportMetric(float64(len(data)), "bytes")
				want := s.Canvases()
				got := animDumpDecode(b, data)
				if len(got) != len(want) {
					b.Fatalf("anim_dump assembled %d canvases, want %d", len(got), len(want))
				}
				var sum float64
				for i := range got {
					ssim, err := imagetest.SSIM(want[i], got[i])
					if err != nil {
						b.Fatal(err)
					}
					sum += ssim
				}
				b.ReportMetric(sum/float64(len(got)), "SSIM")
			})
		}
	}
}

// jxlCanvasesInput returns the APNG file that png.EncodeAll writes of the
// canvases of s, as jpegxl.EncodeAll is given them in
// BenchmarkJXLEncodeAll: each a whole frame that replaces the one before,
// of the duration of its frame, 1 ms for one of 0, played without end.
func jxlCanvasesInput(tb testing.TB, s *imagetest.Sequence) []byte {
	tb.Helper()
	a := &png.Animation{Config: image.Config{Width: s.Width, Height: s.Height}, DefaultIsFrame: true}
	for i, c := range s.Canvases() {
		a.Frames = append(a.Frames, png.Frame{Image: c, DelayNum: uint16(max(s.Frames[i].DurationMS, 1)), DelayDen: 1000, Blend: png.BlendSource})
	}
	var buf bytes.Buffer
	if err := png.EncodeAll(&buf, a, nil); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// BenchmarkJXLEncodeAll compares jpegxl.EncodeAll with cjxl on each
// sequence, losslessly and at quality 75, by time, allocations and size,
// and by the mean SSIM of the frames that jpegxl.DecodeAll returns
// against the canvases of the source. EncodeAll is given the canvases,
// each a whole frame of a duration of at least 1 ms, and codes each
// after the first over the region that changes from the one before it.
// cjxl is given, on one thread at its default effort, 7, and at effort 3,
// the APNG file of the sequence that jxlAnimationInput writes, whose
// frames are cropped to their rectangles, blended or not, and of
// duration 0 for some, which it codes as layers of the next, and the APNG
// file of the canvases that EncodeAll is given, which it codes whole.
func BenchmarkJXLEncodeAll(b *testing.B) {
	type animEncoder struct {
		name    string
		prepare func(*testing.B, *imagetest.Sequence) func() []byte
		// cropped reports that the encoder is given the frames of the
		// sequence rather than its canvases, of which only those with a
		// duration or the last are displayed.
		cropped bool
	}
	encodeAll := func(o *jpegxl.Options) func(*testing.B, *imagetest.Sequence) func() []byte {
		return func(b *testing.B, s *imagetest.Sequence) func() []byte {
			a := &jpegxl.Animation{}
			for i, c := range s.Canvases() {
				d := time.Duration(max(s.Frames[i].DurationMS, 1)) * time.Millisecond
				a.Frames = append(a.Frames, jpegxl.Frame{Image: c, Duration: d})
			}
			var buf bytes.Buffer
			return func() []byte {
				buf.Reset()
				if err := jpegxl.EncodeAll(&buf, a, o); err != nil {
					b.Fatal(err)
				}
				return buf.Bytes()
			}
		}
	}
	tool := func(input func(testing.TB, *imagetest.Sequence) []byte, args ...string) func(*testing.B, *imagetest.Sequence) func() []byte {
		return func(b *testing.B, s *imagetest.Sequence) func() []byte {
			dir := b.TempDir()
			writeFile(b, dir, "in.png", input(b, s))
			args := append(append([]string{"--quiet"}, args...), "--num_threads=0", "in.png", "out.jxl")
			return func() []byte {
				cjxl.run(b, dir, args...)
				return readFile(b, filepath.Join(dir, "out.jxl"))
			}
		}
	}
	encs := []animEncoder{
		{"jpegxl-lossless", encodeAll(&jpegxl.Options{Lossless: true}), false},
		{"jpegxl-q75", encodeAll(&jpegxl.Options{Quality: 75}), false},
	}
	for _, e := range []string{"7", "3"} {
		for _, mode := range []struct {
			name string
			args []string
		}{{"lossless", []string{"-d", "0"}}, {"q75", []string{"-q", "75"}}} {
			args := append(slices.Clone(mode.args), "-e", e)
			encs = append(encs,
				animEncoder{fmt.Sprintf("cjxl-%s-e%s-cropped", mode.name, e), tool(jxlAnimationInput, args...), true},
				animEncoder{fmt.Sprintf("cjxl-%s-e%s-whole", mode.name, e), tool(jxlCanvasesInput, args...), false},
			)
		}
	}
	for _, enc := range encs {
		for _, s := range imagetest.Sequences() {
			b.Run(fmt.Sprintf("%s/%s", enc.name, s.Name), func(b *testing.B) {
				encode := enc.prepare(b, &s)
				var data []byte
				b.ReportAllocs()
				for b.Loop() {
					data = encode()
				}
				data = bytes.Clone(data)
				b.ReportMetric(float64(len(data)), "bytes")
				var want []*image.NRGBA
				for i, c := range s.Canvases() {
					if !enc.cropped || s.Frames[i].DurationMS != 0 || i == len(s.Frames)-1 {
						want = append(want, c)
					}
				}
				got, err := jpegxl.DecodeAll(bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				if len(got.Frames) != len(want) {
					b.Fatalf("DecodeAll returned %d frames, want %d", len(got.Frames), len(want))
				}
				var sum float64
				for i, f := range got.Frames {
					ssim, err := imagetest.SSIM(want[i], f.Image)
					if err != nil {
						b.Fatal(err)
					}
					sum += ssim
				}
				b.ReportMetric(sum/float64(len(want)), "SSIM")
			})
		}
	}
}

func BenchmarkWebPDecode(b *testing.B) {
	for _, c := range benchCorpus() {
		for _, mode := range []struct {
			name string
			args []string
		}{
			{"lossless", []string{"-lossless"}},
			{"q75", []string{"-q", "75"}},
		} {
			data := cwebpEncode(b, c.Image, mode.args...)
			b.Run(fmt.Sprintf("dwebp/%s/%s", mode.name, c.Name), func(b *testing.B) {
				dir := b.TempDir()
				writeFile(b, dir, "in.webp", data)
				b.ReportAllocs()
				for b.Loop() {
					dwebp.run(b, dir, "-quiet", "-o", "out.png", "--", "in.webp")
				}
			})
			decoders := lossyDecoders
			if mode.name == "lossless" {
				decoders = losslessDecoders
			}
			for _, dec := range decoders {
				b.Run(fmt.Sprintf("%s/%s/%s", dec.name, mode.name, c.Name), func(b *testing.B) {
					b.ReportAllocs()
					for b.Loop() {
						if _, err := dec.decode(bytes.NewReader(data)); err != nil {
							b.Fatal(err)
						}
					}
				})
			}
		}
	}
}

// BenchmarkAVIFDecode measures avifdec, writing an 8-bit PNG, and each
// Go AVIF decoder on the files that avifenc writes from the benchmark
// corpus at quality 75 in 4:2:0, which the AV1 Main profile codes.
func BenchmarkAVIFDecode(b *testing.B) {
	for _, c := range benchCorpus() {
		data := avifencEncode(b, c.Image, "-q", "75", "-s", "6", "-y", "420")
		b.Run("avifdec/q75/"+c.Name, func(b *testing.B) {
			dir := b.TempDir()
			writeFile(b, dir, "in.avif", data)
			b.ReportAllocs()
			for b.Loop() {
				avifdec.run(b, dir, "-d", "8", "in.avif", "out.png")
			}
		})
		for _, dec := range avifDecoders {
			b.Run(fmt.Sprintf("%s/q75/%s", dec.name, c.Name), func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := dec.decode(bytes.NewReader(data)); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
