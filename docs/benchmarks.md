# Benchmarks

The figures on this page are measurements of particular runs. They are not a bound on the size, speed or memory of every image, and they are not a guarantee that a later build matches them. A change to an encoder is compared by the benchmarks [CONTRIBUTING.md](../CONTRIBUTING.md) names, on the same corpus, and those runs replace a figure here only when they are recorded with their date.

Each ratio is the module's encoder divided by the pinned reference, so 1.10 means 10% larger or slower. The corpus is the one in `internal/imagetest`, generated images plus one photograph, pinned by pixel hash. The photograph's provenance is in [THIRD_PARTY.md](../THIRD_PARTY.md).

SSIM, where it is the quality measure, is computed on luma. No figure was taken at equal PSNR, with the chroma weighed, or by a perceptual metric, unless the section says so. Peak resident set and the bytes a benchmark allocates are how a change is weighed. They are not a limit a decoder enforces, and they are not a caller's budget for untrusted input. That budget is in [Resource limits](resource-limits.md).

The gaps follow from [Design](design.md): encoder-side methods under patents in force are left out, there is no handwritten assembly or experimental SIMD, and each search prefers a stated cost over peak speed. The sections below keep the choices next to the ratios they explain. [PATENTS.md](../PATENTS.md) is the record of the claims.

## WebP

The WebP encoders were measured against `cwebp` from libwebp 1.6.0, the pinned reference, on 29 November 2026, over the 14 images of the benchmark corpus in `internal/imagetest`: one photograph of 750 × 562 pixels and 13 generated images of at most 256 × 192. Each figure is that of `webp.Encode` divided by that of `cwebp`, so 1.10 means 10% larger or slower.

| Relative to `cwebp`                | Lossy | Lossless |
| ---------------------------------- | ----- | -------- |
| Size, geometric mean of the corpus | 0.93  | 1.01     |
| Size, photograph                   | 1.01  | 1.02     |
| Encode time, total of the corpus   | 3.0   | 1.4      |
| Encode time, photograph            | 3.6   | 1.2      |
| Peak memory, photograph            | 1.9   | 0.77     |

- **Size** comes from `BenchmarkWebPSize`, as [CONTRIBUTING.md](../CONTRIBUTING.md) describes. Lossy files are compared at equal SSIM, over the range of SSIM that both encoders reach as `Quality` and `-q` run from 5 to 100, against `cwebp` at its default settings; lossless files are compared with `cwebp -lossless -exact`.

  The lossy lead comes mostly from the generated gradients and illustrations, which are up to 21% smaller; on the four photographs, the real one and three generated, the two encoders are within 2.5% of each other. Lossless files range from 33% smaller, for a radial gradient, to 20% larger, for an illustration.

  SSIM is the only measure of quality taken, so the ratio at equal PSNR or by a perceptual metric is not known. `cwebp` makes smaller files at its slower settings: `-lossless -exact -z 9` is a further 4.9% smaller over the corpus, so `webp.Encode` is 6% larger than that, and the lossy `-m 6` was not measured.
- **Encode time** is the median of six runs of `BenchmarkWebPEncode` for `webp.Encode`, and for `cwebp` the encoding time that `cwebp -v` reports to the millisecond, which leaves out starting the process and reading the PNG. Lossy figures are at quality 75; over the corpus, quality 50 takes 3.0 times as long and quality 90 3.4 times. Both encoders run on a single core of an Intel Core Ultra 5 125H, `cwebp` without `-mt`. Losslessly, the small generated images take several times as long as with `cwebp`, because the search for transforms, a palette and prefix code tiles costs about the same whatever the image holds.
- **Peak memory** is the peak resident set size of a process that reads the PNG and encodes it once, measured outside the benchmarks: 8.6 MiB against 4.6 MiB lossy, and 20.8 MiB against 27.0 MiB lossless. For the smaller images both processes stay within a few MiB of an empty one, which this measure cannot separate from the encoding. `BenchmarkWebPEncode` reports the bytes allocated per encode instead, 3.1 MiB lossy and 31 MiB lossless for the photograph, which is the figure a change to an encoder reports.

