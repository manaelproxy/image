# manael.org/x/image

[![Go Reference](https://pkg.go.dev/badge/manael.org/x/image.svg)](https://pkg.go.dev/manael.org/x/image)
[![CI](https://github.com/manaelproxy/image/actions/workflows/ci.yml/badge.svg)](https://github.com/manaelproxy/image/actions/workflows/ci.yml)

Pure Go image codecs for WebP, AVIF, JPEG XL, PNG with its animation and HDR extensions, and Ultra HDR JPEG, written from the format specifications.

> **Status:** the `webp` package decodes and encodes still and animated WebP images, the `png` package decodes and encodes still, animated and HDR PNG images, the `ultrahdr` package decodes and encodes Ultra HDR JPEG images, the `avif` package decodes and encodes still AVIF images, HDR AVIF images among them, and image sequences, and the `jpegxl` package decodes and encodes still and animated JPEG XL images, recompresses JPEG files to JPEG XL losslessly and reconstructs them. Nothing marked "Planned" below is available until a release says so.

## Packages

| Package                       | Format         | Specification                                                                                                                                                                    |
| ----------------------------- | -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `manael.org/x/image/webp`     | WebP           | [RFC 9649](https://www.rfc-editor.org/rfc/rfc9649.html)                                                                                                                          |
| `manael.org/x/image/avif`     | AVIF           | [AV1 Image File Format](https://aomediacodec.github.io/av1-avif/), [AV1 Bitstream](https://aomediacodec.github.io/av1-spec/), [ITU-T H.273](https://www.itu.int/rec/T-REC-H.273) |
| `manael.org/x/image/jpegxl`   | JPEG XL        | [The JPEG XL Image Coding System](https://arxiv.org/abs/2506.05987) and [libjxl](https://github.com/libjxl/libjxl), in place of ISO/IEC 18181; see below                         |
| `manael.org/x/image/png`      | PNG, APNG      | [PNG Specification (Third Edition)](https://www.w3.org/TR/png-3/), [ITU-T H.273](https://www.itu.int/rec/T-REC-H.273), [ITU-R BT.2100](https://www.itu.int/rec/R-REC-BT.2100)    |
| `manael.org/x/image/ultrahdr` | Ultra HDR JPEG | [Ultra HDR Image Format v1.1](https://developer.android.com/media/platform/hdr-image-format), [ITU-T T.81](https://www.itu.int/rec/T-REC-T.81)                                   |

All live in a single module, `manael.org/x/image`, and are versioned together. Code shared between them, or too specific to export, goes under `internal/`.

## Design principles

- **Specification first.** Each codec is developed from its specification. Existing codecs may be consulted to understand behaviour or to cross-check output, but are not translated wholesale; see [CONTRIBUTING.md](CONTRIBUTING.md).

  JPEG XL, which the `jpegxl` package decodes and encodes, is the exception: the licence terms of its specification, ISO/IEC 18181, forbid using it with AI models, so it is written from [an article describing the format](https://arxiv.org/abs/2506.05987) and from [libjxl](https://github.com/libjxl/libjxl), and checked against libjxl and its [conformance suite](https://github.com/libjxl/conformance) rather than against the specification.

  HDR gain maps, which the `ultrahdr` package applies and generates and the `avif` package reads, applies, generates and writes, are an exception for the same reason: ISO's licence terms forbid using ISO 21496-1 with AI models, so they are written from the [Ultra HDR Image Format](https://developer.android.com/media/platform/hdr-image-format) and from [libultrahdr](https://github.com/google/libultrahdr), with how an AVIF file holds them from [libavif](https://github.com/AOMediaCodec/libavif), and checked against libultrahdr and libavif rather than against ISO 21496-1.
- **Portable Go.** Production code builds with `CGO_ENABLED=0` on every platform Go supports: no cgo, WASM runtimes, external executables, handwritten assembly, or experimental SIMD packages. Dependencies are limited to the standard library and maintained `golang.org/x` packages.
- **Untrusted input.** Decoders are written to be fed arbitrary bytes. Malformed input returns an error; it does not panic, loop, or allocate without bound.

## Scope

The module is released as v0.x, so its API may still change between minor versions until v1.0.0. The releases so far cover **still images**, animated WebP, animated PNG, the decoding and encoding of PNG images with HDR colour signalling, and the decoding and encoding of Ultra HDR JPEG; the tables below give what each package supports.

### WebP

| Feature                               | Decode    | Encode           |
| ------------------------------------- | --------- | ---------------- |
| Lossy (`VP8 `)                        | Supported | Supported        |
| Lossless (`VP8L`)                     | Supported | Supported        |
| Alpha (`ALPH` with lossy, VP8L alpha) | Supported | Supported        |
| Extended format header (`VP8X`)       | Supported | Supported        |
| Animation (`ANIM`, `ANMF`)            | Supported | Supported        |
| Metadata (`ICCP`, `EXIF`, `XMP `)     | Returned  | Written as given |

The decoder and the encoder are written from the specifications, for the container and for the VP8 and VP8L bitstreams and the `ALPH` data alike; each frame of an animation is decoded as a still image would be. [`golang.org/x/image/webp`](https://pkg.go.dev/golang.org/x/image/webp) serves only as an independent control in the interoperability tests and benchmarks.

#### Compression

The WebP encoders were measured against `cwebp` from libwebp 1.6.0, the pinned reference, on 29 November 2026, over the 14 images of the benchmark corpus in `internal/imagetest`: one photograph of 750 × 562 pixels and 13 generated images of at most 256 × 192. Each figure is that of `webp.Encode` divided by that of `cwebp`, so 1.10 means 10% larger or slower.

| Relative to `cwebp`                | Lossy | Lossless |
| ---------------------------------- | ----- | -------- |
| Size, geometric mean of the corpus | 0.93  | 1.01     |
| Size, photograph                   | 1.01  | 1.02     |
| Encode time, total of the corpus   | 3.0   | 1.4      |
| Encode time, photograph            | 3.6   | 1.2      |
| Peak memory, photograph            | 1.9   | 0.77     |

- **Size** comes from `BenchmarkWebPSize`, as [CONTRIBUTING.md](CONTRIBUTING.md) describes. Lossy files are compared at equal SSIM, over the range of SSIM that both encoders reach as `Quality` and `-q` run from 5 to 100, against `cwebp` at its default settings; lossless files are compared with `cwebp -lossless -exact`.

  The lossy lead comes mostly from the generated gradients and illustrations, which are up to 21% smaller; on the four photographs, the real one and three generated, the two encoders are within 2.5% of each other. Lossless files range from 33% smaller, for a radial gradient, to 20% larger, for an illustration.

  SSIM is the only measure of quality taken, so the ratio at equal PSNR or by a perceptual metric is not known. `cwebp` makes smaller files at its slower settings: `-lossless -exact -z 9` is a further 4.9% smaller over the corpus, so `webp.Encode` is 6% larger than that, and the lossy `-m 6` was not measured.
- **Encode time** is the median of six runs of `BenchmarkWebPEncode` for `webp.Encode`, and for `cwebp` the encoding time that `cwebp -v` reports to the millisecond, which leaves out starting the process and reading the PNG. Lossy figures are at quality 75; over the corpus, quality 50 takes 3.0 times as long and quality 90 3.4 times. Both encoders run on a single core of an Intel Core Ultra 5 125H, `cwebp` without `-mt`. Losslessly, the small generated images take several times as long as with `cwebp`, because the search for transforms, a palette and prefix code tiles costs about the same whatever the image holds.
- **Peak memory** is the peak resident set size of a process that reads the PNG and encodes it once, measured outside the benchmarks: 8.6 MiB against 4.6 MiB lossy, and 20.8 MiB against 27.0 MiB lossless. For the smaller images both processes stay within a few MiB of an empty one, which this measure cannot separate from the encoding. `BenchmarkWebPEncode` reports the bytes allocated per encode instead, 3.1 MiB lossy and 31 MiB lossless for the photograph, which is the figure a change to an encoder reports.

The gap that remains, and the time the encoders take, follow from choices the project makes on purpose:

- **Encoder-side methods claimed by patents in force are left out.** The WebM bitstream licence covers only what the specifications require, so the encoders keep clear of the claimed ways of making the choices the specifications leave to an encoder, as [PATENTS.md](PATENTS.md) records with the claims.

  The VP8L encoder finds its backward references in a single greedy pass, compared by match length, and never selects them again from a model of the references it found or by a cost of their distance (US 8,175,403 and US 8,160,372, expected to expire in 2031 and 2030).

  The VP8L encoder chooses each predictor block's mode without weighing the modes of the blocks around it, fits the color transform without an estimate of entropy, and gives prefix code groups to fixed tiles rather than to clusters of blocks with similar statistics (the family of US 8,615,138, expected to expire in 2031 in the US and 2032 in China).
- **The VP8 encoder uses one quantizer and one loop filter level for the whole frame.** `cwebp` divides a frame into four segments by default, each with its own quantizer and filter level, as `cwebp -v` reports. Segmentation and per-macroblock loop filter adjustment are the features that US 9,924,161 and US 8,897,591 are named after, so adding either first repeats the check of PATENTS.md against their claims. Rate control, which would aim at a file size, is not implemented either.
- **Maintainability and compression ratio come before peak speed.** Each choice is a plain search whose cost the code states: every macroblock is coded with each 16 × 16 luma mode and with `B_PRED`, and with each chroma mode, and keeps the cheapest; each block's levels are chosen on its own, with the specification's default probabilities, rather than by a trellis over the token contexts; the VP8L transforms and block sizes are chosen by an estimate of entropy, and the prefix code tiles by the exact size of the result. The search costs time, lossy encoding taking about three times as long as with `cwebp`, and `Options` offers no setting that trades size for speed.
- **No handwritten assembly or experimental SIMD.** The encoders are portable Go, as the [design principles](#design-principles) require, whereas libwebp has SSE2, SSE4.1 and NEON versions of its inner loops. Part of the difference in time is that, and it is not meant to be closed.

The encoders also run in one goroutine, as `cwebp` runs on one thread without `-mt`. That is not a choice: the design principles allow goroutines, and the AV1 encoder searches in several, but the WebP encoders have not been made to.

### AVIF

The decoder is an AV1 Professional profile decoder, which decodes the streams of the Main and High profiles as well, because the AOMedia Patent License covers only a decoder that conforms to every non-optional part of the AV1 specification; see [PATENTS.md](PATENTS.md). The package exposes `Decode`, `DecodeConfig`, `DecodeFrameConfig`, `DecodeAll`, `DecodeAllConfig`, `DecodeHDR`, `DecodeHDRConfig` and `DecodeGainMap` on that basis, and registers `"avif"` with `image.RegisterFormat`.

The decoder is judged conformant on the AV1 Main, High and Professional profile streams of the [Argon conformance suite](https://aomedia.org/av1-video-decoder-verification-tool/), version 2.1.1: it decodes all 3015 streams of its `core`, `core_special`, `not_annexb`, `not_annexb_special` and `stress` sets of each profile, `profile0_*` to `profile2_*`, and of its `profile_switching` set to the reference MD5 of each. It does not implement large scale tile decoding, which the specification makes optional, so the suite's `large_scale_tile` sets are not run; PATENTS.md records this evidence and the sets left out.

| Feature                                                  | Decode                                    | Encode                                                     |
| -------------------------------------------------------- | ----------------------------------------- | ---------------------------------------------------------- |
| AV1 Main profile: 8-bit and 10-bit, 4:2:0 and monochrome | Supported                                 | Supported: 10-bit for 16-bit image types, 8-bit for others |
| AV1 High profile: 8-bit and 10-bit 4:4:4                 | Supported                                 | Not in scope                                               |
| AV1 Professional profile: 12-bit, and 4:2:2              | Supported                                 | Not in scope                                               |
| Film grain synthesis                                     | Supported                                 | Not in scope                                               |
| Alpha auxiliary image                                    | Straight or premultiplied                 | Supported, lossless                                        |
| Colour description (`colr` of type `nclx`)               | BT.709, BT.601, BT.2020, identity (4:4:4) | sRGB or ICC profile, BT.601, full range                    |
| HDR transfer functions (PQ, HLG)                         | Supported, `DecodeHDR`                    | Supported, `EncodeHDR`: 10-bit, BT.2020 or BT.601 matrix   |
| HDR metadata (`mdcv`, `clli`)                            | Returned, `DecodeHDR`                     | Written as given, `EncodeHDR`                              |
| Linear light from sRGB, PQ or HLG                        | Supported, `Linear`                       | —                                                          |
| Grid (`grid`) derived images                             | Supported                                 | Not in scope                                               |
| Transformative properties (`clap`, `irot`, `imir`)       | Supported                                 | Not written                                                |
| Gain maps (`tmap`)                                       | Supported, `DecodeGainMap`                | Supported, `EncodeGainMap`: 8-bit, 4:2:0 or monochrome     |
| Image sequences (`avis`)                                 | Supported, `DecodeAll`                    | Key frames only, `EncodeAll`                               |
| Metadata (ICC, Exif, XMP)                                | Returned                                  | Written as given                                           |

`avif.Decode` reads the container with `internal/heif`, decodes the AV1 frames of the primary item and its alpha image with the decoder in `internal/av1`, and converts their samples with `internal/ycbcr` to the image types described under [Image types](#image-types), all three written from the specifications. The image of an item is the first frame of its AV1 data, the shown key frame that AVIF Section 2.1 and AV1-ISOBMFF Section 2.4 require it to start with, with film grain added if the frame applies it.

`avif.Decode` and `avif.DecodeConfig` return an `UnsupportedError` for what is outside that scope, rather than an image they would misread or misplace: image sequences, which `avif.DecodeAll` decodes, derived images other than grids, grids whose tiles differ in their colour configuration or, with subsampled chroma, are of an odd size in a direction in which one tile follows another, a grid with an alpha image only on its tiles, layered images, the colour descriptions listed under [Image types](#image-types), a `clap` property whose size or edges are not whole pixels, and an alpha image with transformative properties other than those of its colour image. A file that breaks a requirement of AVIF that the image depends on returns a `FormatError`: an `av1C` property that does not match the sequence header (Section 2.2.1), an `ispe` property other than the size of the frame (Section 2.2.2), a clean aperture that does not lie inside the image, or one whose origin is not the top left of the image when the file does not include the un-cropped image as another image item that is not hidden (Section 2.2.3), or an alpha image in the limited range (Section 4.1).

`avif.Decode` reads a grid derived image (`grid`, HEIF Section 6.6.2.3), which AVIF Section 4.2.1 allows as the primary item, as the image of its tiles: AV1 image items of one size and `av1C` configuration, laid out row by row from the top left without gap or overlap, with the last column and row cropped to the output size of the grid. The alpha image of a grid is a grid of the same output size or one AV1 image item. The tiles are decoded one at a time and copied into the image, so that besides the image `avif.Decode` holds what decoding one tile allocates, and `avif.DecodeFrameConfig` reports the size of the tiles together, before they are cropped, for a caller's budget, or in a direction in which the tiles of an alpha grid are together larger, theirs. A grid may be up to 65536 pixels on a side, the limit of the image types. Tiles smaller than 64 pixels, and grids of 4:2:0 images of an odd output size, which MIAF forbids and `libavif` rejects, are decoded, since the image is well defined. Transformative properties on the tiles that are those of the grid, as `avifenc` writes them although AVIF Section 7 forbids them on the inputs of a derived image, are ignored, and others return an `UnsupportedError`.

`avif.Decode` applies the transformative properties `clap`, `irot` and `imir` of the primary item in their order of association, as HEIF defines them: a clean aperture crops the image, `irot` rotates it anticlockwise by multiples of 90 degrees, and `imir` exchanges its top and bottom for axis 0 and its left and right for axis 1. The alpha image is transformed with the colour image, whether it carries the same properties, as `avifenc` writes them, or none. `avif.DecodeConfig` reports the size after them, `avif.DecodeFrameConfig` the size of the frame before them, and the image keeps the type that [Image types](#image-types) describes, with the exception given there for 4:2:0 chroma.

`avif.Decode` returns exactly the image that `ycbcr.ToImage` converts the planes that `avifdec` decodes to, for the files that `avifenc` writes from the corpus at 8 and 10 bits, in 4:2:0 and monochrome, with each matrix, range and alpha, with film grain and with tiles, as grids, also cropped to a smaller output size, and with `--crop`, `--irot` and `--imir`, transformed as `avifdec` transforms the PNG files it writes, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

`avif.DecodeAll` decodes an image sequence (AVIF Section 3) from its colour track, the first track of the handler type `pict` with AV1 samples, and the auxiliary track of the alpha type that refers to it (Section 4.1). Each sample is a temporal unit (AV1-ISOBMFF Section 2.4), decoded with the reference frames that the samples before it leave, and its one frame is returned as `avif.Decode` would return a still image of its samples, with the duration of the sample; the loop count comes from the edit list of the colour track, as `avifenc` writes it. It returns an `UnsupportedError` for a sequence it would otherwise misread, such as one of more than 65536 samples, with a `clap`, `irot` or `imir` box in the sample entry or a track matrix other than the identity, which no reference encoder writes, with a frame of another size than the sample entry, or with an alpha track whose samples differ from the colour track's in number or in duration, or whose edit list does; an edit list must present the whole media from its start at the normal rate, once or repeated. A track that breaks what AV1-ISOBMFF requires, such as a first sample that is not a sync sample, a sync sample without a sequence header and a shown key frame, a sequence header that changes, or a sample that shows no frame, returns a `FormatError`.

`avif.DecodeHDR` reads a still image of any transfer characteristics, the PQ and HLG of HDR among them, which `avif.Decode` rejects, and returns its pixels with the colour description and HDR metadata that describe them, as [HDR AVIF](#hdr-avif) describes. The `mdcv` and `clli` properties of the primary item are read and checked whatever function reads the file: each must be a box of the size of its fields, 24 and 4 bytes, as AVIF Section 9.1.2 gives them no version, and an item may have at most one of each, or the file returns a `FormatError`; an essential one is understood, and those of an alpha image are ignored, as its colour information is.

`avif.DecodeGainMap` reads the gain map of a still file whose primary image is SDR: a tone map derived image item (`tmap`, AVIF Section 4.2.2) whose inputs are the primary item and a hidden image item, the gain map, and whose item data is the gain map metadata, as [AVIF gain maps](#avif-gain-maps) describes. AVIF leaves the syntax of the item, and of the `altr` entity group that makes it the preferred alternative to the primary item, to HEIF, whose text on them is not used here, so the file is read as libavif v1.4.2 reads and writes it: the `ftyp` box lists the `tmap` brand, the first `altr` group that lists the primary item lists the `tmap` item before it, and the first `tmap` item whose first input is the primary item is used, whose second input, an AV1 image item or a grid of them, is the gain map. The `tmap` item has the `ispe` of the primary item and no transformative property, and the gain map carries those of the primary item, which it is transformed with. `avif.Decode` and the other functions ignore the item, and show the base image, as a decoder that does not know it does.

`avif.DecodeGainMap` returns the base image, the gain map and its metadata that `avifgainmaputil` from libavif 1.4.2 extracts and prints, and `GainMapImage.HDR` the rendition that `avifgainmaputil tonemap` makes, within tolerances that `internal/interop` derives, for the files that `avifgainmaputil combine` writes from the corpus with 4:2:0, monochrome and 4:4:4 gain maps, at their full size and downscaled, at 8, 10 and 12 bits, as grids and in the colour space of a BT.2100 alternate rendition, and that `avifgainmaputil convert` writes from an Ultra HDR JPEG file, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

`avif.EncodeGainMap` writes such a file as libavif v1.4.2 writes it, with an SDR base image as the primary image and the gain map as a hidden image item, as [AVIF gain maps](#avif-gain-maps) describes. `avifdec` decodes its primary image to exactly the samples that `avif.Decode` returns, and `avifgainmaputil` extracts, prints and applies its gain map and metadata as `avif.DecodeGainMap` and `GainMapImage.HDR` return and apply them, for the files that `EncodeGainMap` writes from the gain maps that `avif.GenerateGainMap` makes from the corpus and from Ultra HDR JPEG files, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

`avif.DecodeAll` returns the frames, durations and loop count that `avifdec` decodes and reports for the files that `avifenc` writes from the sequences of the corpus, at 8 and 10 bits, in 4:2:0 and monochrome, with alpha, premultiplied or not, with several key frames, and with finite and infinite repetition, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

`avif.Encode` converts the image to Y′CbCr with 4:2:0 chroma subsampling, by the BT.601 matrix in the full range, with the colour handling of `internal/ycbcr`, or to a monochrome frame when its colour model is greyscale; codes it as an AV1 intra frame with the encoder in `internal/av1`; and writes the container with `internal/heif`, all three written from the specifications.

The bit depth follows the type of the image, as `image/png` writes 16-bit images at 16 bits: `*image.Gray16`, `*image.NRGBA64` and `*image.RGBA64` are coded at 10 bits, each sample rounded once from their 16-bit values, so that `avif.Decode` returns them as `*image.Gray16` and `*image.NRGBA64` with their precision beyond 8 bits, and every other type at 8 bits. There is no option to choose it. A 10-bit image is still SDR: the file describes its colour as it describes that of an 8-bit one.

The colour values of an `image.Image` are taken to be sRGB, which the file says with the BT.709 colour primaries, the sRGB transfer characteristics and the BT.601 matrix in the full range (1, 13 and 6 in ITU-T H.273), in both the sequence header and a `colr` property, so that an `*image.YCbCr` with 4:2:0 subsampling is coded as it is.

With an ICC profile in `avif.Options`, the colour values are taken to be in the profile's colour space instead, and the file says so with unspecified colour primaries and transfer characteristics (2 and 2) beside the same matrix and range, in both places, as `avifenc` writes a file with a profile, so that it does not claim sRGB for, say, Display P3. The profile is written in a `colr` property of type `prof` of the colour image, beside its `nclx` property, which gives the matrix and range that the profile does not; the alpha image gets neither, as AVIF Section 4.1 says its `colr` property should be omitted.

An image that is not opaque gets an alpha auxiliary image, a monochrome frame of the bit depth of the colour image coded losslessly at every quality, so that its alpha is kept exactly, rounded to 8 or 10 bits.

`avifdec` reads every file that `avif.Encode` writes, as [CONTRIBUTING.md](CONTRIBUTING.md) describes. The frame is coded at the maximum parameters level of AV1, so the file declares no AVIF profile brand, such as the `MA1B` of the Baseline profile, which requires level 5.1 or lower.

`avif.EncodeAll` writes an image sequence (AVIF Section 3) of the `avis` and `avio` brands: a colour track and, when a frame is not opaque, an alpha track (Section 4.1), whose samples are the frames coded as `avif.Encode` codes an image, each an AV1 key frame behind a sequence header of the full syntax, and each a sync sample that holds that header (AV1-ISOBMFF Section 2.4). No frame is predicted from another, so a sequence takes about as many bytes as its frames do as still images; inter frames wait for the encoder methods they need, such as motion search, to be checked against [PATENTS.md](PATENTS.md).

Every sample of a track has the same sequence header, as AVIF Section 3 requires, so the frames are of the size of the first, up to 65535 × 65535, the largest that the sample entry holds, and share one colour form and bit depth: monochrome only when every frame is greyscale, the grey frames of a colour sequence getting neutral chroma, and 10 bits when any frame is an `*image.Gray16`, `*image.NRGBA64` or `*image.RGBA64`, so that none loses its precision. An opaque frame of a sequence with alpha gets an opaque alpha frame. The first frame is also written as the primary image item, with its alpha image, sharing their data with the first samples, as Section 6.3 expects of a sequence file.

Durations are written in a timescale of 1000, rounded to the nearest millisecond as `webp.EncodeAll` rounds them, and a duration that rounds to 0 returns a `FormatError`, as `avifenc` rejects a duration of 0. The loop count is written in the edit list of each track, which `avif.DecodeAll` and `avifdec` read back: a loop count of 1 as an edit played once, 0 as one repeated for a track of indefinite duration, and n as one repeated for n times its length. `avifdec` decodes every file that `avif.EncodeAll` writes from the sequences of the corpus, at 8 and 10 bits and monochrome, to the frames, durations and loop count that `avif.DecodeAll` returns, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

#### Compression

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

- **Size** comes from `BenchmarkAVIFSize`, as [CONTRIBUTING.md](CONTRIBUTING.md) describes: the files are compared at equal SSIM, over the range of SSIM that both encoders reach as `Quality` and `-q` run from 5 to 100.

  On the four photographs, the real one and three generated, the encoder is 2% to 6% smaller; the two illustrations are 11% and 22% larger, and the gradients range from 14% smaller to 18% larger.

  The images with alpha are left out, since `av1.Encode` codes a single frame and the alpha image that `avif.Encode` adds is lossless. SSIM is the only measure of quality taken, and it is computed on luma, so the ratio at equal PSNR, or with the chroma weighed, is not known; neither is the ratio against `avifenc`'s slower speeds.
- **Encode time** is the median of six runs of `BenchmarkAVIFEncode` at quality 75 on an Intel Core Ultra 5 125H, which has 14 cores and 18 threads: once with both encoders on one thread, `GOMAXPROCS=1` and `avifenc -j 1`, and once with both on all 18, `av1.Encode` searching in up to 18 goroutines and `avifenc` with `-j 18`. The time of `avifenc` is that of its whole process, including starting it and reading the PNG, so the ratios understate the difference, most for the small generated images. Over the corpus, quality 50 takes 5.5 times as long as `avifenc` on one thread and 4.4 times on 18, and quality 90 4.0 and 3.8 times.

  The encoder searches the rows of 64 × 64 superblocks in a wavefront, each row two superblocks behind the one above, so it runs in no more goroutines than the image has rows of superblocks, or half as many as it has columns: on 18 threads it encodes the photograph, in six, 2.8 times as fast as on one, and the generated images of 256 × 192, in two, 1.4 times as fast, while the gradients take one, as on one thread. `avifenc` encodes the photograph 2.5 times as fast on 18 threads as on one.

  The encoder allocates 4.9 MiB per encode of the photograph on one thread and 15 MiB on 18, about 2 MiB for each goroutine more; the allocations of `avifenc`, a separate process, are not measured.

Where the encoder falls behind, and the time it takes, follow from choices the project makes on purpose:

- **The in-loop filters and the optional coding tools are off.** At its default speed `avifenc` applies the deblocking filter and CDEF, which remove the blocking and ringing at the edges that the illustrations are full of, may choose each block's transform size, and enables filter intra, the intra edge filter and the screen content tools, palette among them, as its frame headers show. The encoder uses none of them, nor chroma from luma, the extended partitions or 4 × 4 blocks. Using one is a choice that the specification leaves to the encoder, and how an encoder makes such choices is outside what the AOMedia licence covers, so adding one first records its check in [PATENTS.md](PATENTS.md), as the choices made so far are recorded.
- **The rate-distortion search has fixed bounds.** Each choice is the one that costs least by the squared error plus a multiple of the bits, among a fixed number of candidates: the four partitions of every block from 64 × 64 down to 16 × 16 and three of an 8 × 8 block, the two luma modes and the one chroma mode whose predictions cost least, the angle deltas of one directional mode, and every transform type for the chosen mode only. The work per pixel therefore does not depend on the image, and the documentation of `rdChooser` in `internal/av1` states what each bound saves and costs. The search takes most of the time, and `Options` offers no setting that trades size for speed.
- **No handwritten assembly or experimental SIMD.** The encoder is portable Go, whereas libaom has SIMD versions of its inner loops. Part of the difference in time is that, and it is not meant to be closed.

### JPEG XL

The decoder and the encoder are written from [the article by the authors of the format](https://arxiv.org/abs/2506.05987) and from libjxl, as the [design principles](#design-principles) explain, and checked against `cjxl`, `djxl` and `jxlinfo` from libjxl 0.13.0 and the files of its conformance suite, as [CONTRIBUTING.md](CONTRIBUTING.md) describes; conformance to ISO/IEC 18181 is not claimed. The package exposes `Decode`, `DecodeConfig`, `DecodeAll`, `DecodeAllConfig`, `DecodeHDR`, `DecodeHDRConfig`, `Encode`, `EncodeAll`, `RecompressJPEG` and `ReconstructJPEG`, and registers `"jxl"` with `image.RegisterFormat`.

The Exif and XMP that a file holds in Brotli-compressed `brob` boxes, as `cjxl` writes them by default, are decompressed by `internal/brotli`, a Brotli decoder written from [RFC 7932](https://www.rfc-editor.org/rfc/rfc7932.html), since neither the standard library nor `golang.org/x` has one. It is checked against the boxes that `cjxl` compresses at each Brotli effort, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

| Feature                                                          | Decode                    | Encode                                 |
| ---------------------------------------------------------------- | ------------------------- | -------------------------------------- |
| Lossless Modular, greyscale and RGB, integers of 1 to 16 bits    | Supported                 | 8 and 16 bits                          |
| Lossy VarDCT in XYB, with restoration filters and LF frames      | Supported                 | Supported, with restricted tools       |
| Lossy Modular, progressive passes                                | Supported                 | Not written                            |
| Alpha                                                            | Straight or premultiplied | Supported, lossless                    |
| Container (`jxlc`, `jxlp`, `jxll`), levels 5 and 10              | Supported                 | Supported                              |
| Orientation of the image header                                  | Applied                   | Not written                            |
| Colour encoding                                                  | Enumerated or ICC profile | sRGB, or ICC profile when lossless     |
| Metadata (ICC profile, `Exif` and `xml ` boxes)                  | Returned, from `brob` too | Written as given, not compressed       |
| Layers, reference frames, crops and blend modes                  | Composited                | Crops of animation frames that replace |
| Animation: frames, durations, loop count                         | `DecodeAll`, coalesced    | `EncodeAll`, cropped to what changes   |
| Patches, splines, noise                                          | Later                     | Later                                  |
| YCbCr and chroma subsampling, VarDCT and Modular frames          | Supported                 | `RecompressJPEG` only                  |
| Upsampled colour channels                                        | Later                     | Not in scope                           |
| Floating-point samples, more than 16 bits                        | Supported, `DecodeHDR`    | Later                                  |
| PQ and HLG transfer functions                                    | Supported, `DecodeHDR`    | Later                                  |
| Spot colour and black (CMYK) channels                            | Later                     | Not in scope                           |
| Lossless JPEG recompression (`jbrd`)                             | Pixels, `ReconstructJPEG` | Supported, `RecompressJPEG`            |

`jpegxl.Decode` reads the container with `internal/jxlcontainer` and decodes the codestream with `internal/jxl`: a still image of one frame, Modular or VarDCT, or of several frames that it composites into one image as `djxl` does by default, besides a preview frame and the LF frames that code LF images, which it decodes to the samples that `djxl` decodes, within the rounding of float32 where libjxl computes in floating point. It returns the image turned by the orientation of the image header, as libjxl's decoder turns it by default, and `jpegxl.DecodeConfig` reports the size after it. The image types are those described under [Image types](#image-types).

The frames of a still image are layers that are blended onto each other, or reference frames that are kept and not displayed. Each channel of a frame, the colour and every extra channel, is blended by its own mode, replacing, adding, alpha blending, adding weighted by alpha or multiplying, clamped or not, onto what one of four reference slots holds. A frame may be cropped, larger than the image or at negative offsets, and is kept in its slot before or after its colour transform, as its header says. `jpegxl.Decode` composites them as libjxl's decoder does, and matches `djxl` and the reference images on the layered files of the conformance suite.

A frame of an image that is not XYB encoded may code its colour as the YCbCr of JPEG, with Cb and Cr subsampled by 2 across, down or both, as `jpegxl.RecompressJPEG` writes a JPEG file in a VarDCT frame. `jpegxl.Decode` upsamples the chroma and converts it to RGB as JFIF does, in a VarDCT frame and in a Modular frame alike, and matches `djxl` on both.

An animation is decoded by `jpegxl.DecodeAll` alone, frame by frame as `djxl` decodes it by default, with coalescing: each displayed frame that has a duration or is the last is returned as the image once it and the frames of no duration before it, its layers, are composited as those of a still image are. `jpegxl.Decode` and `jpegxl.DecodeConfig` return an `UnsupportedError` for an animation, as they do for animated WebP and AVIF image sequences. `jpegxl.DecodeAll` matches `djxl` and the reference images frame by frame on the animations of the conformance suite, and `djxl` and `jxlinfo` on those that `cjxl` writes of APNG files, losslessly and lossily; [Animation](#animation) describes the frames it returns.

`jpegxl.Decode`, `jpegxl.DecodeConfig` and `jpegxl.DecodeAllConfig` return an `UnsupportedError` for what is outside that scope rather than an image they would misread: more than 65536 frames; patches, splines and noise; colour channels that the frame upsamples, floating-point samples and integers of more than 16 bits and the PQ and HLG transfer functions, which `jpegxl.DecodeHDR` returns, spot colour and black channels, colour spaces other than RGB and greyscale, an XYB image of an ICC profile or of a colour encoding that libjxl converts to only with a colour management system, more than one LF frame of a level before the frame that uses it, which `cjxl` does not write, and `jxlp` boxes out of order. Extra channels other than the first alpha channel are not returned.

`jpegxl.Encode` writes one frame. By default it is a lossy VarDCT frame in XYB, at `Options.Quality`, coded with the restricted set of tools that the package documentation lists and [PATENTS.md](PATENTS.md) explains: no adaptive quantisation, AFV, restoration filter or patches. With `Options.Lossless` it is a lossless Modular frame, from which `jpegxl.Decode` returns the samples exactly, the colour of transparent pixels included. The colour values are taken to be sRGB, or to be in the colour space of the ICC profile that `Options` gives, which only a lossless frame can carry, since the package has no colour management system to convert the colour to XYB; an image is coded in greyscale when every pixel is grey, or with a profile when its colour model is greyscale, and in 8 or 16 bits per sample. The file is the naked codestream, or a container when it holds Exif or XMP or needs level 10, which a Modular channel of more than 12 bits does.

`jpegxl.EncodeAll` writes an animation as one frame for each frame given, coded by the encoders of `jpegxl.Encode`, lossy by default and lossless with `Options.Lossless`. The animation header has 1000 ticks per second, so that each duration is written rounded to the millisecond, and the loop count given. The frames share the colour form of the image header, which they choose together as one image chooses it for `jpegxl.Encode`.

Each frame given is an image of the whole animation, and `jpegxl.EncodeAll` writes the first over the whole image and each frame after it over the bounding rectangle of the pixels whose colour or alpha differs from the frame before it, or over the pixel at the top left when none does. The frame replaces that region of the canvas that the frame before leaves, which is kept for it in a reference slot, as `cjxl` keeps it for the cropped frames of GIF and APNG files. The rule is fixed, for the reason [PATENTS.md](PATENTS.md) gives: no region is chosen by the size that it codes to or by how many pixels change, and no frame is coded whole in its place. A lossless animation decodes to the samples given, and the pixels of a lossy frame outside its region keep the reconstruction of the frames before it.

A lossless frame of an animation is coded without the reversible colour transforms (RCT) that `jpegxl.Encode` tries for each group, for the reason that [PATENTS.md](PATENTS.md) gives, which makes it about 1.2 times as large.

`jpegxl.RecompressJPEG` writes a JPEG file as a JPEG XL file from which `djxl` writes the JPEG file again byte for byte, without decoding its pixels: the quantised DCT coefficients are coded as one VarDCT frame in the colour space and the chroma subsampling of the JPEG file, without XYB, and the rest of the file in a `jbrd` box of reconstruction data, laid out as `cjxl --lossless_jpeg=1` lays them out. The ICC profile of the JPEG file is the colour encoding of the image, and its first Exif and XMP go in `Exif` and `xml ` boxes, which `jpegxl.DecodeAll` returns. `jpegxl.Decode` decodes the file as it decodes any VarDCT frame. It returns an `UnsupportedError` for a JPEG file that JPEG XL cannot hold or that `cjxl` rejects, such as one of four components or of 12-bit samples, or a file that `image/jpeg` writes of a greyscale image, which holds a quantisation table that no component uses; the package documentation lists them.

`jpegxl.ReconstructJPEG` writes the JPEG file again, byte for byte as `djxl` writes it, from a file that `jpegxl.RecompressJPEG` or `cjxl --lossless_jpeg=1` wrote, without decoding its pixels: it completes the reconstruction data of the `jbrd` box with the quantised DCT coefficients of the VarDCT frame, taking back the prediction of the chroma from luma that `cjxl` makes, and with the ICC profile of the codestream and the Exif and XMP of the file's boxes, decompressed from `brob` boxes as `cjxl` writes them by default. It returns an `UnsupportedError` for a file without a `jbrd` box, or with one after the start of the first frame, which libjxl's decoder does not use, and a `FormatError` for reconstruction data that libjxl's reader rejects and for a codestream or metadata that cannot complete the JPEG file they describe; the package documentation lists them.

`djxl` decodes every file that `jpegxl.Encode` writes from the corpus to the samples that it encodes, for a lossless file, and to those that `jpegxl.Decode` returns, for a lossy one, as [CONTRIBUTING.md](CONTRIBUTING.md) describes, and writes the JPEG file again from every file that `jpegxl.RecompressJPEG` writes of the JPEG files that the tests recompress. It decodes every file that `jpegxl.EncodeAll` writes of the sequences of the tests, and of frames that change nothing, one pixel or only alpha, composited to whole frames, to the frames that `jpegxl.DecodeAll` returns, and `jxlinfo` reports the durations and the loop count written. `jpegxl.ReconstructJPEG` writes the same JPEG files as `djxl` from those files, from the files that `cjxl --lossless_jpeg=1` writes of them and from the recompressed JPEG files of the conformance suite. How the encoders compare with `cjxl` in size, speed and memory is described below.

#### Compression

`jpegxl.Encode` codes losslessly with `jxl.EncodeImage`, as one Modular frame, and lossily with `jxl.EncodeLossyImage`, as one VarDCT frame in XYB with any alpha coded losslessly. The encoders were measured against `cjxl` from libjxl 0.13.0, the pinned reference, on 3 December 2026, over the 14 images of the benchmark corpus in `internal/imagetest`: one photograph of 750 × 562 pixels and 13 generated images of at most 256 × 192. `cjxl` runs at its default effort, 7, and at effort 3, on one thread (`--num_threads=0`), as the encoders, which use one goroutine, run. Each figure is that of the encoder divided by that of `cjxl`, so 1.10 means 10% larger or slower.

| Relative to `cjxl`                             | Lossless, `-e 7` | Lossless, `-e 3` | Lossy, `-e 7` | Lossy, `-e 3` |
| ---------------------------------------------- | ---------------- | ---------------- | ------------- | ------------- |
| Size, geometric mean of the corpus             | 0.88             | 0.56             | 1.15          | 0.83          |
| Size, geometric mean without the gradients     | 1.09             | 0.87             | 1.18          | 0.90          |
| Size, photograph                               | 1.05             | 0.98             | 1.15          | 1.07          |
| Encode time, total of the corpus               | 11               | 46               | 2.0           | 6.1           |
| Encode time, photograph                        | 8.6              | 54               | 2.1           | 10            |
| Peak memory, photograph                        | 4.7              | 5.4              | 1.8           | 2.5           |

- **Size** comes from `BenchmarkJXLSize`, as [CONTRIBUTING.md](CONTRIBUTING.md) describes. Lossless files are compared with `cjxl -d 0` given the same samples. Lossy files are compared at equal SSIM, over the range of SSIM that both encoders reach as `Quality` and `-q` run from 5 to 100.

  The four gradients move the mean over the corpus more than the other images do, so the table also gives it without them. Losslessly, the encoder codes them in 0.34 to 1.06 times the size of `cjxl` at effort 7 and 0.04 to 0.55 times at effort 3. Lossily, they range from 0.38 to 3.1 times the size at effort 7 and from 0.36 to 0.90 times at effort 3.

  Losslessly, the photographs and the images with graded alpha are 0.87 to 1.06 times the size of `cjxl` at effort 7, and the two illustrations and the image with binary alpha 1.24 to 1.37 times. At effort 3, all of them are 0.41 to 1.02 times.

  Lossily, the photographs are 1.15 to 1.25 times the size of `cjxl` at effort 7, the illustrations 1.02 and 1.09 times, and the images with alpha 1.06 to 1.57 times. At effort 3, the same images are 0.69 to 1.07 times.

  SSIM is the only measure of quality taken, and it is computed on luma, so the ratio at equal PSNR, with the chroma weighed, or by a perceptual metric such as the Butteraugli distance that `cjxl` aims at, is not known.
- **Encode time** is the median of six runs of `BenchmarkJXLEncode` on an Intel Core Ultra 5 125H. Lossy figures are at quality 75; over the corpus, quality 50 takes 1.9 times as long as `cjxl` at effort 7 and 6.2 times as at effort 3, and quality 90 2.4 and 6.9 times. The time of `cjxl` is that of its whole process, including starting it and reading a PAM file, so the ratios understate the difference, most for the small generated images.
- **Peak memory** is the peak resident set size of a process that reads the PNG file of the photograph and encodes it once, measured outside the benchmarks: 131 MiB losslessly, against 28 MiB for `cjxl` at effort 7 and 24 MiB at effort 3, and 60 MiB at quality 75, against 33 MiB and 24 MiB. A process that only reads the PNG file peaks at 5 MiB. `BenchmarkJXLEncode` reports the bytes allocated per encode instead, 534 MiB losslessly and 89 MiB at quality 75 for the photograph, which is the figure a change to an encoder reports.

Where the encoders fall behind, and the time and memory they take, follow from choices the project makes on purpose:

- **Coding tools that [PATENTS.md](PATENTS.md) leaves out.** The lossy encoder writes no AFV varblocks and no transforms smaller than 8 × 8 or larger than 32 × 32, gives every varblock of a frame the same quantisation instead of an adaptive quantisation field, codes no patches, and asks for neither of the restoration filters, the edge-preserving filter and the Gabor-like transform.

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

- **Size** is that of the files. Against the cropped frames, which `cjxl` codes as the source draws them, the files of `jpegxl.EncodeAll` are 1.4 to 1.7 times as large. Of the lossless ones, the RCTs that animations leave out, as [PATENTS.md](PATENTS.md) explains, account for 1.17 times on the same canvases coded as still images. Against the whole canvases, which `cjxl` codes whole, they are 0.44 to 0.61 times as large, as `jpegxl.EncodeAll` codes only the region of each frame that changes.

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

### PNG

| Feature                                                                              | Decode                                                      | Encode                                                         |
| ------------------------------------------------------------------------------------ | ----------------------------------------------------------- | -------------------------------------------------------------- |
| Every colour type and bit depth, with `PLTE`, `tRNS` and Adam7 interlacing, alpha    | Supported, as `image/png` decodes them                      | Those `image/png` writes, without interlacing                  |
| Animation (`acTL`, `fcTL`, `fdAT`), default image in or out of it                    | Supported                                                   | Supported                                                      |
| Blending (`SOURCE`, `OVER`) and disposal (`NONE`, `BACKGROUND`, `PREVIOUS`)          | Supported                                                   | Supported, as each frame gives them                            |
| `cICP`, `mDCV` and `cLLI` (Section 11.3.2)                                           | Read and checked, kept as coded                             | Checked and written as given                                   |
| `iCCP`, `sRGB`, `gAMA` and `cHRM`                                                    | Read and checked, kept as coded; the profile is not applied | Checked and written as given; the profile is not read          |
| Linear light from sRGB, PQ or HLG, BT.709, Display P3 or BT.2100 primaries           | Supported, full range                                       | Encoded as PQ or HLG with its `cICP`                           |
| Linear light from an ICC profile, `gAMA` and `cHRM`, narrow range, other code points | Unsupported                                                 | —                                                              |
| HDR animation (`cICP`, `mDCV` and `cLLI` for every frame)                            | Supported; each canvas converts with `HDRImage.Linear`      | Supported; frames encoded by `LinearImage.PQ` or `HLG`         |
| Metadata (`eXIf`, `iTXt` with XMP)                                                   | Returned                                                    | Written as given                                               |
| Other text chunks                                                                    | Skipped                                                     | Not written                                                    |

`Decode`, `DecodeConfig` and `Encode` are those of `image/png`, and the rest of the table is what `DecodeAll`, `DecodeHDR`, `EncodeAll` and `EncodeHDR` add, as [PNG](#png-1) describes.

The decoder reads and checks the chunks itself, from the specification, with one scanner for animations and still images, and decodes the default image and each frame with `image/png`, from a datastream that carries the frame's size and the `IHDR`, `PLTE` and `tRNS` chunks that every frame inherits, so the samples are exactly those that `png.Decode` returns and the zlib decompression, filtering and interlacing are the standard library's. A PNG file without an `acTL` chunk is read as an animation of one frame. The colour space is taken from the colour chunk of highest precedence (Section 4.3, Table 1), and converted to linear light with the colour handling of `internal/hdrcolor`.

The encoder likewise writes the chunks itself and compresses the default image and each frame with `image/png`'s `Encoder`, so the filtering and zlib compression are the standard library's too; it writes indexed colour, greyscale and truecolour, with or without alpha, at the bit depths that `png.Encode` chooses. It writes the colour chunks as they are given before the image data, so a file read is written again with its colour chunks, and checks them against the rules of PNG Third Edition before writing anything. The Exif and XMP that the caller gives follow the colour chunks, as under [Metadata](#metadata).

The decoder and the encoder are checked against FFmpeg's `apng` and `png` encoders and decoders, and the decoder also against `avifdec`, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

### Ultra HDR

| Feature                                                                       | Decode                                         | Encode                                               |
| ----------------------------------------------------------------------------- | ---------------------------------------------- | ---------------------------------------------------- |
| SDR primary image, as `image/jpeg` decodes it                                 | Supported                                      | Supported, as `image/jpeg` encodes it                |
| Gain map image, single- and multi-channel, located by GContainer XMP or MPF   | Supported                                      | Supported, located by both                           |
| Gain map generated from SDR and HDR renditions                                | —                                              | Supported, from linear, PQ or HLG HDR                |
| hdrgm XMP metadata, single values and per-channel arrays                      | Supported                                      | Supported, written with ISO 21496-1                  |
| ISO 21496-1 metadata, preferred when both are present                         | Supported, minimum version 0                   | Supported, version 0                                 |
| HDR rendition for a given display boost                                       | Supported, in linear light                     | —                                                    |
| Colour profile of the primary image                                           | Kept; BT.709, Display P3, BT.2100 named        | Written as given; none generated                     |
| ISO 21496-1 metadata whose base image is the HDR rendition                    | Unsupported                                    | Not written                                          |
| Gain map applied in the colour space of the alternate rendition               | Unsupported unless it is the base image's      | Not written                                          |
| JPEG encodings that `image/jpeg` does not read (arithmetic, 12-bit, lossless) | Unsupported                                    | Not written; baseline, chroma 4:2:0, as `image/jpeg` |
| Metadata (Exif, XMP) of the primary image                                     | Returned; XMP serialized again with a gain map | Written; XMP merged into the container's packet      |

The decoder reads and checks the container itself, from the specification and, for what the specification leaves to ISO 21496-1 or to the Multi-Picture Format, from libultrahdr: the JPEG marker segments, the MPF segment, the GContainer directory of the primary image's XMP packet, and the hdrgm XMP and ISO 21496-1 metadata of the gain map image. Both images are decoded by `image/jpeg`, so the primary image is exactly what `jpeg.Decode` returns for the file, and the gain map is applied by the formulas of the specification, sampled bilinearly. Its result is checked against `ultrahdr_app` from libultrahdr, as [CONTRIBUTING.md](CONTRIBUTING.md) describes; conformance to ISO 21496-1 is not claimed.

The encoder generates the gain map from an SDR and an HDR rendition by the formulas of the specification, with the defaults of its tips: a single-channel gain map of a quarter of the base image's width and height, a gamma of 1.0 and offsets of 1/64.

The encoder compresses both images with `image/jpeg` and writes the container itself: the GContainer directory and an MPF segment that both locate the gain map, and the gain map metadata as hdrgm XMP and as ISO 21496-1, both, as the specification says an encoder should, holding the same values. `ultrahdr_app` reads the files it writes, and reconstructs from them the HDR rendition that the specification's formula gives, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

The encoder writes the ICC profile it is given and generates none, so an SDR rendition in Display P3 or BT.2100 primaries needs the caller's profile; the ICC specification is not among the sources yet.

Measured on 29 November 2026 with `BenchmarkUltraHDREncode` over the 11 opaque images of the benchmark corpus, single-channel gain maps of a quarter size, against `ultrahdr_app` from libultrahdr 2.0.2 at the same qualities, `-q 75 -Q 85`: the files are 14% smaller, the HDR rendition reconstructed at full weight is 0.073 stops from the one it was generated from in luminance on average, against 0.079, and generation and encoding take 0.96 times as long over the corpus and 1.3 times on the photograph, `ultrahdr_app`'s time including its process.

The encoder and `ultrahdr_app` are not compared at equal quality: `ultrahdr_app` writes the base image of RGBA input with full-resolution chroma, and `image/jpeg` always subsamples it 4:2:0, so on the colourful illustrations the base image is 7 to 8 dB lower in PSNR.

The photograph of 750 × 562 pixels allocates 12 MiB per encode, mostly the linear renditions of 12 bytes per pixel that generation works on.

### Limitations

- `Decode` and `DecodeConfig` reject animated WebP and AVIF image sequences with an unsupported-feature error rather than decode them as their first frame, so callers can tell them apart from a still image. Animated WebP is decoded by `webp.DecodeAll` instead, and AVIF image sequences by `avif.DecodeAll`.
- `jpegxl.Decode` and `jpegxl.DecodeConfig` reject animated JPEG XL images with an unsupported-feature error, as they reject animated WebP and AVIF, and `jpegxl.DecodeAll` decodes them. It decodes high bit depth and HDR images with `jpegxl.DecodeHDR` and encodes none, which [#31](https://github.com/manaelproxy/image/issues/31) adds.
- A binary that includes the `avif` package must carry [AOM_PATENT_LICENSE](AOM_PATENT_LICENSE) in its legal notices, as Section 1.2.1 of that licence requires.
- Colour management is limited to what HDR renditions need, described under [HDR colour](#hdr-colour): ICC profiles and colour information boxes are not applied, and decoded pixels are returned in the coded colour space.

  The `png` package returns the colour chunks of a PNG image as they are coded and writes them as they are given, converts sRGB, PQ and HLG samples in the BT.709, Display P3 and BT.2100 primaries to linear light, and encodes linear light as PQ or HLG, but applies no ICC profile.

  The `ultrahdr` package returns the primary image's ICC profile and the primaries it names, which an HDR rendition shares, and on request converts an HDR rendition between BT.709, Display P3 and BT.2100 primaries, tone-maps it to SDR and encodes it as sRGB, PQ or HLG, but applies no profile.
- The WebP encoders' size, speed and memory against `cwebp`, and the trade-offs behind them, are described under [Compression](#compression).
- The AVIF encoder targets correct, conformant output first; compression efficiency and speed come after.
- The JPEG XL encoders write an ICC profile only losslessly, since the lossy one codes XYB and the package has no colour management system to convert the colour to it, and leave out the coding tools that [PATENTS.md](PATENTS.md) lists, so their lossy files are larger than those of `cjxl` at its default effort, as [Compression](#compression-2) under JPEG XL gives.
- `jpegxl.EncodeAll` codes each frame of an animation over one rectangle that replaces the canvas, without the other blend modes, and losslessly without the reversible colour transforms of still images, for the reasons [PATENTS.md](PATENTS.md) gives, so its files are larger than those of `cjxl`, as [Compression](#compression-2) under JPEG XL gives.

## API conventions

Each package follows `image/jpeg` and `image/png`, so that it is a drop-in for code using those packages.

```go
func Decode(r io.Reader) (image.Image, error)
func DecodeConfig(r io.Reader) (image.Config, error)
func Encode(w io.Writer, m image.Image, o *Options) error
```

The `jpegxl` package adds `RecompressJPEG`, beside `Encode`, which recompresses a JPEG file losslessly rather than encoding an image:

```go
func RecompressJPEG(w io.Writer, r io.Reader) error
```

It takes the JPEG file as an `io.Reader`, as `Decode` takes a file, since it codes the coefficients of the file rather than its pixels, and has no `Options`, since the file decides everything it writes. Its errors are those of [Errors](#errors), a `FormatError` for input that is not a JPEG file.

It also adds `ReconstructJPEG`, beside `Decode`, which writes the JPEG file that a JPEG XL file holds losslessly rather than decoding an image:

```go
func ReconstructJPEG(w io.Writer, r io.Reader) error
```

It writes the JPEG file to an `io.Writer`, as `Encode` writes a file, rather than returning an `image.Image`, since the JPEG file is the bytes it reconstructs and not pixels, and has no options, since the JPEG XL file decides everything it writes. Its errors are those of [Errors](#errors), an `UnsupportedError` for a JPEG XL file that holds no JPEG file, and it writes nothing before the JPEG file is whole, so nothing with an error.

The `avif` package adds `DecodeFrameConfig`, which returns the colour model and size of the coded frame that `Decode` decodes, before the transformative properties that `DecodeConfig` reports the size after. `Decode` decodes the whole frame before it crops it, so a caller that budgets its memory checks this size, as [Resource limits](#resource-limits) describes; one that reads AVIF only through `image.DecodeConfig` cannot, and is bounded only by the decoder's own limit on the frame.

### Registration

Importing `webp` registers its format with `image.RegisterFormat`, so a blank import makes `image.Decode` understand it. The `avif` package registers `"avif"` in its own `init` with the `ftyp` box of a file whose major brand is `avif`, which is how `avifenc` and `avif.Encode` write a still image; `avif.Decode` also reads a file that lists `avif` only among its compatible brands, which `image.Decode` does not recognise. The `webp` package registers `"webp"` in its own `init`, so `image.Decode` reads WebP with `webp.Decode`, with the checks and errors below.

`golang.org/x/image/webp` registers the same name and magic, and `image.Decode` uses the first registered format whose magic matches. A program that links both therefore gets whichever registration comes first, which by the Go specification's initialization order is that of `golang.org/x/image/webp`. Such a program calls `webp.Decode` directly where the checks matter.

The `jpegxl` package registers `"jxl"`, the subtype of its media type `image/jxl`, in its own `init`, twice: with the signature of a naked codestream, `0xFF 0x0A`, and with the signature box that starts a file in the container format (Sneyers et al. 2025, Section 2.1.2), so `image.Decode` reads both with `jpegxl.Decode`.

The `png` package registers nothing: a PNG file starts with the PNG signature, which `image/png` registers as `"png"`, and `image.Decode` reads it with `image/png`, whose `Decode` is `png.Decode`: the default image of an APNG file, which is what a caller that asks for one image should get, and the samples of an HDR PNG file, without its colour chunks.

Nor does the `ultrahdr` package, for the same reason: an Ultra HDR file starts with the JPEG signature, which `image/jpeg` registers as `"jpeg"`, and `image.Decode` reads its primary image, the SDR rendition.

### Image types

`Decode` returns the standard library type that matches the coded data, converting only when none does: `*image.YCbCr` for opaque 8-bit lossy data, `*image.NYCbCrA` for 8-bit lossy data with alpha, `*image.Gray` for 8-bit monochrome, and `*image.NRGBA` for WebP lossless. The standard library has no YCbCr type deeper than 8 bits, so 10-bit and 12-bit AVIF is returned as `*image.NRGBA64`, or `*image.Gray16` when monochrome.

The standard library's YCbCr types hold samples that `image/color` converts by the BT.601 matrix in the full range, as JFIF defines them, and `*image.Gray` holds full-range samples. AVIF samples are returned in those types as they are only when they mean the same, and converted otherwise, so that no colour is misread:

- 8-bit 4:2:0, 4:2:2 and 4:4:4 samples coded with the BT.601 matrix (matrix coefficients 5 or 6), or with an unspecified one (2), in the full range are returned as `*image.YCbCr`, or `*image.NYCbCrA` with alpha, with the subsampling ratio of the samples: `image.YCbCrSubsampleRatio420`, `422` or `444`. With another matrix or in the limited range, they are converted to RGB and returned as `*image.NRGBA`.
- 4:4:4 samples coded with the identity matrix (matrix coefficients 0), which the AV1 specification allows only for 4:4:4 and `avifenc` writes for a lossless image, hold G, B and R in the Y, Cb and Cr planes, which no standard library type holds, and are returned as `*image.NRGBA`, or `*image.NRGBA64` for 10-bit and 12-bit samples.
- 8-bit monochrome samples are returned as `*image.Gray`, converted from the limited range if they are coded in it, and as `*image.NRGBA` with alpha.
- 10-bit and 12-bit samples are converted to `*image.NRGBA64`, or to `*image.Gray16` when monochrome without alpha.
- Colour premultiplied by alpha, which a 'prem' item reference signals, is returned as `*image.RGBA`, or `*image.RGBA64` for 10-bit and 12-bit samples, the types whose colour the standard library takes to be premultiplied.

The transformative properties of an AVIF image keep these types. The chroma of an `*image.YCbCr` or `*image.NYCbCrA` stays subsampled along the axes of the image that the subsampled axes of the frame become, so 4:2:2 chroma rotated by 90 or 270 degrees is returned with `image.YCbCrSubsampleRatio440`. Where they leave subsampled chroma unaligned with the luma, the chroma of each block of the image that one chroma sample covers no longer coming from one chroma sample, as when the image is rotated or mirrored across an odd width or height, or cropped at an odd origin, it is returned with `image.YCbCrSubsampleRatio444`, each pixel taking the chroma sample that covered it, so that the samples are still returned as they are and each pixel keeps its colour.

The colour description that applies is that of the `colr` property of the image when it has one of type `nclx`, and that of the AV1 sequence header otherwise; an unspecified matrix is read as BT.601, as `image/color` reads a YCbCr image.

The conversion inverts the equations of ITU-T H.273, Section 8.3, for BT.709, BT.601, BT.2020 non-constant luminance and the identity matrix in either range, and each pixel takes the chroma sample that covers it, as `image/color` reads `*image.YCbCr`. The colour primaries and transfer characteristics are not converted, so the values are those that the file codes.

`Decode` returns an `UnsupportedError` rather than colours it would misread: the PQ and HLG transfer characteristics, which `avif.DecodeHDR` returns in the same types, other matrices such as YCgCo, ICtCp and the constant luminance ones, and the identity matrix for subsampled chroma, which a `colr` property can claim for samples that the AV1 data codes in 4:2:0 or 4:2:2.

`avif.Encode` chooses the bit depth from the type of the image, as `image/png` does, so that `Decode` gives back the type of image it was given: `*image.Gray16`, `*image.NRGBA64` and `*image.RGBA64` are coded at 10 bits and returned as `*image.Gray16` and `*image.NRGBA64`, the colour of an `*image.RGBA64` divided by its alpha, and every other type at 8 bits.

`jpegxl.Decode` returns the type that holds the samples of the image without loss, as `image/png` does: `*image.Gray` or `*image.Gray16` for greyscale without alpha, `*image.RGBA` or `*image.RGBA64` for an opaque image and for colour that an associated alpha channel premultiplies, and `*image.NRGBA` or `*image.NRGBA64` for an alpha channel that is not associated, the 16-bit types when a channel has more than 8 bits. Samples of other bit depths are scaled to 8 or 16 bits and rounded, and colour premultiplied by alpha is clamped to the alpha, so that the colour is valid for the type. Floating-point samples and integers of more than 16 bits, which no standard library type holds, are returned by `jpegxl.DecodeHDR` as a `*jpegxl.FloatImage`, under [HDR JPEG XL](#hdr-jpeg-xl).

### Options

`Encode` and `EncodeAll` accept a nil `*Options` for defaults, which is lossy at `DefaultQuality`, 75, as in `image/jpeg`. `Quality` ranges from 1 to 100 as in `jpeg.Options`, and out-of-range values are clamped, so a zero `Quality` means 1. WebP and JPEG XL additionally offer `Lossless`, which ignores `Quality`. `webp.Options`, `avif.Options` and `jpegxl.Options` hold the metadata fields described under [Metadata](#metadata). `EncodeAll` applies the options to every frame, as `Encode` does to a still image.

PNG is lossless, so `png.Options` has no quality. It holds the `CompressionLevel` of `image/png`'s `Encoder`, applied to every image and to the ICC profile by `Encode`, `EncodeHDR` and `EncodeAll`, and `ReduceFrames`, which only `EncodeAll` uses, described under [PNG](#png-1) below; a nil `*Options` means `png.DefaultCompression` with frames written as they are given. `png.CompressionLevel` is an alias of `image/png`'s type, and `png.DefaultCompression`, `NoCompression`, `BestSpeed` and `BestCompression` are its values, so that a caller need not import `image/png` beside the package.

`avif.Options` also holds `MaxGoroutines`, the most goroutines that the AV1 encoder searches in, which the output does not depend on; see [Concurrency and cancellation](#concurrency-and-cancellation). No other `Options` sets how many goroutines an encoder runs in, since every other encoder runs in one, and no decoder takes options.

### Image bounds

`Encode` accepts any image from 1 × 1 to the format's maximum, whose bounds need not start at the origin, and returns a `FormatError` for a nil or larger image before writing anything. `Decode` returns an image whose bounds start at the origin.

### Alpha

Alpha is preserved when present, exactly in lossy WebP as well, whose `ALPH` chunk is coded losslessly, and in AVIF, whose alpha auxiliary image is coded losslessly at every quality, rounded to 10 bits for the image types of 16-bit samples and to 8 bits for the others. An image whose alpha is fully opaque is encoded without an alpha channel.

Lossless WebP also keeps the colour of fully transparent pixels, as `image/png` does, so that decoding returns exactly the pixels that were encoded. Lossy WebP does not keep it: the encoder replaces it, so that it costs nothing to code and does not bleed into the visible pixels at the edge.

### Metadata

The `webp`, `png`, `ultrahdr`, `avif` and `jpegxl` encoders write the ICC profile, Exif and XMP metadata that the caller gives, and `webp.DecodeAll`, `png.DecodeAll`, `png.DecodeHDR`, `ultrahdr.DecodeAll`, `avif.DecodeAll` and `jpegxl.DecodeAll` return those that a file holds, so that an image converted to WebP, PNG, Ultra HDR, AVIF or JPEG XL keeps its colours and its metadata, and a file read is written again with them. Keeping the metadata is the library's job and dropping it the caller's choice: a caller leaves out what it does not want.

Each item is a `[]byte` field named `ICCProfile`, `Exif` or `XMP`, as `png` and `ultrahdr` name the ICC profile. `webp.Options` holds them for `Encode`, whose `image.Image` cannot carry them, and `webp.Animation` for `EncodeAll`, which returns a `FormatError` when they are set in its `Options`, so that an animation has one source of metadata. `png.Animation` holds `Exif` and `XMP` for `png.DecodeAll` and `png.EncodeAll` beside `Color`, whose `ICCProfile` is the profile of the `iCCP` colour chunk, and `png.HDRImage` holds them for `png.DecodeHDR` and `png.EncodeHDR` beside `Pixels` and the same `Color`; `png.HDRConfig` has neither, and `png.Options` has no such fields. `ultrahdr.Image` holds `Exif` and `XMP` for `ultrahdr.DecodeAll` and `ultrahdr.EncodeAll` beside `ICCProfile`. `avif.Animation` holds them for `avif.DecodeAll`, which returns an image sequence with the ICC profile of the sample entry of its colour track and the Exif and XMP of its primary item, and a still AVIF file as an animation of one frame, as `webp.DecodeAll` does, with the image that `avif.Decode` returns and the colour model and size that `avif.DecodeConfig` returns. `avif.Options` holds them for `avif.Encode` and `avif.Animation` for `avif.EncodeAll`, which returns a `FormatError` when they are set in its `Options`, as `webp.Options` and `webp.Animation` do, so that a file that `avif.DecodeAll` read is written again with its metadata by `avif.EncodeAll`, or a still file by passing its frame to `avif.Encode` with the metadata of the `Animation` in its `Options`. `jpegxl.Animation` and `jpegxl.Options` hold them in the same way.

`webp.DecodeAll` returns the metadata in the `Animation`, of a still file as of an animated one, and `Decode` and `DecodeConfig` skip it, since an `image.Image` cannot carry it. It reads a still file to its end for the `EXIF` and `XMP ` chunks that follow the image data, so a file cut short after its image data returns `io.ErrUnexpectedEOF` from `DecodeAll` though `Decode` reads it. The chunks are taken as the file holds them, wherever they are and whatever the `VP8X` flags say, as the `ALPH` chunk is. A second chunk of a kind returns a `FormatError`, and a chunk of more than 16 MiB an `UnsupportedError`, before anything is allocated for it.

The metadata is passed through: it is written and returned as it is, and not parsed, applied or rewritten, and the pixels are not converted to or from the ICC profile. The one exception is the XMP of an Ultra HDR file with a gain map, which is written merged and returned serialized again, not byte for byte, as described below. `Exif` is the TIFF-structured Exif data starting with its byte-order mark, `II*\0` or `MM\0*`, as PNG's `eXIf` chunk holds it, without the `Exif\0\0` identifier that JPEG puts before it. `XMP` is the serialized XMP packet in UTF-8.

The WebP decoder removes that identifier when an encoder has written it at the start of an `EXIF` chunk, and returns Exif in any other form as it is, which the encoders then reject.

An empty field means no metadata, and the decoders return nil for a missing chunk or an empty item. The encoders return a `FormatError` for Exif that does not start with a byte-order mark, and an `UnsupportedError` for an item of more than 16 MiB, the bound that `png` applies to ICC profiles, before writing anything. `png.EncodeAll` and `png.EncodeHDR` also return a `FormatError` for XMP that is not UTF-8 or holds a null byte, which the text of a PNG `iTXt` chunk cannot hold (PNG Third Edition, Section 11.3.3.4).

No package applies an Exif or XMP orientation to the pixels, and the encoders write the metadata as it is given, so a caller that rotates the pixels passes Exif and XMP whose orientation it has reset, or none.

A WebP file that holds metadata is in the extended format of RFC 9649, Section 2.7, even for an opaque still image that `Encode` otherwise writes in a simple format. Its `VP8X` chunk has the flags of the metadata chunks it holds, the `ICCP` chunk comes before the image data or the `ANIM` chunk, and the `EXIF` and `XMP ` chunks come after the image data or the last `ANMF` chunk, in the order that Section 2.7 gives.

A PNG file holds the metadata in the chunks of PNG Third Edition, all before the first image data, as Section 5.6, Table 7, orders them. The ICC profile is the `iCCP` chunk among the colour chunks, under [HDR PNG](#hdr-png), which `png.EncodeAll` and `png.EncodeHDR` write with the profile name of `Color.ICCProfileName` and compressed at `Options.CompressionLevel` (Section 11.3.2.3). The Exif follows them in an `eXIf` chunk (Section 11.3.4.5), and the XMP in an `iTXt` chunk with the keyword `XML:com.adobe.xmp`, uncompressed and with an empty language tag and translated keyword, as Section 11.3.3.1, Table 21, recommends; Table 7 has `eXIf` anywhere before `IDAT`, and leaves `iTXt` anywhere.

`png.DecodeAll` and `png.DecodeHDR` return the metadata of a PNG file with or without an `acTL` chunk: the profile of the `iCCP` chunk and its name in `Color`, the Exif of the `eXIf` chunk, and the text of the first `iTXt` chunk with the keyword `XML:com.adobe.xmp`, decompressed if it is compressed, as XMP. Other text chunks, and `iTXt` chunks of XMP after the first, are read past. Section 5.6, Table 7, allows one `iCCP` chunk, before `PLTE` and `IDAT`, and one `eXIf` chunk, before `IDAT`, and a second one or one out of place returns a `FormatError`, as does an `eXIf` chunk without a byte-order mark, which Section 11.3.4.5.2 has a decoder check.

`png.DecodeAll` and `png.DecodeHDR` parse the `iCCP` chunk and the `iTXt` chunk of XMP once every chunk has been checked. `png.DecodeAllConfig`, which allocates a fixed amount, parses neither, so it reports their errors no more than those of the image data, and `png.DecodeHDRConfig` stops at the first `IDAT` chunk, which an `iTXt` chunk may follow, so it parses the `iCCP` chunk but returns neither Exif nor XMP: it checks the place and number of the `eXIf` chunk and the size and byte-order mark of its Exif, keeps none of it, and reads past `iTXt` chunks without parsing them. Exif of more than 16 MiB returns an `UnsupportedError` before anything is allocated for it, and an ICC profile or compressed XMP once 16 MiB and one more byte have been decompressed. XMP is returned as the chunk holds it, without a check that it is UTF-8, which the encoders then require.

An Ultra HDR file holds the Exif in an APP1 segment of the primary image, after the `Exif\0\0` identifier, as the first segment after SOI, and the XMP in the APP1 segment of the XMP namespace that follows it, before the ISO 21496-1 segment that the specification places immediately after the XMP. The gain map image gets neither. A segment holds 65527 bytes of Exif and an XMP packet of 65504 bytes, and `ultrahdr.EncodeAll` returns a `FormatError` for more; extended XMP, which continues a packet in further segments, is not written. The ICC profile stays in the APP2 segments after them.

The primary image of an Ultra HDR file with a gain map has one XMP packet, which holds the GContainer directory and `hdrgm:Version` that locate the gain map, so `ultrahdr.EncodeAll` merges the caller's XMP into it. It parses the XMP as RDF/XML with `encoding/xml` and writes its properties in the packet's `rdf:Description` element beside the directory. The merged packet holds the caller's properties, with their names, values and languages, but not its bytes: the prefixes of its namespaces, the white space between properties, comments and the xpacket wrapper are not kept, and a property attribute in the scope of an `xml:lang` is written as the property element that RDF/XML makes it equal to.

`ultrahdr.EncodeAll` returns a `FormatError` for XMP of a file with a gain map that is not RDF/XML in the form of an XMP packet, an `rdf:RDF` element at the root or in `x:xmpmeta` that holds `rdf:Description` elements of the same `rdf:about`, that uses the `hdrgm`, `Container` or `Item` namespace, whose properties the encoder writes itself, or whose merged packet does not fit its segment. The XMP of a file without a gain map is written as it is given.

`ultrahdr.DecodeAll` returns the data of the primary image's first APP1 segment that starts with `Exif\0\0`, after that identifier, as it is, so Exif without a byte-order mark is returned and `ultrahdr.EncodeAll` then rejects it. The Exif of the gain map image is not read.

`ultrahdr.DecodeAll` returns the XMP packet of the primary image byte for byte when the file signals no gain map. The packet of a file that signals one, by `hdrgm:Version` or an ISO 21496-1 segment, also holds the container's `hdrgm:Version` and GContainer directory, which describe the file rather than the image and which `Image.GainMap` and `Image.Metadata` return. `DecodeAll` parses it as `EncodeAll` parses the caller's XMP, leaves out the properties in the `hdrgm`, `Container` and `Item` namespaces or that use them, and returns the others serialized again as RDF/XML in a packet of their own, which holds their names, values and languages but not the bytes of the file, as `EncodeAll`'s merged packet does.

`Image.XMP` is nil instead when no other property remains, when the packet is not RDF/XML in the form that `EncodeAll` reads, whose properties then cannot be told from the container's, and when the packet serialized again would be longer than the 65504 bytes that a segment holds, which writing a long `xml:lang` again with each property in its scope, or a long prefix that the packet declares once with each name in its namespace, can make it. Extended XMP is not read, and the gain map image's XMP is returned only as `Image.Metadata`.

`avif.Encode` writes the ICC profile in a `colr` property of colour type `prof` of the primary item, as described under [AVIF](#avif), and the Exif and XMP in the metadata items of HEIF that `avif.DecodeAll` reads: an `Exif` item whose 4-byte `exif_tiff_header_offset` is 0, followed by the Exif from its byte-order mark, and a `mime` item of content type `application/rdf+xml` without a content encoding, holding the XMP as it is, each with a `cdsc` reference to the primary item. Their data follows that of the image items in the `mdat` box.

`avif.EncodeAll` writes the metadata of the `Animation` in the same items and property of the primary item, the first frame, and the ICC profile in a `colr` box of colour type `prof` of the sample entry of the colour track too, where `avif.DecodeAll` reads the profile of a sequence. The data of the metadata items follows the samples of the tracks in the `mdat` box.

`avif.DecodeAll` returns the metadata of the primary item, and `avif.Decode` and `avif.DecodeConfig` skip it. The ICC profile is that of the item's `colr` property of colour type `prof` or `rICC`. The Exif and XMP are the data of the metadata items that a `cdsc` reference links to the primary item, which AVIF Section 9.1.2 lists among the boxes a reader is expected to understand: an `Exif` item and a `mime` item of content type `application/rdf+xml`, as HEIF stores them. Of several items of a kind, the first in the order of the `iinf` box is returned and the others are not read.

An `Exif` item starts with a 4-byte `exif_tiff_header_offset`, the number of bytes before the TIFF header, and `avif.DecodeAll` returns the Exif from that header on, so that the `Exif\0\0` identifier that `avifenc` keeps when it is given one is left out; whatever the bytes at that offset are, they are returned as they are. An offset past the end of the item returns a `FormatError`.

`avif.DecodeAll` checks each item against the bound of 16 MiB before it allocates anything for it, the Exif item without its 4-byte offset, and returns an `UnsupportedError` for a larger one, as it does for a protected metadata item and for an XMP item with a content encoding, which it does not undo. Since `avif.Decode` does not read the metadata, `avif.DecodeAll` can fail on a file that `avif.Decode` reads.

`jpegxl.Encode` embeds the ICC profile in the codestream as the colour encoding of the image, which it does only for a lossless image, as described under [JPEG XL](#jpeg-xl), and writes the Exif and XMP in an `Exif` and an `xml ` box of the container, uncompressed, the `Exif` box with a 4-byte offset of 0 before the Exif. `jpegxl.DecodeAll` returns the embedded profile and the first `Exif` and `xml ` boxes, the Exif from the offset that its box gives, and `jpegxl.Decode` and `jpegxl.DecodeConfig` skip the boxes. An `Exif` or `xml ` box compressed into a `brob` box, which `cjxl` writes by default, is decompressed and read as the box would be, and a Brotli stream that is not valid returns a `FormatError`. `jpegxl.DecodeAll` returns an `UnsupportedError` for an item larger than 16 MiB, the ICC profile once the start of its stream gives its size and before it is decoded, and a compressed box once it decompresses to more, so it can fail on a file that `jpegxl.Decode` reads. With a profile, `jpegxl.Encode` codes the image in greyscale exactly when its colour model is `color.GrayModel` or `color.Gray16Model`, so giving a profile that matches is the caller's part, as it is for `png.EncodeAll` below.

Section 11.3.2.3 requires the profile of an `iCCP` chunk to be an RGB profile in a colour file and a greyscale one in a greyscale file. `png.EncodeAll` and `png.EncodeHDR` do not read the profile, so giving one that matches is the caller's part: `EncodeAll` writes a greyscale file exactly when every image has `color.GrayModel` or `color.Gray16Model`, as described under [PNG](#png-1), and `EncodeHDR` when `png.Encode` writes the image in greyscale.

### Errors

Malformed input returns a `FormatError`, and valid input that uses a feature outside the scope returns an `UnsupportedError`, both string types as in `image/png`. A truncated stream returns `io.ErrUnexpectedEOF`. Errors from the `io.Reader` or `io.Writer` are returned as is.

### Animation

Animated WebP is decoded and encoded by functions modelled on `image/gif`'s `DecodeAll` and `EncodeAll`, the standard library's precedent for animation:

```go
func DecodeAll(r io.Reader) (*Animation, error)
func DecodeAllConfig(r io.Reader) (AnimationConfig, error)
func EncodeAll(w io.Writer, a *Animation, o *Options) error
func (a *Animation) Canvases() iter.Seq2[int, *image.NRGBA]
```

`DecodeAll` returns the frames as they are coded, as `image/gif` does. Each `Frame` holds its image, whose bounds are its rectangle on the canvas, its duration, and its blending and disposal methods; the `Animation` holds the canvas size, the loop count and the background colour. Frames as coded keep memory in proportion to the input and let an animation be encoded again without loss, whereas whole canvases would cost frames × canvas pixels, which a small file can make very large. A frame duration of 0, whose meaning the specification leaves to the application, is returned as 0. `DecodeAll` also reads a still file, as one frame that covers the canvas, played once.

`Canvases` assembles the canvas as RFC 9649, Section 2.7.2, describes, one frame at a time into a single canvas that it updates in place. That canvas is as large as the `VP8X` chunk declares, whatever the size of the frames, so a caller checks `Animation.Config` against its budget before calling `Canvases`. The background colour is a hint that a viewer need not use, and `Canvases` uses transparent black instead, at the start and on disposal, as libwebp's `anim_dump` does. Frames are alpha-blended with the formula of Section 2.7.1.1 on the coded values, rounded to nearest, rather than in linear light as that section recommends, since colour management is out of scope.

`DecodeAllConfig` is to `DecodeAll` what `DecodeConfig` is to `Decode`. It returns an `AnimationConfig` with the canvas configuration, as `Animation.Config` holds it, the number of frames, and the number of pixels of all the frames together. It reports a still file as its one frame, so that one check serves every file.

`EncodeAll` takes an `Animation` of the same form and writes each frame as it is given, with its rectangle, duration, blending and disposal, so that `DecodeAll` returns it again, and the metadata of the `Animation`, described under [Metadata](#metadata). It returns a `FormatError`, before writing anything, for an animation without frames, a frame outside the canvas or at an odd offset, a canvas larger than the format's maximum, or a duration or loop count that its field cannot hold. Durations are rounded to the nearest millisecond.

`EncodeAll` makes no choice of its own: it does not compare frames, reduce them to the rectangle that changes, or choose their blending, disposal or format. An encoder such as `img2webp` searches for those, and the specification leaves them to the encoder.

`jpegxl.DecodeAll` returns a `jpegxl.Animation` of the same form where JPEG XL has the same fields, as `avif.DecodeAll` does: each `Frame` holds its image and its duration, and the `Animation` the colour model and size of the image and the loop count of the animation header, 0 meaning without end. A still file is one frame of duration 0, played once.

The frames of a JPEG XL animation are those that `djxl` decodes by default, with coalescing, rather than the frames as they are coded: each displayed frame that has a duration or is the last, as the whole image once it and the frames of no duration before it are composited, turned by the orientation of the image header as `jpegxl.Decode` turns a still image. JPEG XL's blend modes and reference slots have no counterpart in `image/draw`, so the package returns the canvases, each an image of its own, and has no `Canvases`.

A duration is the ticks of the frame times the denominator over the numerator of the ticks per second of the animation header, rounded to the nearest nanosecond; timecodes and frame names are not returned. A loop count that an `int` cannot hold, which only a 32-bit platform meets, and a duration that a `time.Duration` cannot hold, of more than about 292 years, return an `UnsupportedError`.

`jpegxl.DecodeAllConfig` returns a `jpegxl.AnimationConfig` with the same fields as WebP's: the colour model and size of the image, as `Animation.Config` holds them, the number of frames that `jpegxl.DecodeAll` returns, 1 for a still image, and the pixels of the frames together. It reads them from the headers of the codestream and the header and table of contents of each frame, skipping the sections. A frame counts the larger of its upsampled size and the size of the image, onto which it is composited, and the preview frame and LF frames do not count, so the pixels of a still image of one frame are those of the image, and those of a still image of several frames or of an animation count each frame of the codestream, the layers too.

`jpegxl.EncodeAll` takes a `jpegxl.Animation` of the same form, each frame an image of the whole animation, and writes each frame over the region that changes from the frame before it, as [JPEG XL](#jpeg-xl) describes, with its duration rounded to the nearest millisecond, the loop count and the metadata of the `Animation`, so that `jpegxl.DecodeAll` returns them again, the frames as the encoder reconstructs them; it ignores `Animation.Config`. It returns a `FormatError`, before writing anything, for an animation without frames, a frame of another size than the first, a duration that rounds to 0, which would make the frame a layer of the next rather than a frame that is shown, or that the field cannot hold, a loop count outside 0 to 2<sup>32</sup> − 1, and metadata in its `Options`, and an `UnsupportedError` for more than 65536 frames, which `jpegxl.DecodeAll` does not decode. Besides that region, which a fixed rule gives, it makes no choice of its own about the frames: it codes each as it is given, the colour form aside, which the frames decide together as [JPEG XL](#jpeg-xl) describes.

`avif.DecodeAll` returns an `avif.Animation` of the same form where AVIF has the same fields: each `Frame` holds its image and its duration, and the `Animation` the colour model and size of the frames and the loop count, 0 meaning without end and 1 for a still file. The frames of an AVIF image sequence have no rectangle, blending or disposal, and each is a whole frame of the size of the sequence, so the package has no `Canvases`. A duration is that of the sample in the timescale of its track, rounded to the nearest nanosecond.

`avif.EncodeAll` takes an `avif.Animation` of the same form and writes each frame as a whole frame of the sequence, with its duration rounded to the nearest millisecond, the loop count and the metadata of the `Animation`, so that `avif.DecodeAll` returns them again, the frames as the encoder reconstructs them; it ignores `Animation.Config`. It returns a `FormatError`, before writing anything, for an animation without frames, a frame of another size than the first, a duration that rounds to 0 or that the field cannot hold, a negative loop count or one whose track duration the field cannot hold, and metadata in its `Options`, and an `UnsupportedError` for more than 65536 frames, which `avif.DecodeAll` does not decode. Like `webp.EncodeAll`, it makes no choice of its own about the frames: it codes each as it is given, the colour form and bit depth aside, which the frames decide as [AVIF](#avif) describes.

`avif.DecodeAllConfig` returns an `avif.AnimationConfig` with the same fields as WebP's: the colour model and size of the frames, as `Animation.Config` holds them, the number of frames, and the number of pixels of all the frames together. The frames of a sequence are of the size of its sample entry, and the pixels of a still file are those of the frame that `avif.DecodeFrameConfig` reports, before the transformative properties, since that frame is what `avif.DecodeAll` decodes.

### PNG

The `png` package decodes and encodes a still PNG file with `Decode`, `DecodeConfig` and `Encode`, which return and write what those of `image/png` do, so that the package is a drop-in for `image/png` and `image.Decode`, which reads a PNG file with `image/png`, agrees with `png.Decode`. They read and write no colour chunk, Exif or XMP, and return the errors of `image/png` as the package's `FormatError` and `UnsupportedError`, with the same messages.

Beside them, the package has the animation API of the WebP form for APNG, and functions of its own for HDR PNG, described under [HDR PNG](#hdr-png):

```go
func DecodeAll(r io.Reader) (*Animation, error)
func DecodeAllConfig(r io.Reader) (AnimationConfig, error)
func EncodeAll(w io.Writer, a *Animation, o *Options) error
func (a *Animation) Canvases() iter.Seq2[int, image.Image]
func (f *Frame) Duration() time.Duration
```

`png.DecodeAll` departs from the WebP form where APNG differs. `Animation.Default` is the default image, the static image that a decoder without APNG support displays. `DefaultIsFrame` says whether it is also the first frame, as it is when an `fcTL` chunk precedes `IDAT`, or is outside the animation (PNG Third Edition, Section 4.9.1). A file without an `acTL` chunk returns its image as the default image and as one frame, played once.

Each frame is the type that `image/png` returns for the file's colour type and bit depth, with its region as its bounds. Its delay is kept as the coded fraction, `DelayNum` and `DelayDen`, which a `time.Duration` cannot always hold exactly; `Frame.Duration` interprets it, with a denominator of 0 meaning 100 as Section 11.3.6.2 says. Blending and disposal are those of `fcTL`, including `DisposalPrevious`, which `Canvases` treats as `DisposalBackground` on the first frame, as that section says.

`Canvases` assembles a canvas of the bit depth of the file: an `*image.NRGBA`, or an `*image.NRGBA64` for 16 bits, so that nothing is rounded away. It starts transparent black, as Section 4.9.1 requires, and composites `BlendOver` with the OVER operation of Section 13.16 on the coded values, rounded to nearest.

`png.EncodeAll` writes an `Animation` of the same form with each frame as it is given: its region, delay fraction, blending and disposal. It writes `Default` as the default image unless `DefaultIsFrame` is set, when `Frames[0]` is the default image and must cover the output buffer. It also writes the metadata of the `Animation`, which `DecodeAll` returns, as described under [Metadata](#metadata).

`Animation.Color` holds the colour chunks of an animation, which every frame shares, as `HDRImage.Color` holds those of a still image: `DecodeAll` returns them as they are coded, with the checks that `DecodeHDR` makes, and `EncodeAll` writes them as they are given, after `IHDR` and `acTL`, with the checks that `EncodeHDR` makes, so that an HDR animation is read and written again with its colour chunks.

An HDR animation is converted with the functions of a still image, frame by frame. A canvas that `Canvases` yields, given to `HDRImage.Linear` with `Animation.Color`, converts to linear light as a still image does, and frames that `LinearImage.PQ` or `HLG` encode are written by `EncodeAll` with the `cICP` chunk that describes them in `Animation.Color`.

Every frame of an APNG file has the colour type, bit depth and palette of its `IHDR` and `PLTE` chunks (Section 11.3.6.3), whereas `png.Encode` chooses them for each image. `EncodeAll` therefore chooses one format from what `png.Encode` chooses for each image alone:

- indexed colour when every image has the same palette of at most 256 colours;
- greyscale when every image is greyscale;
- truecolour otherwise, at 16 bits when any image is written at 16 bits, and with alpha when any image has a pixel that is not opaque.

An image that `png.Encode` would write otherwise is converted without changing its colours, an 8-bit sample v becoming v × 257 at 16 bits, so that each frame decodes to what `image/png` decodes for it written alone. An opaque image in a file with alpha is written with an alpha of 255 or 65535.

`EncodeAll` returns a `FormatError`, before writing anything, for an animation without frames, a frame outside the output buffer, a field its chunk cannot hold, or a paletted image with an empty palette or an index beyond it. Like `webp.EncodeAll`, it does not choose a frame's blending or disposal, and by default it makes no other choice either, writing each region as it is given.

`Options.ReduceFrames` reduces each frame to the region that changes, so that frames given as whole canvases are written as partial frames where the pixels stay the same. `EncodeAll` assembles the output buffer as `Canvases` does, at the bit depth of the file, and writes each frame over the bounding rectangle of the pixels whose displayed colour differs from the buffer before it, together with those that `DisposalBackground` clears from a colour other than transparent black.

The frame keeps its image within that rectangle, its delay, blending and disposal, so `Canvases` assembles the same canvases from the file with the option as without it; a pixel that `DisposalPrevious` restores was unchanged while the frame was displayed. A frame that changes nothing is written as one pixel, since APNG has no empty frame, and a first frame that is the default image keeps the whole output buffer.

The option costs an output buffer of 4 or 8 bytes per pixel, as `Canvases` does, so a caller that encodes animations of sizes it does not control checks `Animation.Config` first.

### Ultra HDR

The `ultrahdr` package has no `Decode`, `DecodeConfig` or `Encode` of its own, since `image/jpeg` already decodes and encodes the SDR primary image of an Ultra HDR file. It has a `DecodeAll` and an `EncodeAll`, modelled on `image/gif`'s for a file that holds several images, which read and write the primary image and the gain map:

```go
func DecodeAll(r io.Reader) (*Image, error)
func (m *Image) HDR(maxDisplayBoost float64) (*LinearImage, error)
func (m *LinearImage) ConvertPrimaries(p Primaries) error
func (m *LinearImage) ToneMap(headroom float64) error
func (m *LinearImage) PQ(white float64) (*image.RGBA64, int, error)
func (m *LinearImage) HLG(white, peak float64) (*image.RGBA64, int, error)
func (m *LinearImage) SRGB() (*image.RGBA64, int, error)

func EncodeAll(w io.Writer, m *Image, o *Options) error
func GenerateGainMap(sdr image.Image, hdr *LinearImage, o *GainMapOptions) (*Image, error)
func FromPQ(m image.Image, p Primaries, white float64) (*LinearImage, error)
func FromHLG(m image.Image, p Primaries, white, peak float64) (*LinearImage, error)
```

`Image.Base` is the primary image as `jpeg.Decode` returns it, `Image.GainMap` the gain map image, an `*image.Gray` or an `*image.YCbCr`, and `Image.Metadata` the metadata with the fields and units of the hdrgm XMP metadata, whichever kind the file holds. `DecodeAll` reads every JPEG file: one that signals no gain map is returned with a nil `GainMap`.

The SDR fallback that the specification asks for is explicit, and departs from the error convention below. A gain map or metadata that is invalid or unsupported makes the specification display the SDR image, so `DecodeAll` returns the primary image with a nil error and a nil `GainMap`, and the reason in `Image.GainMapError`, a `FormatError`, an `UnsupportedError` or `io.ErrUnexpectedEOF`. Only an error in the primary image, or from the reader, is returned as the error. `Image.HDR` returns `ErrNoGainMap` for an image without a gain map rather than the SDR rendition, so that a missing gain map is not mistaken for one that does nothing.

`Image.HDR` returns a `LinearImage` of float32 linear-light samples, with 1.0 at SDR white, since the HDR rendition has no standard library type. It is not clipped or tone-mapped; `PQ`, `HLG` and `SRGB` encode it as an `*image.RGBA64` and report how many samples they clipped, and `ToneMap` maps it to SDR first, as [HDR colour](#hdr-colour) describes.

`EncodeAll` writes an `Image`, the one that `DecodeAll` returns or the one that `GenerateGainMap` returns, so that a file read is written again with its metadata and ICC profile, both images encoded anew. `DecodeAll` returns and `EncodeAll` writes the Exif and XMP of the primary image too, as under [Metadata](#metadata): the XMP of a file with a gain map is returned serialized again without the container's properties, not byte for byte, and merged into the container's packet when it is written.

`GenerateGainMap` takes the SDR rendition as an `image.Image` and the HDR one as a `LinearImage`, which `FromPQ` and `FromHLG` make from a BT.2100 PQ or HLG image, the inverses of `PQ` and `HLG`; it returns an `Image` with the gain map and the metadata that the specification derives from the two renditions. `GainMapOptions` holds the choices the specification leaves to the encoder, and a nil `*GainMapOptions` means `DefaultGainMapOptions`, the specification's tips.

`Options` follows the convention below with two qualities, `Quality` for the base image and `GainMapQuality` for the gain map, and a nil `*Options` means `DefaultQuality`, 75, and `DefaultGainMapQuality`, 85, the lower end of the 85 to 90 that the specification suggests for the gain map.

An `Image` without a gain map is written as a JPEG file with its ICC profile, Exif and XMP. `EncodeAll` returns a `FormatError`, before writing anything, for what the format cannot hold, such as invalid metadata or a gain map of another aspect ratio than the base image, and an `UnsupportedError` for a gain map larger than the base image, which `DecodeAll` would not read, or for primaries other than BT.709 without an ICC profile.

### HDR PNG

The `png` package reads and writes HDR PNG images through functions of its own besides `Decode`, `DecodeConfig` and `Encode`, which keep to what `image/png` takes and returns, since an HDR PNG image is its samples and the colour chunks that say how to read them, and `image.Image` has no room for the latter. They have the names and types of those of the `avif` package, under [HDR AVIF](#hdr-avif):

```go
func DecodeHDR(r io.Reader) (*HDRImage, error)
func DecodeHDRConfig(r io.Reader) (HDRConfig, error)
func EncodeHDR(w io.Writer, m *HDRImage, o *Options) error
func (c *Color) Space() (Primaries, Transfer, error)
func (m *HDRImage) Linear(white, peak float64) (*LinearImage, error)
func (m *LinearImage) PQImage(white float64) (*HDRImage, int, error)
func (m *LinearImage) HLGImage(white, peak float64) (*HDRImage, int, error)
```

`HDRImage.Pixels` is the image that `png.Decode` returns for the file, of the standard library type for its colour type and bit depth, with its alpha, and `HDRImage.Color` holds the colour chunks as they are coded, `cICP`, `mDCV`, `cLLI`, `iCCP` with its profile decompressed, `sRGB`, `gAMA` and `cHRM`, in the units of each chunk, so that nothing is rounded. `HDRConfig` is the `image.Config` that `png.DecodeConfig` returns, with the same `Color`.

A 16-bit image is not taken for an HDR one. `Color.Space` returns the primaries and transfer function from the colour chunk of highest precedence, cICP, then iCCP, then sRGB, then cHRM and gAMA (PNG Third Edition, Section 4.3, Table 1), and `Transfer.HDR` reports whether that is PQ or HLG. A file without colour chunks is sRGB with the BT.709 primaries, as browsers display it and as Section 13.14 suggests. An ICC profile, cHRM and gAMA, narrow range, and code points other than those of BT.709, Display P3 and BT.2100 with sRGB, PQ or HLG return an `UnsupportedError` rather than being taken for sRGB.

`HDRImage.Linear` converts the samples to a `LinearImage`, whose methods are those of `ultrahdr.LinearImage`, under [HDR colour](#hdr-colour): PQ takes the luminance of SDR white, usually `ReferenceWhite`, and HLG also the peak of the display its OOTF renders for, usually `DefaultHLGPeak`, 1000 cd/m². The mDCV and cLLI metadata are returned, not applied; a caller that tone-maps can take its headroom from them.

`DecodeHDR` departs from `png.Decode` in what it rejects, too. Section 13.2 suggests that a decoder ignore an ancillary chunk with an unexpected value, but a wrong colour chunk would have the samples read in the wrong colour space, so `DecodeHDR` returns a `FormatError` for a colour chunk with a wrong length or value, one after `PLTE` or `IDAT` or given twice, an `mDCV` chunk without `cICP`, an `eXIf` chunk or `iTXt` chunk of XMP that [Metadata](#metadata) rejects, IDAT chunks that are not consecutive, chunks of an animation that `DecodeAll` rejects, and a CRC error in any chunk, and an `UnsupportedError` for an unknown critical chunk, all of which `png.Decode` may accept. It reads the frames of an APNG file to check them, as `DecodeAll` does, but keeps and decodes only the default image. A caller that wants the samples whatever the colour chunks hold calls `png.Decode`.

`EncodeHDR` writes an `HDRImage`, the one that `DecodeHDR` returns or one that `PQImage` or `HLGImage` makes, so that a file read is written again with its colour chunks, Exif and XMP. `HDRImage.Pixels` is written by `image/png`'s `Encoder`, in the colour type and at the bit depth that `png.Encode` chooses for it, and an `HDRImage` without colour chunks, Exif or XMP is written byte for byte as `png.Encode` writes its pixels. The colour chunks are written as given, after `IHDR` in the order of their precedence, and none is chosen or converted; the ICC profile is compressed but not read. `HDRImage.Exif` and `HDRImage.XMP` follow them in `eXIf` and `iTXt` chunks, and `DecodeHDR` returns them, as under [Metadata](#metadata).

`EncodeHDR` and `EncodeAll` return a `FormatError`, before writing anything, for colour chunks that PNG Third Edition does not allow, among them `cICP` matrix coefficients other than 0, `mDCV` without `cICP`, an invalid `iCCP` profile name, `iCCP` with `sRGB`, an unknown rendering intent, `gAMA` or `cHRM` values other than those of Table 17 with `sRGB`, and values above 2<sup>31</sup> − 1. A `Gamma` of 0 stands for no `gAMA` chunk and `CICP.FullRange` is a flag, so neither a zero gamma nor a full-range flag other than 0 or 1 can be given.

`PQImage` and `HLGImage` encode a `LinearImage` as `PQ` and `HLG` do and return it as an `HDRImage` with the `cICP` chunk of its primaries and transfer function, in full range, with the number of samples they clipped; a caller that knows the mastering display or the light levels of the content adds `mDCV` or `cLLI` to it.

### HDR AVIF

The `avif` package reads HDR images through functions of its own besides `Decode`, as `png` does, since an HDR image is its samples and the colour description that says how to read them, and `Decode` rejects the PQ and HLG transfer characteristics rather than return signal values that a caller would take for SDR pixels:

```go
func DecodeHDR(r io.Reader) (*HDRImage, error)
func DecodeHDRConfig(r io.Reader) (HDRConfig, error)
func EncodeHDR(w io.Writer, m *HDRImage, o *Options) error
func (c *Color) Space() (Primaries, Transfer, error)
func (m *HDRImage) Linear(white, peak float64) (*LinearImage, error)
func (m *LinearImage) PQImage(white float64) (*HDRImage, int, error)
func (m *LinearImage) HLGImage(white, peak float64) (*HDRImage, int, error)
```

`HDRImage.Pixels` is the image that `avif.Decode` returns for the samples, of the types under [Image types](#image-types), with the alpha auxiliary image and the transformative properties applied: the non-linear signal converted from Y′CbCr to R′G′B′ in the full range, at 10 bits in an `*image.NRGBA64`, `*image.RGBA64` or `*image.Gray16` for a 10-bit image. `HDRImage.Color` holds the colour description as the file codes it: `CICP`, the code points of the `nclx` `colr` property, or of the sequence header when there is none, as `Decode` takes them; `MasteringDisplay` and `ContentLightLevel`, the `mdcv` and `clli` properties, in the units of their fields, those of the SEI messages of ITU-T H.265, so that nothing is rounded, with the primaries of `mdcv` in the order coded; and the ICC profile. `Exif` and `XMP` are those that `avif.DecodeAll` returns. `HDRConfig` is the colour model and size of the `Pixels`, the size of the frame, which bounds what `DecodeHDR` allocates as `DecodeFrameConfig` reports it for `Decode`, and the same `Color`.

A 10-bit image is not taken for an HDR one. `Color.Space` returns BT.709, Display P3 or BT.2100 primaries (colour primaries 1, 12 and 9 of ITU-T H.273) with the sRGB, PQ or HLG transfer function (transfer characteristics 13, 16 and 18), and `Transfer.HDR` reports whether that is PQ or HLG. An ICC profile, and any other code point, the unspecified 2 and the BT.709 and BT.2020 transfer characteristics among them, return an `UnsupportedError` rather than being taken for sRGB. The matrix coefficients and range describe the coding of the samples, which `DecodeHDR` undoes, so samples of the limited range are converted as those of the full range are.

`HDRImage.Linear` converts the `Pixels` to a `LinearImage`, whose methods, `ConvertPrimaries`, `ToneMap`, `SRGB`, `PQ` and `HLG`, are those of `png.LinearImage`, under [HDR colour](#hdr-colour). The `mdcv` and `clli` metadata are returned, not applied; a caller that tone-maps can take its headroom from them.

`avif.EncodeHDR` writes an `HDRImage`, so that `DecodeHDR` returns its `Pixels`, within the error of their coding, with the same `Color`, `Exif` and `XMP`, as `png.EncodeHDR` writes a `png.HDRImage`; `avif.Encode` stays SDR. The `Pixels` are taken to be the signal that `Color.CICP` describes and are coded at 10 bits whatever their type, since PQ and HLG at 8 bits band visibly, in 4:2:0 or monochrome and with their alpha as `avif.Encode` codes them, in the full range, by the BT.2020 non-constant luminance matrix (9) for the BT.2100 primaries, which ITU-R BT.2100, Table 6, specifies for them, and by the BT.601 matrix (6) of `avif.Encode` for the others. The matrix and range describe the encoder's own conversion to Y′CbCr, so `EncodeHDR` writes them whatever `Color.CICP` says and takes only its colour primaries and transfer characteristics, which it writes in the `nclx` `colr` property and the sequence header.

`EncodeHDR` writes `MasteringDisplay` and `ContentLightLevel` field for field in the `mdcv` and `clli` properties of the colour image, and the ICC profile, Exif and XMP of the `HDRImage` where `avif.Encode` writes those of `avif.Options`, whose own metadata must then be empty. Before it writes anything it returns an `UnsupportedError` for colour primaries or transfer characteristics that `Color.Space` does not convert, so that the file describes samples that `Linear` converts, and a `FormatError` for a mastering display whose maximum and minimum luminance are both 50 000 (5 cd/m²), which ITU-T H.265, Section D.3.28, forbids; any other value is written, since a value outside the ranges that H.265 gives a meaning, such as 0, says that it is unknown.

`LinearImage.PQImage` and `LinearImage.HLGImage` encode linear light as PQ or HLG, as `PQ` and `HLG` do, and return it as an `HDRImage` whose `Color.CICP` names its primaries and transfer characteristics with the matrix coefficients and range that `EncodeHDR` codes by, as `png.LinearImage.PQImage` and `HLGImage` do for PNG, so that an HDR image made from linear light and one that `DecodeHDR` returns are written alike.

`avif.DecodeHDR` returns exactly the samples and the colour description that `avifdec` decodes, for the files that `avifenc` writes from the corpus with the PQ, HLG and sRGB transfer characteristics, and `avifdec` reads every file that `avif.EncodeHDR` writes from the corpus in BT.2100 PQ and HLG, BT.709 PQ and Display P3, with the colour description and content light level given and, losslessly coded, the samples that `internal/ycbcr` converts the image to, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

### HDR JPEG XL

The `jpegxl` package reads high bit depth and HDR images through functions of its own besides `Decode`, as `avif` and `png` do, and `jpegxl.Decode` rejects them: the PQ and HLG transfer functions, rather than return signal values that a caller would take for SDR pixels, and floating-point samples and integers of more than 16 bits, which no type of `image/color` holds.

```go
func DecodeHDR(r io.Reader) (*HDRImage, error)
func DecodeHDRConfig(r io.Reader) (HDRConfig, error)
func (c *Color) Space() (Primaries, Transfer, error)
func (m *HDRImage) Linear(white, peak float64) (*LinearImage, error)
```

`HDRImage.Pixels` is a `*jpegxl.FloatImage` for an image of floating-point samples or of integers of more than 16 bits in a colour or alpha channel: four `float32` samples for each pixel, red, green, blue and alpha, premultiplied when the alpha channel is associated, as libjxl's decoder returns them, so that values above 1 and colours outside the gamut are kept, and an integer of n bits divided by 2<sup>n</sup> − 1. Its `At` and `RGBA64At` clamp to the range of `image/color`. Every other image, PQ and HLG of 16 bits or fewer among them, is the image that `jpegxl.Decode` would return for the samples: their non-linear signal. `HDRImage.Color` holds the colour encoding of the image header as the codestream codes it, the colour space, white point, primaries, transfer function or gamma and rendering intent, or the embedded ICC profile in their place, with the tone mapping fields of the image metadata, such as the intensity target. `Exif` and `XMP` are those that `jpegxl.DecodeAll` returns. `HDRConfig` is the colour model and size of the `Pixels`, whether they are a `*FloatImage`, the same `Color`, and `FramePixels`, the pixels of the frames that `DecodeHDR` decodes, which `jpegxl.DecodeHDRConfig` counts as `jpegxl.DecodeAllConfig` counts them, reading the header and table of contents of each frame. `FramePixels` bounds what `DecodeHDR` allocates, as that of `jpegxl.DecodeAllConfig` bounds `Decode`; the size does not, since a still image may be composited from frames larger than it.

`Color.Space` returns BT.709, Display P3 or BT.2100 primaries with the D65 white point and the sRGB, linear, PQ or HLG transfer function; an ICC profile and any other colour encoding return an `UnsupportedError` rather than being taken for sRGB. `HDRImage.Linear` converts the `Pixels` to a `LinearImage`, whose methods, `ConvertPrimaries`, `ToneMap`, `SRGB`, `PQ` and `HLG`, are those of `png.LinearImage`, under [HDR colour](#hdr-colour); the linear and sRGB samples of a `FloatImage` are converted without clamping, and its PQ and HLG signals clamped to [0, 1]. The tone mapping fields are returned, not applied.

An XYB image of the PQ or HLG transfer function, which `cjxl` writes of an HDR image unless it is lossless, is converted from XYB to the PQ or HLG signal as libjxl's decoder converts it without a colour management system: linear light of 1 at the intensity target of the image, scaled to the 10000 cd/m² of a PQ signal of 1 and encoded by the inverse of the PQ EOTF of [ITU-R BT.2100](https://www.itu.int/rec/R-REC-BT.2100), Table 4, or taken to scene light by the inverse of the HLG OOTF of Table 5, for a display whose nominal peak luminance is the intensity target, and encoded by the HLG OETF. Nothing else is tone-mapped, and a `*FloatImage` keeps signals below 0 and above 1. A pixel whose luminance is at most 0, for which the inverse OOTF is undefined and which only the ringing of lossy coding gives, is black; libjxl takes it close to black above an intensity target of about 300 cd/m², where the system gamma is above 1, and multiplies it by a meaningless ratio below, which the package does not reproduce. The package has no `EncodeHDR` yet, as [Limitations](#limitations) says.

`jpegxl.DecodeHDR` returns the samples that `djxl` decodes, those of the input for a lossless file, for the files that `cjxl` writes from the corpus as 32-bit floating-point PFM files, losslessly and lossily, losslessly at 24 and 32 bits per sample, and as 16-bit PNG files of the PQ, HLG, Display P3 and linear colour encodings, losslessly and lossily, with the colour encoding that `jxlinfo` prints, and for the floating-point file of the conformance suite, as [CONTRIBUTING.md](CONTRIBUTING.md) describes.

For the lossy PQ and HLG files, from 16-bit PNG files of every corpus image, greyscale and with alpha among them, and from PFM files at intensity targets of 255, 4000 cd/m² and the one `cjxl` chooses, a sample is within 5 × 10<sup>-4</sup> of `djxl`'s in the signal, which leaves room for libjxl's approximation of the PQ function, or within 10<sup>-5</sup> of the brightest channel of the pixel and 0.003 cd/m² in display light, where the two decoders round linear light in float32 differently and the PQ and HLG signals rise steeply near 0; the pixels of a luminance of at most 0 above are compared only by their luminance.

### AVIF gain maps

The `avif` package reads and writes gain maps through functions of their own, as `ultrahdr` reads and writes them in Ultra HDR JPEG files, and applies and generates them with the same code:

```go
var ErrNoGainMap = errors.New("avif: image has no gain map")

func DecodeGainMap(r io.Reader) (*GainMapImage, error)
func (m *GainMapImage) HDR(maxDisplayBoost float64) (*LinearImage, error)

func DefaultGainMapOptions() GainMapOptions
func GenerateGainMap(sdr image.Image, hdr *LinearImage, o *GainMapOptions) (*GainMapImage, error)
func EncodeGainMap(w io.Writer, m *GainMapImage, o *Options) error
```

`GainMapImage` holds the base image, as `avif.Decode` returns it, with the colour description that `avif.DecodeHDR` returns for it in `Color`, its ICC profile among it, and the Exif and XMP of `avif.DecodeAll`; the gain map, transformed with the base image, as `avif.DecodeHDR` would return it as the primary item, an `*image.Gray` or `*image.Gray16` for a single-channel gain map and another type, such as an `*image.YCbCr`, for a multi-channel one; its `Metadata`; and `Alternate`, the colour description of the alternate rendition, from the `colr`, `mdcv` and `clli` properties of the `tmap` item, whose CICP is 2, 2 and 2, unspecified, in the full range without a `colr` property of type `nclx`, as libavif reads it.

`GainMapMetadata` has the fields and units of `ultrahdr.Metadata`, so that metadata is copied between the two formats field by field: `GainMapMin`, `GainMapMax`, `HDRCapacityMin` and `HDRCapacityMax` are base-2 logarithms, and the fractions of the file are converted as libultrahdr converts those of ISO 21496-1 metadata. `UseBaseColorSpace` reports whether the gain map is applied in the colour space of the base image or in that of the alternate rendition, which Ultra HDR metadata does not choose.

A file that signals a gain map that the package does not apply returns the base image without a gain map, a nil error and the reason in `GainMapError`, so that a caller shows what a decoder that does not know the `tmap` item shows: an `UnsupportedError` for a `tmap` item of a version other than 0, metadata of a minimum version other than 0, metadata whose base image is the HDR rendition, by the backward direction flag or by a base headroom greater than the alternate one as libavif writes it, transformative properties of the gain map other than the primary item's, and a gain map image that the package does not decode, larger than the base image or whose frame is larger than the primary item's; a `FormatError` for a malformed `tmap` item, entity group, gain map image or metadata, bytes after the metadata of writer version 0, which libavif rejects, a gain map of another aspect ratio than the base image, and metadata whose headrooms are equal, which libavif writes for an HDR rendition nowhere brighter than SDR white and never applies. An error that keeps the primary image from being read is returned as `avif.Decode` returns it.

`GainMapImage.HDR` returns `ErrNoGainMap` without a gain map. It converts the base image to linear light as `HDRImage.Linear` converts it, with `ReferenceWhite` and `DefaultHLGPeak`, so that an ICC profile, or a colour description that `Color.Space` does not convert, returns its `UnsupportedError`, as libavif does not tone map an image with an ICC profile either. It applies the gain map by the formula of the Ultra HDR specification, sampled bilinearly, in the primaries of the base image, or, when `UseBaseColorSpace` is false, in those of the alternate rendition, to which it converts the base image first; alternate primaries of 2, unspecified, or 0 take those of the base image, as libavif takes them, and other primaries that `Color.Space` does not name, or an ICC profile of the alternate rendition, return an `UnsupportedError`. The result is in the primaries the gain map was applied in, and is not clipped or tone-mapped.

`GenerateGainMap` takes the SDR rendition as an `image.Image`, whose colour values are taken to be sRGB, and the HDR one as a `LinearImage`, of the same size, and makes the gain map and its metadata as `ultrahdr.GenerateGainMap` makes them, with the same code: `GainMapOptions` has the fields of `ultrahdr.GainMapOptions` and `DefaultGainMapOptions` its defaults, a single-channel gain map of a quarter of the base image's width and height, a gamma of 1.0 and offsets of 1/64, and a nil `*GainMapOptions` means them. `GainMapOptions.Primaries` are the primaries of the SDR rendition, in which the gain map is made, and an HDR rendition in other primaries is converted to them. The `GainMapImage` it returns describes the base image as sRGB in those primaries, with `UseBaseColorSpace` set, and the alternate rendition by the same primaries and the transfer characteristics of PQ, as `avifgainmaputil convert` describes an Ultra HDR file that does not say; both with the matrix coefficients that `EncodeGainMap` codes by, in the full range.

`EncodeGainMap` writes a `GainMapImage`, the one that `DecodeGainMap` returns or the one that `GenerateGainMap` returns, so that a file read is written again with its colour descriptions and metadata, both images coded anew, and `DecodeGainMap` returns the metadata of the file it writes exactly, and its own as the nearest fractions of the file. A `GainMapImage` converted field by field from an `ultrahdr.Image`, with `UseBaseColorSpace` set, converts an Ultra HDR JPEG file to AVIF. `Options` follows the convention below with two qualities, `Quality` for the base image and `GainMapQuality` for the gain map, and a nil `*Options` means `DefaultQuality`, 75, for both, as libavif codes a gain map at the quality of the colour image unless it is given another. The ICC profile, Exif and XMP of `Options` must be empty, since the `GainMapImage` carries them.

`EncodeGainMap` codes the base image as `EncodeHDR` codes an image, but at 8 bits and with transfer characteristics that must be those of sRGB, since it is the SDR rendition, with its alpha, its colour description and its metadata. The gain map is coded at 8 bits, a single-channel one, of `color.GrayModel` or `color.Gray16Model`, as a monochrome frame and any other in 4:2:0, by the BT.601 matrix in the full range, as `ultrahdr.EncodeAll` codes one in JPEG. The file is laid out as libavif v1.4.2 writes it (`src/write.c`): the gain map is a hidden AV1 image item with its `av1C`, `ispe` and `pixi` properties and a `colr` property of unspecified primaries and transfer characteristics; the `tmap` item has the `ispe` property of the primary item, a `colr` property of type `nclx` with the CICP of `Alternate`, and its ICC profile, `mdcv` and `clli` properties when `Alternate` has them, and its item data is version 0 and the ISO 21496-1 metadata as `ultrahdr.EncodeAll` writes it, with `UseBaseColorSpace` as given; the `ftyp` box lists the `tmap` brand, and an `altr` entity group lists the `tmap` item before the primary item. The gain map does not change the AVIF profile brand, since a profile constrains only what decoding the primary item needs (AVIF Section 8.1).

A `GainMapImage` without a gain map is written as a file without one, whose `Alternate` is ignored, and `GainMapError` is always ignored. Before it writes anything, `EncodeGainMap` returns the errors of `EncodeHDR` for the base image, its colour description and its metadata, and a `FormatError` for a gain map without metadata or metadata without a gain map, an empty gain map or one of another aspect ratio than the base image, metadata that breaks the constraints of the Ultra HDR specification or that the fractions of ISO 21496-1 metadata cannot hold, and an `Alternate` mastering display that `EncodeHDR` rejects; and an `UnsupportedError` for transfer characteristics of the base image other than sRGB, a gain map larger than the base image, which `DecodeGainMap` does not read, a gain map that is not opaque, since a gain map image has no alpha image, and an ICC profile of `Alternate` larger than 16 MiB.

Measured on 5 December 2026 with `BenchmarkAVIFEncodeGainMap` on one goroutine, over the 9 opaque images of the benchmark corpus on which `avifgainmaputil combine` writes a gain map that is applied, single-channel gain maps of a quarter size and an HDR rendition that `generatePair` in `internal/interop` makes brightened by one stop, against `combine` from libavif 1.4.2 at the same qualities and its default speed: at quality 75 the files are 29% larger, at an SSIM of the base image of 0.973 against 0.972, and at quality 90 3% larger at the same SSIM, 0.991; the HDR rendition reconstructed at full weight is 0.081 and 0.070 stops from the one it was generated from in luminance on average, against 0.086 and 0.073, and generation and encoding take 2.0 and 1.9 times as long, `combine`'s time including its process and reading its PNG files.

### HDR colour

The colour handling that HDR renditions share, whatever format holds them, is in `internal/hdrcolor`, which `ultrahdr.LinearImage`, `png.LinearImage`, `avif.LinearImage` and `jpegxl.LinearImage` expose and which every native HDR codec is meant to use. It is written from ITU-R BT.2100, BT.709 and Report ITU-R BT.2408, CSS Color Module Level 4, ITU-T T.871 and, for its tone curve, Reinhard et al. (2002), as CONTRIBUTING.md lists under "HDR colour". A `LinearImage` has these semantics:

- Samples are linear light, relative to SDR white, which is 1.0, and to one of three sets of primaries, BT.709, Display P3 and BT.2100, all with the D65 white point. Other primaries are rejected with an error. PQ and HLG carry absolute luminance, so `PQ`, `HLG`, `FromPQ` and `FromHLG` take the luminance of SDR white, usually `ReferenceWhite`, 203 cd/m², the HDR Reference White of BT.2100 and BT.2408; `HLG` and `FromHLG` also take the nominal peak of the display that the HLG OOTF renders for, usually 1000 cd/m².
- Nothing happens implicitly. `ConvertPrimaries` converts the gamut by a matrix in linear light and keeps colours outside the new gamut as samples below 0 or above white; `ToneMap` compresses luminance into the range of SDR without clipping; `SRGB`, `PQ` and `HLG` clip to what their signal carries and return how many samples they clipped. The SDR rendition of an HDR image is `ToneMap`, then `ConvertPrimaries` to the SDR primaries, then `SRGB`.
- `ToneMap(headroom)` applies the global operator of Reinhard et al. (2002) to the luminance of each pixel, `Y·(1 + Y/headroom²)/(1 + Y)`, and scales its channels with it, which keeps its chromaticity; the peak, `headroom` times SDR white, becomes white. The curve is the same for every image and adapts to no display or metadata. libultrahdr applies the same curve to the greatest channel instead, which PATENTS.md explains this package does not.
- A sample that is NaN or infinite is an error, not a colour. `ConvertPrimaries` and `ToneMap` check every sample, and every result, before changing any, so that an error leaves the image as it was.
- Samples are computed in float64 and stored as float32; the encoders quantise to 16 bits, and `FromPQ` and `FromHLG` invert them to within that.
- A `LinearImage` has no alpha. `FromPQ`, `FromHLG` and the conversion of an SDR image take the colour of each pixel without its alpha, the stored colour of an `*image.NRGBA`, `*image.NRGBA64` or `*image.NYCbCrA` and the colour divided out of a premultiplied image otherwise, and the encoders return opaque images.

### Resource limits

`DecodeConfig` reads only the headers; for WebP it reads past, without keeping, the chunks that precede the bitstream. `Decode` checks the dimensions from the headers before allocating the image, and rejects ones that would overflow or exceed the format's maximum: 16383 × 16383 for WebP, with an `UnsupportedError` for a larger `VP8X` canvas or `VP8L` image, and for AVIF a frame of 2<sup>26</sup> luma samples, such as 8192 × 8192, with an `UnsupportedError` for a larger one. JPEG XL bounds the size by the level of the codestream: 2<sup>18</sup> pixels on a side and 2<sup>28</sup> in all at level 5, which a file without a `jxll` box has, and 2<sup>30</sup> and 2<sup>40</sup> at level 10.

Memory use is proportional to the size of the input and of the image, and no allocation is sized from a field of the stream before the data it describes has been read: WebP's `Decode` reads the compressed data into memory as it arrives, and decodes it only once it is complete. Its lossless decoder also bounds the prefix code tables that a stream can ask for, at 4 bytes per pixel plus 16 MiB, and returns an `UnsupportedError` for a stream that needs more; `cwebp` output stays far below that.

The image itself is still as large as its headers declare, and a file of a few dozen bytes can declare the largest one, about 1 GiB at 4 bytes per pixel for WebP's maximum. A caller decoding untrusted input therefore limits the bytes it reads and checks the size from `DecodeConfig` against its own budget before calling `Decode`, or for AVIF the size from `avif.DecodeFrameConfig`, as the package documentation and example show.

`DecodeAll` reads and checks every chunk and frame header of an animation before it decodes a frame. It returns an `UnsupportedError` for more than 65536 frames, or for frames that hold more pixels together than the largest still image. Its memory use is proportional to the size of the input and of the frames, whatever the canvas size.

Those limits remain a ceiling for a caller that checks nothing. A caller with a smaller budget calls `DecodeAllConfig` first, which checks the same headers and returns the same errors for them without keeping or decoding a frame, and allocates a fixed amount whatever the input. The caller then rejects an animation whose frame count, or whose frame pixels plus the canvas that `Canvases` adds, exceed its budget before calling `DecodeAll`. Reading an animation's headers means reading past every `ANMF` chunk to the end of the file, so the caller keeps the bytes that `DecodeAllConfig` reads, with `io.TeeReader`, and gives them to `DecodeAll` rather than reading the input twice, as the package example shows.

`png.DecodeAll` likewise reads and checks every chunk, CRCs and sequence numbers included, before it decodes an image. It returns an `UnsupportedError` for a default image of more than 2<sup>28</sup> pixels, for more than 65536 frames, or for images that hold more than 2<sup>28</sup> pixels together. The limit on the default image is 2<sup>28</sup> − 1 where an `int` is 32 bits, so that an `int` can index the canvas of 8 bytes per pixel that `Canvases` allocates.

`png.DecodeAllConfig` reports the same counts with a fixed allocation, and is used in the same way.

The images that `image/png` decodes take up to 8 bytes per pixel, for 16-bit RGBA, so 2 GiB at that limit, and it allocates as much again for an interlaced image while it decodes it, since it decodes each of the seven Adam7 passes into an image of its own and merges them into the result.

In both packages `Canvases` draws each frame in time proportional to its region, but what it yields for each frame is the whole canvas. A caller that reads, copies or encodes each one therefore does work in proportion to the number of frames times the canvas size, which the pixel counts do not bound: an APNG file of a few megabytes can hold 65536 one-pixel frames on a canvas of nearly 2<sup>28</sup> pixels. Such a caller also checks the frame count times the canvas size from `DecodeAllConfig` against its budget, as the `png` example shows.

`png.DecodeHDR` reads its input to the end of the `IEND` chunk and checks every chunk, those of the frames of an APNG file included, before `image/png` decodes the image, keeping in memory only the chunks of the default image that `image/png` reads, `IHDR`, `PLTE`, `tRNS`, `IDAT` and `IEND`, and the `eXIf` chunk and the first `iTXt` chunk of XMP. It does not count or bound the frames, which it does not keep. It returns an `UnsupportedError` for an image of more than 2<sup>28</sup> pixels, 2<sup>28</sup> − 1 where an `int` is 32 bits, as `png.DecodeAll` does for its default image, for an ICC profile or XMP that decompresses to more than 16 MiB, and for Exif or uncompressed XMP of more than 16 MiB. `image/png` allocates up to 8 bytes per pixel, and as much again for an interlaced image, and `HDRImage.Linear` 12 more.

`png.DecodeHDRConfig` reads up to the header of the first `IDAT` chunk, where every colour chunk has been read, keeps only `IHDR`, `PLTE`, `tRNS` and the colour chunks, and checks them as `DecodeHDR` does, so a caller checks the size it returns against its budget and gives the bytes it read to `DecodeHDR`, as the package example shows.

`ultrahdr.DecodeAll` reads its input to the end and keeps it in memory. It reads the container in time linear in the size of the file, and the images that an MPF segment lists may not overlap, so that searching them for the gain map reads each byte at most once more.

`image/jpeg` allocates the primary image from its frame header, as `jpeg.Decode` does, with what it needs to decode it: 1.5 bytes per pixel for a baseline image subsampled 4:2:0, as `image/jpeg` writes it, and up to 24 for a progressive image of four components, whose coefficients it keeps until the last scan, so a file of a few hundred bytes that declares 65535 × 65535 pixels takes up to 96 GiB.

The gain map image is decoded only when the primary image is YCbCr or greyscale, and once its frame header shows that it is no larger than the primary image and has its aspect ratio, so `DecodeAll` allocates at most 30 bytes per pixel of the primary image in all, besides the file. `Image.HDR` adds 24 bytes per pixel of the primary image and up to 12 per pixel of the gain map, so up to 36. These counts are of the primary image with its sides rounded up to whole minimum coded units (MCUs), of up to 32 × 32 pixels.

Besides the images, `DecodeAll` joins the ICC profile, which up to 255 segments hold in parts, into one no larger than the file, copies the Exif and the XMP of the primary image, of at most 64 KiB each, which one segment holds, and parses each XMP packet, of at most 64 KiB, with up to a few MiB that do not add up, since it parses one packet at a time.

A caller decoding untrusted input therefore limits the bytes it reads, counting that limit twice, for the file and the ICC profile, and checks the size of the primary image from `jpeg.DecodeConfig` against its budget at those rates before calling `DecodeAll`; the gain map's size is bounded by it and need not be read. `jpeg.DecodeConfig` reads only the headers of the primary image, past the metadata segments, without allocating for the image, and the caller keeps the bytes it reads and gives them to `DecodeAll`, as the package example shows.

`image/jpeg` sizes the buffers it decodes an image into with `int` arithmetic, and panics on one that an `int` cannot count, so `DecodeAll` checks the frame header of each image first and returns an `UnsupportedError` for the primary image, or a `GainMapError` for the gain map, when one of its buffers would be larger than an `int` counts in bytes. Nothing is rejected where an `int` is 64 bits; where it is 32 bits the limit is 2 GiB − 1 per buffer, so a progressive image, at 4 bytes per sample for its coefficients, and one that `image/jpeg` converts to RGB or CMYK, at 4 bytes per pixel, have fewer than 2<sup>29</sup> pixels, and other images fewer than 2<sup>31</sup> bytes at 1 to 3 bytes per pixel.

`ultrahdr.Image.HDR`, `ultrahdr.GenerateGainMap`, `ultrahdr.FromPQ` and `ultrahdr.FromHLG` likewise return an `UnsupportedError`, before reading a pixel, for an image whose linear version, of 12 bytes per pixel, whose gain map's recovery values, of up to 12 bytes per pixel, or whose gain map accumulators in `GenerateGainMap`, of 8 bytes per sample, an `int` cannot count in bytes. Nothing is rejected where an `int` is 64 bits; where it is 32 bits the image has fewer than 2<sup>31</sup>/12 pixels, about 1.79 × 10<sup>8</sup>, and a multi-channel gain map at a `Scale` of 1 half as many, so a primary image that `DecodeAll` decodes, such as a greyscale one of 20000 × 20000 pixels at 400 MB, can still be too large for `Image.HDR`.

`ultrahdr.GenerateGainMap` allocates 12 bytes per pixel of the base image, twice when it converts the primaries of the HDR rendition, and `ultrahdr.EncodeAll` keeps the whole file in memory before writing it, so where an `int` is 32 bits it returns an `UnsupportedError` for a file of 2 GiB or more, which a byte slice cannot hold.

`avif.Decode`, `avif.DecodeConfig` and `avif.DecodeFrameConfig` read the file to its end and keep it in memory, and `DecodeConfig` and `DecodeFrameConfig` parse the container and the headers of the AV1 data without decoding a tile, so they allocate in proportion to the file whatever the size of the image. `Decode` checks the size of each frame against the `ispe` property before it allocates the frame. Of the AV1 data of an image item, they read the first frame and its tiles, which is the image, and none of the OBUs after them, since a frame header of a few bytes would take more than a kilobyte to parse and keep.

The three copy the data of an image item that the file splits into several extents into one. The data of the items that they read, and the ICC profile, may not overlap, so that the copies, with those of the metadata that `avif.DecodeAll` makes, add up to no more than the file; a file whose data overlaps returns a `FormatError`.

Parsing the container takes at most 4 MiB besides the file, however large its `meta` box. The three return an `UnsupportedError` for more than 4096 items, item references of the kinds they read, or extents of an item they read, or for a property association past the 4096th property, far more than files hold, and they skip the `iloc`, `ipma` and `iref` entries of items that the file does not declare, which no item could use.

The three return an `UnsupportedError` for a frame of more than 2<sup>26</sup> luma samples, such as 8192 × 8192 or 65536 × 1024, more than any level of AV1 but the unconstrained level 31 allows, so `DecodeFrameConfig` never reports a larger frame. The alpha auxiliary image is a second frame, for which they return an `UnsupportedError` unless it is of the size of the colour frame, so that size bounds it too.

`avif.Decode` decodes and converts the whole frame before it applies the transformative properties, so what it allocates follows the size of the frame from `DecodeFrameConfig`, not the size of the image from `DecodeConfig`, which a clean aperture can make as small as one pixel.

`avif.Decode` allocates, besides the file and the copies of its data, at most 88 bytes for each pixel of the frame with its sides rounded up to multiples of 128, the largest AV1 superblock, and 5 MiB more, whatever coding tools the file uses. Of each pixel's 88 bytes, up to 48 are for the colour frame, of which a monochrome or 4:2:0 frame takes no more than 24 and a 4:2:2 frame 32, 24 for the alpha frame, which is monochrome, 8 for the conversion to an `*image.NRGBA64` or `*image.RGBA64` at most, and 8 for the copy that a rotation, a mirror or a crop at an odd origin of subsampled samples makes, so 64 for a file without 4:2:2 or 4:4:4 samples. Of the 5 MiB, 4 MiB is for the container and 512 KiB for each frame's tables and buffers of a row or a column of superblocks, which weigh the most in frames of a few superblocks.

The tests check the 24 bytes and the 512 KiB on 4:2:0 and monochrome frames that use superres, loop restoration, CDEF and film grain together, each of which keeps a copy of the frame, from 16 × 16 samples to 750 × 562, and the bound of each subsampling on the first frame of each Argon conformance stream that starts with a key frame, of up to 16640 samples across. Decoding the photograph of the corpus, 750 × 562 pixels, that `avifenc` writes at quality 75 takes about 9 bytes per pixel for an opaque 8-bit image and 18 for a 10-bit one with alpha.

A file of a few hundred bytes can declare a frame of 2<sup>26</sup> luma samples, which `avif.Decode` would take up to 5.5 GiB to decode. A caller decoding untrusted input therefore limits the bytes it reads, counting that limit twice, for the file and the copies of its data, and checks the size of the frame from `DecodeFrameConfig`, rounded up, against its budget at 88 bytes per pixel and 5 MiB before calling `Decode`, since `DecodeFrameConfig` does not report the subsampling, giving it the bytes that `DecodeFrameConfig` read, as the package example shows.

`avif.DecodeAll` reads, checks and allocates what `avif.Decode` does for a still file, with the same limits, and copies besides the ICC profile, Exif and XMP of the file, each of which it checks against the bound of 16 MiB before it allocates anything for it. These copies count among those that add up to no more than the file, so a caller budgets `DecodeAll` of a still file as it budgets `Decode`.

`avif.DecodeHDR` reads, checks and allocates what `avif.DecodeAll` does for a still file, and `avif.DecodeHDRConfig` what `DecodeFrameConfig` does with the copy of the ICC profile, so a caller budgets `DecodeHDR` by the frame that `DecodeHDRConfig` reports as it budgets `Decode` by that of `DecodeFrameConfig`, which returns an `UnsupportedError` for PQ and HLG. `HDRImage.Linear` allocates 12 bytes for each pixel of the image, the size after the transformative properties that `DecodeHDRConfig` also reports, and nothing else in proportion to it, and returns an `UnsupportedError` before it reads a pixel for an image whose samples would take more bytes than an `int` counts.

`avif.DecodeGainMap` reads and checks what `avif.DecodeAll` does for a still file, the gain map besides, whose image data and metadata count among the copies that add up to no more than the file. It returns an `UnsupportedError` in `GainMapError`, before it decodes the gain map image, for a gain map whose frame is larger than that of the primary item in either direction, so that the frame from `avif.DecodeFrameConfig` bounds both. It decodes the primary item and then the gain map image, keeping the base image, of at most 8 bytes per pixel, while it decodes the gain map, so it allocates at most 72 bytes for each pixel of that frame with its sides rounded up and 5 MiB, besides the file and the copies of its data, and a caller budgets it by `DecodeFrameConfig` as it budgets `Decode`. `GainMapImage.HDR` allocates two linear images of 12 bytes for each pixel of the base image and up to 12 bytes for each pixel of the gain map, which is no larger, at most 36 bytes per pixel of the size that `avif.DecodeConfig` reports, and returns an `UnsupportedError` before it reads a pixel for an image whose samples would take more bytes than an `int` counts.

For an image sequence, `avif.DecodeAll` reads and checks the sample tables before it decodes a frame: it returns an `UnsupportedError` for more than 65536 samples, and a `FormatError` for samples that lie outside the file or overlap, so that the same bytes are not decoded twice. It checks the sequence headers of each sample against those of the first, and that its frame headers show one frame, before it decodes the sample, so that no frame is larger than the sample entry and a sample adds one frame at most. A sample of a few bytes can still show a frame again, so a small file can make it return up to 65536 frames of 2<sup>26</sup> pixels each. Where an `int` is 32 bits, `avif.DecodeAll` and `avif.DecodeAllConfig` return an `UnsupportedError` for a sequence whose frames hold more pixels together than an `int` counts.

`avif.DecodeAll` decodes the frames one by one and holds every frame it returns, in up to 8 bytes per pixel for an `*image.NRGBA64` or `*image.RGBA64`, the largest types it returns; with what Go's allocator rounds them up to and the entries of the sample tables, it holds at most 10 bytes per pixel of the frames together and 512 bytes for each frame. While it decodes, the decoder of the colour track and that of the alpha track each keep up to eight reference frames, of at most 4 bytes for each pixel of the frame with its sides rounded up to multiples of 128, 5 for 4:2:2 samples and 7 for 4:4:4 samples, and 32 KiB each, and decoding the sample of each track allocates what `avif.Decode` allocates for one frame, at most 24 bytes per such pixel, 32 for 4:2:2 samples and 48 for 4:4:4 samples, and 512 KiB. The alpha track is monochrome.

What `avif.DecodeAll` holds at once is therefore at most 10 bytes per pixel of all the frames and 512 bytes per frame, 160 bytes for each pixel of one frame with its sides rounded up, or 112 without 4:2:2 or 4:4:4 samples, and 5.5 MiB with the container, besides the file and the copies of its data. These rates hold for a still file too, which `avif.Decode` would decode in 88 bytes per rounded pixel and 5 MiB.

The tests check the 10 bytes per pixel and the 512 bytes per frame on the sequences and still files under `avif/testdata`, the 4 bytes per pixel and 32 KiB of a reference frame on streams whose eight reference frames all differ, and what decoding each sample allocates against what `avif.Decode` allocates for a frame.

A caller decoding untrusted input therefore calls `avif.DecodeAllConfig` before `avif.DecodeAll`. It reads and checks what `DecodeAll` reads and checks before it decodes a frame, returns the same errors for it, and reports the frames without decoding any of them, allocating in proportion to the file and to the number of samples. The caller checks the number of frames and their pixels, and the size of one frame, rounded up, against its budget at those rates, taking that size from `Config` for a sequence and from `avif.DecodeFrameConfig` for a still file, whose frame may be larger than its image. It gives `DecodeAll` the bytes that `DecodeAllConfig` read, as the package example for sequences shows.

`avif.Encode` takes time and memory in proportion to the pixels of the image it is given, which the caller controls. It rejects a nil image, or one outside 1 × 1 to 65536 × 65536, with a `FormatError` before allocating anything. On one goroutine it allocates about 13 bytes per pixel in all for an opaque image, at 8 or 10 bits, and about 21 for one with alpha, which it codes as a second frame, or 24 at 10 bits, besides the 2 MiB of scratch space of each goroutine more that the AV1 encoder searches in.

`avif.EncodeAll` codes the frames one after another, each as `avif.Encode` codes an image, and writes the file once every frame is coded, so it holds the coded frames, about the size of the file, and what coding one frame allocates, besides the frames it is given. It checks the animation, every frame's size and duration among it, before it codes any frame, and returns an `UnsupportedError` for more than 65536 frames.

`avif.EncodeGainMap` checks the `GainMapImage` before it codes anything, then codes the gain map and the base image one after the other, each as `avif.Encode` codes an 8-bit image, and holds the coded gain map while it codes the base image. The gain map is no larger than the base image, so it takes at most twice the time and memory of `avif.Encode` for the base image, and about 1.5 times for a gain map of a quarter of its width and height. `avif.GenerateGainMap` allocates what `ultrahdr.GenerateGainMap` does: about 30 bytes per pixel of the base image with the default options, up to 80 for a multi-channel gain map of its full size, and 12 more when it converts the HDR rendition to the primaries of the SDR one.

The AV1 encoder lays the frame out in whole superblocks of 16-bit samples, so where an `int` is 32 bits `avif.Encode` returns an `UnsupportedError`, before allocating anything, for an image whose sides, rounded up to multiples of 128, hold 2<sup>30</sup> samples or more; nothing is rejected where an `int` is 64 bits.

`jpegxl.Decode` and `jpegxl.DecodeAll` read the file to its end and keep the codestream in memory, and `jpegxl.DecodeConfig` reads only up to the end of the headers of the codestream and allocates in proportion to what it reads, not to the image, returning a `FormatError` for an image beyond the limits of its level and, where an `int` is 32 bits, the `UnsupportedError` of `jpegxl.Decode` for an image of more samples than an `int` counts. A file of a few dozen bytes can declare an image of 2<sup>28</sup> pixels, and a container of level 10 far more.

The size that `jpegxl.DecodeConfig` reports does not bound what `jpegxl.Decode` decodes. A still image may be composited from up to 65536 frames, each of which may be larger than the image, up to the largest size of the level, so a few bytes for each frame can cost as much as many images of that size, as they can in libjxl's decoder. `jpegxl.Decode` returns an `UnsupportedError` past 65536 frames and for more than one LF frame of a level before the frame that uses it, and `FramePixels` from `jpegxl.DecodeAllConfig` counts the rest.

An animation is bounded in the same way: `jpegxl.DecodeAll` returns an `UnsupportedError` past 65536 frames in all, layers and frames that are not displayed included, and returns each displayed frame as an image of the size of the image, each of which `FramePixels` counts, since every frame counts at least the size of the image. It decodes one frame at a time, keeping the frames it returns, the reference slots and the LF images that later frames use.

`jpegxl.DecodeAllConfig` reads what `jpegxl.DecodeConfig` reads, and then the header and table of contents of each frame up to the last, skipping the sections by the sizes that the table gives without keeping them. It returns the errors that `jpegxl.Decode` and `jpegxl.DecodeAll` return for those headers, and `io.ErrUnexpectedEOF` for a codestream that ends before the last section, and allocates in proportion to the headers and the tables of contents, whatever the size of the frames. It reads no box after the codestream, so `jpegxl.DecodeAll` can still fail on the metadata of a file that it reads, as on a section that only decoding finds malformed. Its `FramePixels` counts the pixels of the frames that `jpegxl.Decode` and `jpegxl.DecodeAll` decode, each frame at the larger of its upsampled size and the size of the image, onto which it is composited, so that it bounds what they do. `jpegxl.DecodeHDRConfig` reads and allocates what `jpegxl.DecodeAllConfig` does, and counts the frames of `jpegxl.DecodeHDR` in the `FramePixels` of `HDRConfig` in the same way.

Decoding the files that `cjxl` and `jpegxl.Encode` write from the corpus, lossy and lossless, of 8 and 16 bits, and still images of several frames and animations, from the conformance suite and from the tests, with frames larger than the image and many small ones, allocates at most 160 bytes for each pixel of `FramePixels` and 1 MiB besides twice the file, with `jpegxl.Decode` and with `jpegxl.DecodeAll` alike, and so does decoding with `jpegxl.DecodeHDR` those files, and the files that `cjxl` writes of the corpus as 32-bit floating-point and as 16-bit PQ samples, for each pixel of `FramePixels` from `jpegxl.DecodeHDRConfig`, which the interop tests check; that is a measure of those files rather than a bound for every file, and the package documentation gives the budget that its example uses. A caller decoding untrusted input therefore limits the bytes it reads and checks `FramePixels` from `jpegxl.DecodeAllConfig` against its budget at that rate before calling `jpegxl.Decode` or `jpegxl.DecodeAll`, giving it the bytes that `jpegxl.DecodeAllConfig` read, which are about the file, as the package example shows, and `FramePixels` from `jpegxl.DecodeHDRConfig` before calling `jpegxl.DecodeHDR`.

The embedded ICC profile, which a few bytes of entropy-coded stream can expand, is bounded at 16 MiB as the other metadata is, and so are the Exif and XMP of a `brob` box, whose decompression stops at that bound.

`jpegxl.Encode` rejects a nil image or one of no pixels with a `FormatError`, and one beyond level 5 with an `UnsupportedError`, before it allocates anything, and takes time and memory in proportion to the pixels of the image.

`jpegxl.EncodeAll` checks every frame and its size in the same way before it reads a pixel, and takes time in proportion to the pixels of all of them. It reads each frame twice, once to choose the colour form of the image header and once to code it, holds the samples of the frame it codes and of the frame before it, to which it compares them, and holds the codestream of the whole animation until it writes the file.

`jpegxl.RecompressJPEG` takes untrusted input like `Decode`. It reads a JPEG file of at most 1 GiB, of an image of at most 2<sup>28</sup> pixels, the size that level 5 allows, and returns an `UnsupportedError` for a larger file once it has read 1 GiB of it, and for a larger image once it has read the frame header, before it allocates the coefficients. It keeps the file in memory and, for the photograph of the corpus tiled to 3000 × 2248 pixels without chroma subsampling, holds about 22 bytes per pixel at once besides it, so a caller that recompresses untrusted files limits the bytes it reads and checks the size that `image/jpeg.DecodeConfig` reports against its budget first, as the package example shows.

`jpegxl.ReconstructJPEG` takes untrusted input like `Decode`, and is bounded as it is: it reads the file to its end and keeps it in memory, returns an `UnsupportedError` for an ICC profile of more than 16 MiB, and reconstructs a frame no larger than the image that `jpegxl.DecodeConfig` reports, and no larger than 65535 pixels on a side. It keeps the quantised coefficients of the frame, 2 bytes each, and the JPEG file, which it writes only once it is whole. Reconstructing the JPEG files of the tests, from the files that `cjxl` and `jpegxl.RecompressJPEG` write, allocates at most 32 bytes per pixel and 1 MiB besides twice the file, which the interop tests check, and the photograph of the corpus tiled to 3000 × 2248 pixels without chroma subsampling about 24 bytes per pixel, so a caller that reconstructs untrusted files limits the bytes it reads and checks the size from `jpegxl.DecodeConfig` against its budget first, as the package example shows.

### Concurrency and cancellation

The packages keep no mutable state, so `Decode`, `DecodeConfig`, `DecodeAll`, `DecodeAllConfig`, `Encode` and `EncodeAll`, in every package, `jpegxl.RecompressJPEG`, `jpegxl.ReconstructJPEG`, `avif.DecodeGainMap` and `avif.EncodeGainMap` may run in any number of goroutines at once, each with its own reader or writer. `ultrahdr.Image.HDR`, `ultrahdr.GenerateGainMap`, `ultrahdr.EncodeAll`, `avif.GainMapImage.HDR`, `avif.GenerateGainMap` and `avif.EncodeGainMap` only read the `Image`, `GainMapImage` and `LinearImage` they are given, so several goroutines may call them on the same ones as long as none of them changes them.

The AV1 encoder that `avif.Encode`, `avif.EncodeAll`, `avif.EncodeHDR` and `avif.EncodeGainMap` use searches in up to `GOMAXPROCS` goroutines besides the one that calls it, or up to `avif.Options.MaxGoroutines` if that is fewer, and writes the same bytes whatever their number. It runs in fewer when the image is small, as the AVIF results under Compression describe, and each goroutine holds about 2 MiB of scratch space while the encode runs.

The AV1 decoder that `avif.Decode` uses decodes the tiles of a frame in up to `GOMAXPROCS` goroutines, and in no more than the frame has tiles, and returns the same image, or the same error, whatever their number. A frame of one tile, which is what the AV1 encoder writes for any image up to 4096 samples wide and 4096 × 2304 samples in area, decodes in the goroutine that calls it. Each goroutine holds about 90 KiB of scratch space, and contexts in proportion to the width and height of the frame, from one tile to the next, so that the memory a decode holds does not grow with the number of tiles.

Every other encoder and decoder runs in the goroutine that calls it.

A server that encodes many images at once bounds how many encodes run, as it bounds decodes, and the Go scheduler shares the cores among their goroutines. Bounding AVIF encodes to K does not bound them to K cores, since each may search in up to `GOMAXPROCS` goroutines, so such a server also sets `MaxGoroutines` to keep each encode to fewer goroutines, and so to fewer cores and less scratch space, without lowering `GOMAXPROCS` for the whole program. When every core is already busy with other encodes, searching one image in several goroutines adds no throughput, only the synchronisation of the wavefront and its scratch space, and `MaxGoroutines` 1 keeps each encode to the goroutine that calls it. The option plays the part of libavif's `maxThreads` and `avifenc`'s `-j`.

As in `image/jpeg` and `image/png`, they take no context. A reader that returns an error stops `Decode` or `DecodeAll` while it is reading, but not once it is decoding, so a server bounds how many decodes run at once rather than relying on cancellation. `ultrahdr.DecodeAll`, `avif.Decode`, `avif.DecodeGainMap` and `jpegxl.Decode` read their input to the end before they decode an image, so such a reader stops them before they decode anything, and `ultrahdr.Image.HDR`, `ultrahdr.GenerateGainMap`, `avif.GainMapImage.HDR` and `avif.GenerateGainMap` run to their end once called. `ultrahdr.EncodeAll` and `avif.EncodeGainMap` compress both images before they write the file, so an error from their writer does not stop them early.

`Canvases` is an iterator, so a caller stops it between frames by leaving its loop. It only reads the `Animation`, so several goroutines may call it on the same `Animation` as long as none of them changes it.

## License

[MIT](LICENSE). The MIT License grants no patent rights; see [PATENTS.md](PATENTS.md) for the patent terms that apply to WebP, AV1, APNG, HDR PNG, HDR gain maps and Ultra HDR, and [THIRD_PARTY.md](THIRD_PARTY.md) for the provenance of third-party code and assets.

The static dictionary and the other tables of RFC 7932 in `internal/brotli`, which the `jpegxl` package uses, are Code Components of the RFC, which the IETF Trust licenses under the Revised BSD License; a binary that includes the `jpegxl` package reproduces the notice that `internal/brotli/doc.go` carries in its legal notices, as that licence requires, and [THIRD_PARTY.md](THIRD_PARTY.md) records their origin.

This product includes Gain Map technology under license by Adobe. The `ultrahdr` package, the gain map functions of the `avif` package and the HDR gain map code under `internal/gainmap` that they use carry the notice that Adobe's Gain Map Specification Patent License requires.
