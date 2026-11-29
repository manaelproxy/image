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
	"path/filepath"
	"testing"

	"manael.org/x/image/internal/imagetest"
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
// different things to different encoders. The time of a reference tool
// includes starting its process and reading and writing files, so it is an
// upper bound, and its allocations are those of the harness only.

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

func avifBenchEncoders() []benchEncoder {
	decode := func(b *testing.B, data []byte) image.Image { return avifdecDecode(b, data) }
	var encs []benchEncoder
	for _, q := range []string{"50", "75", "90"} {
		encs = append(encs, benchEncoder{
			name:    "avifenc-q" + q,
			prepare: avifencEncoder("-q", q, "-s", "6", "-j", "1"),
			decode:  decode,
		})
	}
	// manael.org/x/image/avif.Encode is added here once it exists.
	return encs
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

func BenchmarkAVIFDecode(b *testing.B) {
	for _, c := range benchCorpus() {
		data := avifencEncode(b, c.Image, "-q", "75", "-s", "6")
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