The gap that remains, and the time the encoders take, follow from choices the project makes on purpose:

- **Encoder-side methods claimed by patents in force are left out.** The WebM bitstream licence covers only what the specifications require, so the encoders keep clear of the claimed ways of making the choices the specifications leave to an encoder, as [PATENTS.md](../PATENTS.md) records with the claims.

  The VP8L encoder finds its backward references in a single greedy pass, compared by match length, and never selects them again from a model of the references it found or by a cost of their distance (US 8,175,403 and US 8,160,372, expected to expire in 2031 and 2030).

  The VP8L encoder chooses each predictor block's mode without weighing the modes of the blocks around it, fits the color transform without an estimate of entropy, and gives prefix code groups to fixed tiles rather than to clusters of blocks with similar statistics (the family of US 8,615,138, expected to expire in 2031 in the US and 2032 in China).
- **The VP8 encoder uses one quantizer and one loop filter level for the whole frame.** `cwebp` divides a frame into four segments by default, each with its own quantizer and filter level, as `cwebp -v` reports. Segmentation and per-macroblock loop filter adjustment are the features that US 9,924,161 and US 8,897,591 are named after, so adding either first repeats the check of PATENTS.md against their claims. Rate control, which would aim at a file size, is not implemented either.
- **Maintainability and compression ratio come before peak speed.** Each choice is a plain search whose cost the code states: every macroblock is coded with each 16 × 16 luma mode and with `B_PRED`, and with each chroma mode, and keeps the cheapest; each block's levels are chosen on its own, with the specification's default probabilities, rather than by a trellis over the token contexts; the VP8L transforms and block sizes are chosen by an estimate of entropy, and the prefix code tiles by the exact size of the result. The search costs time, lossy encoding taking about three times as long as with `cwebp`, and `Options` offers no setting that trades size for speed.
- **No handwritten assembly or experimental SIMD.** The encoders are portable Go, as the [design principles](design.md) require, whereas libwebp has SSE2, SSE4.1 and NEON versions of its inner loops. Part of the difference in time is that, and it is not meant to be closed.

The encoders also run in one goroutine, as `cwebp` runs on one thread without `-mt`. That is not a choice: the design principles allow goroutines, and the AV1 encoder searches in several, but the WebP encoders have not been made to.

## AVIF

The AV1 encoder that `avif.Encode` uses was measured against `avifenc` from libavif 1.4.2 with libaom, the pinned reference, on 29 November 2026, and its encode time again on 30 November 2026, over the 10 opaque images of the benchmark corpus in `internal/imagetest`: one photograph of 750 × 562 pixels and 9 generated images of at most 256 × 192.

The measured encoder is `av1.Encode`, given the image converted to 4:2:0 by `image/color` and its output wrapped in a file by the tests, as the benchmarks still do: they were written before `avif.Encode` existed, which converts the image with `internal/ycbcr` instead, whose chroma rounds differently, so its files of the same images differ slightly from those measured.

`avifenc` runs at its default speed, `-s 6`, and writes 4:2:0 with `-y 420`, since 4:2:0 is all the encoder codes. Each figure is that of `av1.Encode` divided by that of `avifenc`, so 1.10 means 10% larger or slower.

| Relative to `avifenc`                        | Lossy |
| -------------------------------------------- | ----- |
| Size, geometric mean of the corpus           | 1.01  |
| Size, photograph                             | 0.97  |
| Encode time, total of the corpus, one thread | 4.6   |
| Encode time, photograph, one thread          | 3.7   |
| Encode time, total of the corpus, 18 threads | 4.0   |
| Encode time, photograph, 18 threads          | 3.3   |

- **Size** comes from `BenchmarkAVIFSize`, as [CONTRIBUTING.md](../CONTRIBUTING.md) describes: the files are compared at equal SSIM, over the range of SSIM that both encoders reach as `Quality` and `-q` run from 5 to 100.

  On the four photographs, the real one and three generated, the encoder is 2% to 6% smaller; the two illustrations are 11% and 22% larger, and the gradients range from 14% smaller to 18% larger.

  The images with alpha are left out, since `av1.Encode` codes a single frame and the alpha image that `avif.Encode` adds is lossless. SSIM is the only measure of quality taken, and it is computed on luma, so the ratio at equal PSNR, or with the chroma weighed, is not known; neither is the ratio against `avifenc`'s slower speeds.
- **Encode time** is the median of six runs of `BenchmarkAVIFEncode` at quality 75 on an Intel Core Ultra 5 125H, which has 14 cores and 18 threads: once with both encoders on one thread, `GOMAXPROCS=1` and `avifenc -j 1`, and once with both on all 18, `av1.Encode` searching in up to 18 goroutines and `avifenc` with `-j 18`. The time of `avifenc` is that of its whole process, including starting it and reading the PNG, so the ratios understate the difference, most for the small generated images. Over the corpus, quality 50 takes 5.5 times as long as `avifenc` on one thread and 4.4 times on 18, and quality 90 4.0 and 3.8 times.

  The encoder searches the rows of 64 × 64 superblocks in a wavefront, each row two superblocks behind the one above, so it runs in no more goroutines than the image has rows of superblocks, or half as many as it has columns: on 18 threads it encodes the photograph, in six, 2.8 times as fast as on one, and the generated images of 256 × 192, in two, 1.4 times as fast, while the gradients take one, as on one thread. `avifenc` encodes the photograph 2.5 times as fast on 18 threads as on one.

  The encoder allocates 4.9 MiB per encode of the photograph on one thread and 15 MiB on 18, about 2 MiB for each goroutine more; the allocations of `avifenc`, a separate process, are not measured.

Where the encoder falls behind, and the time it takes, follow from choices the project makes on purpose:

- **The in-loop filters and the optional coding tools are off.** At its default speed `avifenc` applies the deblocking filter and CDEF, which remove the blocking and ringing at the edges that the illustrations are full of, may choose each block's transform size, and enables filter intra, the intra edge filter and the screen content tools, palette among them, as its frame headers show. The encoder uses none of them, nor chroma from luma, the extended partitions or 4 × 4 blocks. Using one is a choice that the specification leaves to the encoder, and how an encoder makes such choices is outside what the AOMedia licence covers, so adding one first records its check in [PATENTS.md](../PATENTS.md), as the choices made so far are recorded.
- **The rate-distortion search has fixed bounds.** Each choice is the one that costs least by the squared error plus a multiple of the bits, among a fixed number of candidates: the four partitions of every block from 64 × 64 down to 16 × 16 and three of an 8 × 8 block, the two luma modes and the one chroma mode whose predictions cost least, the angle deltas of one directional mode, and every transform type for the chosen mode only. The work per pixel therefore does not depend on the image, and the documentation of `rdChooser` in `internal/av1` states what each bound saves and costs. The search takes most of the time, and `Options` offers no setting that trades size for speed.
- **No handwritten assembly or experimental SIMD.** The encoder is portable Go, whereas libaom has SIMD versions of its inner loops. Part of the difference in time is that, and it is not meant to be closed.

## JPEG XL

`jpegxl.Encode` codes losslessly with `jxl.EncodeImage`, as one Modular frame, and lossily with `jxl.EncodeLossyImage`, as one VarDCT frame in XYB with any alpha coded losslessly. The encoders were measured against `cjxl` from libjxl 0.13.0, the pinned reference, on 3 December 2026, over the 14 images of the benchmark corpus in `internal/imagetest`: one photograph of 750 × 562 pixels and 13 generated images of at most 256 × 192. `cjxl` runs at its default effort, 7, and at effort 3, on one thread (`--num_threads=0`), as the encoders, which use one goroutine, run. Each figure is that of the encoder divided by that of `cjxl`, so 1.10 means 10% larger or slower.

| Relative to `cjxl`                             | Lossless, `-e 7` | Lossless, `-e 3` | Lossy, `-e 7` | Lossy, `-e 3` |
| ---------------------------------------------- | ---------------- | ---------------- | ------------- | ------------- |
| Size, geometric mean of the corpus             | 0.88             | 0.56             | 1.15          | 0.83          |
| Size, geometric mean without the gradients     | 1.09             | 0.87             | 1.18          | 0.90          |
| Size, photograph                               | 1.05             | 0.98             | 1.15          | 1.07          |
| Encode time, total of the corpus               | 11               | 46               | 2.0           | 6.1           |
| Encode time, photograph                        | 8.6              | 54               | 2.1           | 10            |
| Peak memory, photograph                        | 4.7              | 5.4              | 1.8           | 2.5           |

The figures were measured before the encoder wrote patches for repeated content, and have not been measured again.

- **Size** comes from `BenchmarkJXLSize`, as [CONTRIBUTING.md](../CONTRIBUTING.md) describes. Lossless files are compared with `cjxl -d 0` given the same samples. Lossy files are compared at equal SSIM, over the range of SSIM that both encoders reach as `Quality` and `-q` run from 5 to 100.

  The four gradients move the mean over the corpus more than the other images do, so the table also gives it without them. Losslessly, the encoder codes them in 0.34 to 1.06 times the size of `cjxl` at effort 7 and 0.04 to 0.55 times at effort 3. Lossily, they range from 0.38 to 3.1 times the size at effort 7 and from 0.36 to 0.90 times at effort 3.

  Losslessly, the photographs and the images with graded alpha are 0.87 to 1.06 times the size of `cjxl` at effort 7, and the two illustrations and the image with binary alpha 1.24 to 1.37 times. At effort 3, all of them are 0.41 to 1.02 times.

  Lossily, the photographs are 1.15 to 1.25 times the size of `cjxl` at effort 7, the illustrations 1.02 and 1.09 times, and the images with alpha 1.06 to 1.57 times. At effort 3, the same images are 0.69 to 1.07 times.

  SSIM is the only measure of quality taken, and it is computed on luma, so the ratio at equal PSNR, with the chroma weighed, or by a perceptual metric such as the Butteraugli distance that `cjxl` aims at, is not known.
- **Encode time** is the median of six runs of `BenchmarkJXLEncode` on an Intel Core Ultra 5 125H. Lossy figures are at quality 75; over the corpus, quality 50 takes 1.9 times as long as `cjxl` at effort 7 and 6.2 times as at effort 3, and quality 90 2.4 and 6.9 times. The time of `cjxl` is that of its whole process, including starting it and reading a PAM file, so the ratios understate the difference, most for the small generated images.
- **Peak memory** is the peak resident set size of a process that reads the PNG file of the photograph and encodes it once, measured outside the benchmarks: 131 MiB losslessly, against 28 MiB for `cjxl` at effort 7 and 24 MiB at effort 3, and 60 MiB at quality 75, against 33 MiB and 24 MiB. A process that only reads the PNG file peaks at 5 MiB. `BenchmarkJXLEncode` reports the bytes allocated per encode instead, 534 MiB losslessly and 89 MiB at quality 75 for the photograph, which is the figure a change to an encoder reports.

Where the encoders fall behind, and the time and memory they take, follow from choices the project makes on purpose:

- **Coding tools that [PATENTS.md](../PATENTS.md) leaves out.** The lossy encoder writes no AFV varblocks and no transforms smaller than 8 × 8 or larger than 32 × 32, gives every varblock of a frame the same quantisation instead of an adaptive quantisation field, and asks for neither of the restoration filters, the edge-preserving filter and the Gabor-like transform.

  At its default effort, `cjxl` coded the photograph with AFV varblocks, the identity transform and DCTs of 2 × 2, 4 × 8 and up to 64 × 64, an adaptive quantisation field and both filters, and at quality 50 with patches too. At effort 3 it coded it with DCT8 alone and one quantisation for the frame, which the encoder has too, and with the edge-preserving filter, which it does not. Turned off in `cjxl`, the restoration filters make its files 4% larger at effort 3 at equal SSIM, over the corpus without the gradients, and the same size at effort 7; on the photograph, 3% larger at effort 3 and 8% at effort 7.

  The lossless encoder takes its MA trees from a fixed set in the code and keeps the one that makes each stream smallest, instead of learning a tree from the image as `cjxl` does. It codes the indices of a palette in a context of their own, whatever the indices around them. The illustrations and the image with binary alpha are coded with a palette, so nearly all of their streams are indices, whose contexts no choice of a fixed tree changes, and no fixed tree tried brought them closer to `cjxl`.

  PATENTS.md records, for each of these tools, the claims that it may meet, and adds one only after they are compared again.
- **Compression and maintainability come before peak speed.** The choices of each encoder are made by trying every candidate and keeping the smallest or the one of least rate-distortion cost, not by detecting what the image holds. The Modular encoder compares each RCT of a fixed set by the exact size of the stream, and each palette and fixed tree by the exact size with every tree, which builds an entropy code for each candidate: on the photograph that takes about 80% of the time of a lossless encode, and those codes and the channels of each RCT tried are about half of what it allocates. The VarDCT encoder tries every partition of each 32 × 32 area into varblocks. Neither offers a setting that trades size for speed, as the effort of `cjxl` does.
- **No handwritten assembly or experimental SIMD.** The encoders are scalar, portable Go, whereas libjxl has SIMD versions of its inner loops. Part of the difference in time is that, and it is not meant to be closed until a stable, portable SIMD API exists in Go, which [#17](https://github.com/manaelproxy/image/issues/17) waits for.

`jpegxl.EncodeAll` was measured against `cjxl` from libjxl 0.13.0 on 5 December 2026 with `BenchmarkJXLEncodeAll`, over the three sequences of `internal/imagetest`, of 80 × 60 to 128 × 96 pixels and four to six frames each. `jpegxl.EncodeAll` is given the canvases of each sequence, each a whole frame of at least 1 ms, and codes each frame after the first over the region that changes. `cjxl` runs on one thread at efforts 7 and 3, and is given two APNG files of each sequence: the file of its frames, cropped to the rectangle that each draws, blended or not and some of no duration, which `cjxl` codes as they are cropped and as layers; and the file of its canvases, which `cjxl` codes whole. Each figure is the total of the encoder over the three sequences divided by that of `cjxl`.

| Relative to `cjxl`                             | Lossless, `-e 7` | Lossless, `-e 3` | Quality 75, `-e 7` | Quality 75, `-e 3` |
| ---------------------------------------------- | ---------------- | ---------------- | ------------------ | ------------------ |
| Size, against the cropped frames               | 1.70             | 1.41             | 1.43               | 1.52               |
| Size, against the whole canvases               | 0.57             | 0.44             | 0.58               | 0.61               |
| Encode time, against the cropped frames        | 35               | 85               | 5.0                | 7.3                |

- **Size** is that of the files. Against the cropped frames, which `cjxl` codes as the source draws them, the files of `jpegxl.EncodeAll` are 1.4 to 1.7 times as large. Of the lossless ones, the RCTs that animations leave out, as [PATENTS.md](../PATENTS.md) explains, account for 1.17 times on the same canvases coded as still images. Against the whole canvases, which `cjxl` codes whole, they are 0.44 to 0.61 times as large, as `jpegxl.EncodeAll` codes only the region of each frame that changes.

  The lossy files are compared at the same quality setting, not at equal SSIM: the mean SSIM of the frames that `jpegxl.DecodeAll` returns against the canvases is 0.934 to 0.963 for `jpegxl.EncodeAll`, depending on the sequence, against 0.932 to 0.991 for `cjxl` at effort 7 and 0.924 to 0.953 at effort 3 on the cropped frames, and the still images above give the sizes at equal SSIM.
- **Encode time** is the median of six runs on an Intel Core Ultra 5 125H, and that of `cjxl` is that of its whole process, as for still images: 1.8 s in all losslessly, against 0.050 s for `cjxl` at effort 7, and 0.33 s at quality 75, against 0.065 s. Against the whole canvases, which take `cjxl` more time, the ratios are 15 and 47 losslessly and 3.8 and 6.7 at quality 75.

`jpegxl.RecompressJPEG` was measured against `cjxl --lossless_jpeg=1` from libjxl 0.13.0, at its default effort, on 4 December 2026, over the 127 JPEG files that `TestJPEGXLRecompressJPEGDjxl` recompresses: those that `image/jpeg` writes of the corpus images at quality 90, those that `djxl` writes of them with libjpeg and with sjpeg at qualities 50 and 95, those that `djxl` reconstructs from the recompressed JPEG files of the conformance suite, and one with an ICC profile, Exif, XMP and other segments. Neither recompresses the two files that `image/jpeg` writes of the greyscale images, which are not counted. Each figure is the size of the JPEG XL files as a share of that of the JPEG files, so the savings are 100% less it.

| JPEG files                                       | Files | `RecompressJPEG` | `cjxl --lossless_jpeg=1` |
| ------------------------------------------------ | ----- | ---------------- | ------------------------ |
| All                                              | 127   | 86.2%            | 84.0%                    |
| `image/jpeg`, quality 90                         | 23    | 86.1%            | 84.7%                    |
| libjpeg, quality 50                              | 25    | 82.6%            | 80.4%                    |
| libjpeg, quality 95                              | 25    | 85.6%            | 82.0%                    |
| sjpeg, quality 50                                | 25    | 82.3%            | 79.8%                    |
| sjpeg, quality 95                                | 25    | 87.7%            | 83.6%                    |
| Recompressed JPEG files of the conformance suite | 3     | 87.2%            | 86.4%                    |

The files are 2.7% larger than those of `cjxl` in all, because the encoder leaves out what `cjxl` chooses from the statistics of the file: the prediction of the chroma from luma in each tile, which `djxl` adds in floating point, so that the samples it decodes differ from those of the JPEG file, and thresholds of the LF image in the context map of the blocks. It also keeps the segments of the reconstruction data and the Exif and XMP uncompressed, which `cjxl` compresses with Brotli, so the file with metadata is 93.4% of its JPEG file, against 81.4% for `cjxl`.

## Ultra HDR

The encoder writes an ICC profile it is given and generates none. That limit is in [Ultra HDR](formats/ultrahdr.md). The comparison below is a measurement, and it is not at equal quality.

Measured on 29 November 2026 with `BenchmarkUltraHDREncode` over the 11 opaque images of the benchmark corpus, single-channel gain maps of a quarter size, against `ultrahdr_app` from libultrahdr 2.0.2 at the same qualities, `-q 75 -Q 85`: the files are 14% smaller, the HDR rendition reconstructed at full weight is 0.073 stops from the one it was generated from in luminance on average, against 0.079, and generation and encoding take 0.96 times as long over the corpus and 1.3 times on the photograph, `ultrahdr_app`'s time including its process.

The encoder and `ultrahdr_app` are not compared at equal quality: `ultrahdr_app` writes the base image of RGBA input with full-resolution chroma, and `image/jpeg` always subsamples it 4:2:0, so on the colourful illustrations the base image is 7 to 8 dB lower in PSNR.

The photograph of 750 × 562 pixels allocates 12 MiB per encode, mostly the linear renditions of 12 bytes per pixel that generation works on.
