# How to Contribute

manael.org/x/image welcomes your contribution!

## Development environment

The repository includes a Dev Container (`.devcontainer/devcontainer.json`) with Go and golangci-lint. Outside it, install a supported Go release (1.26 or 1.27) and [golangci-lint](https://golangci-lint.run/):

```console
$ go mod download
```

## Run test

Tests run with cgo disabled, as in CI:

```console
$ CGO_ENABLED=0 go test -v ./...
```

CI also runs the tests with the race detector, on macOS, where it needs no cgo. On Linux it does, so run it there with cgo enabled:

```console
$ CGO_ENABLED=1 go test -race ./...
```

Before opening a pull request, also run:

```console
$ go vet ./...
$ golangci-lint run
```

## Fuzzing

Every decoder has a fuzz target that feeds it arbitrary bytes, and every encoder one that feeds it arbitrary images, checking that it returns a documented error or a correct result and never panics. Without `-fuzz`, `go test` runs each target on its seed corpus and on the files under the package's `testdata/fuzz`, so a short run of one target is:

```console
$ go test -run '^$' -fuzz '^FuzzDecode$' -fuzztime 5m ./webp/
```

When the fuzzer finds a failure, it writes the input to `testdata/fuzz/<target>/` in the package. Commit that file with the fix, so that every later `go test` checks it as a regression test; do the same for an input that took too long or allocated too much, together with the change that bounds it.

The [Fuzz workflow](.github/workflows/fuzz.yml) runs every `Fuzz` function that [`scripts/fuzz-targets.sh`](scripts/fuzz-targets.sh) finds, for several minutes each, once a day and on demand, and keeps the failing input as an artifact.

## Interoperability tests and benchmarks

`internal/interop` checks the codecs against the reference implementations:

- libwebp's `cwebp`, `dwebp`, `img2webp`, `webpmux` and `anim_dump`
- libavif's `avifenc`, `avifdec` and `avifgainmaputil`
- libjxl's `cjxl`, `djxl` and `jxlinfo`
- libultrahdr's `ultrahdr_app`
- FFmpeg's `ffmpeg`

Files encoded by the reference encoders are decoded by the Go decoders and compared with the reference decoder's output, and files from the Go encoders are decoded by the reference decoders. Lossless output must match exactly. Lossy output against its source must reach PSNR and SSIM floors that catch gross errors rather than measure compression.

### WebP checks

Lossy WebP output is compared as decoded Y, U and V planes, which RFC 6386 defines exactly.

Animated WebP from `img2webp`, and assembled by `webpmux`, is decoded frame by frame against `dwebp` on the frames that `webpmux` extracts, and its canvases are compared with those of `anim_dump`; animated WebP from `EncodeAll` is checked the same way, its frames against the source frames and the canvases of `anim_dump` against the source canvases.

### APNG checks

APNG is checked against FFmpeg's `apng` demuxer and decoder, which composite each frame onto the output buffer. The canvases that `png.DecodeAll` assembles are compared with FFmpeg's output buffers on these files:

- The files that FFmpeg's `apng` encoder writes from the canvases of the animated sequences, in every colour type and bit depth it writes, which must also give back those canvases exactly.
- The fixtures of the `png` tests, which `internal/pngtest` writes and which cover what that encoder does not write, such as bit depths under 8, `tRNS`, Adam7 interlacing, a default image outside the animation and `APNG_DISPOSE_OP_PREVIOUS`.
- The files that `png.EncodeAll` writes in every colour type and bit depth it chooses, where FFmpeg's output buffers must be the reference assembly of `internal/imagetest`.

FFmpeg computes OVER onto a translucent pixel with a rounded alpha, which the tests allow for as `internal/interop/apng_test.go` derives, and departs from the specification in the cases that the same file lists, where its output is compared up to the frame it gets wrong.

### AVIF and AV1 checks

AVIF decoding is checked on the files that `avifenc` writes from every corpus image at 8, 10 and 12 bits, in 4:2:0, 4:2:2, 4:4:4 and monochrome, by each matrix that `ycbcr.ToImage` converts with in both ranges, the identity matrix of 4:4:4 among them, with straight and premultiplied alpha, with film grain and with four tiles, and on the files under `avif/testdata`. `avif.Decode` must return exactly the image that `ycbcr.ToImage` converts the planes that `avifdec` writes as Y4M to, of the same type and with the same pixels, since the AV1 specification defines the decoded samples bit for bit, and `avif.DecodeConfig` its colour model and size, and `avif.DecodeFrameConfig` the size of the planes. For the lossless files that `avifenc` writes in 4:4:4 by the identity matrix, `avif.Decode` must return exactly the source image as well.

The transformative properties are checked on the files that `avifenc` writes from every corpus image in 8-bit 4:2:0 and 4:2:2 with `--crop` at the top left, with each `--irot` and `--imir`, and with all three, and in 10-bit 4:2:0, 12-bit 4:2:2, 8-bit 4:4:4 and 8-bit monochrome with some of them. `avifdec` applies the properties when it writes PNG but not Y4M, so a plain model of them is checked first against `avifdec`: the PNG file that `avifdec` writes for each file must be the one it writes for the file without its properties, transformed as the model transforms it. `avif.Decode` must then return the image that `ycbcr.ToImage` converts the Y4M planes to, transformed as the model transforms it, of the same type, with the subsampling ratio that the model gives: subsampled along the axes of the image that the subsampled axes of the frame become, so 4:2:2 rotated by 90 degrees in 4:4:0, and in 4:4:4 exactly where the model finds subsampled chroma unaligned. A crop that `avifenc` writes at another origin must return a `FormatError`, as AVIF Section 2.2.3 requires without the un-cropped image in the file. `avifdec` takes a `clap` property of the whole image to be invalid and then applies none of the properties, so no crop is checked that leaves the image whole.

AVIF image sequences are checked on the files that `avifenc` writes from the canvases of every sequence of the corpus, at 8 bits in 4:2:0 with a key frame every two frames, durations in milliseconds and a repetition count of 2, at 10 bits in 4:2:0 premultiplied, repeated without end, and in monochrome, played once, and on the sequences under `avif/testdata`. Every frame that `avif.DecodeAll` returns must be the image that `ycbcr.ToImage` converts the planes that `avifdec --index all` decodes to, with the alpha planes that it decodes from the samples of the alpha track wrapped in a sequence of their own, since Y4M carries no alpha, and the durations and loop count must be those that `avifdec --info` reports, while `avif.Decode` and `avif.DecodeConfig` must return an `UnsupportedError`.

HDR AVIF decoding is checked on the files that `avifenc` writes from every corpus image, with alpha where it has it, with the PQ and HLG transfer characteristics and the BT.2100 primaries at 10 bits with a content light level, at 8 bits, in monochrome and in the limited range, with PQ and the BT.709 primaries, and with the Display P3 primaries and the sRGB transfer function in the limited range, and on the files under `avif/testdata`. `avif.DecodeHDR` must return the image that `ycbcr.ToHDRImage` converts the planes that `avifdec` writes as Y4M to, or for a file that `avif.Decode` reads the image that it returns, and the code points, range, content light level and ICC profile that `avifdec --info` reports, while `avif.Decode` must return an `UnsupportedError` for PQ and HLG. `avifenc` writes no `mdcv` property, so the mastering display is checked only by the tests of the `avif` package and `internal/heif`, on files that `internal/heif` writes.

AVIF encoding is checked on the files that `avif.Encode` writes from every corpus image at qualities 1, 50, 75 and 100: `avifdec` must read each with the image's alpha, rounded to 8 bits, exactly, and from quality 50 with its colour above a PSNR floor, and at quality 100, where the frames are lossless, must return the Y′CbCr planes that `internal/ycbcr` converts the image to.

AVIF image sequences that `avif.EncodeAll` writes are checked on the canvases of every sequence of the corpus, as they are, as the 16-bit versions that `imagetest.Deep` makes, which it codes at 10 bits, and as greyscale frames, which it codes in monochrome, played once, repeated without end and repeated three times: they are checked as the sequences that `avifenc` writes are, every frame that `avif.DecodeAll` returns against the planes that `avifdec --index all` decodes, and the durations and loop count against those that `avifdec --info` reports, which must be those given.

The sequences that `avifenc` writes, with frames that are not key frames, are also read with `internal/heif` and written again with their first frame as the image items, which `avifdec` must decode to the same frames, durations and repeat count.

The 10-bit files that `avif.Encode` writes are checked on the 16-bit versions of the corpus images that `imagetest.Deep` makes, at the same qualities: `avifdec` must write 10-bit planes, which `ycbcr.ToImage` must convert, with those of the alpha image, to exactly the image that `avif.Decode` returns, and at quality 100 the planes that `ycbcr.ToPlanes` converts the image to.

The HDR files that `avif.EncodeHDR` writes are checked on the same 16-bit images at qualities 75 and 100, in BT.2100 PQ with a mastering display and a content light level, BT.2100 HLG, BT.709 PQ and Display P3 with the sRGB transfer function: `avifdec --info` must report the colour description and content light level of the file, `avif.DecodeHDR` must return the colour description given and exactly the image that `ycbcr.ToHDRImage` converts the planes that `avifdec` writes to, and at quality 100 those planes must be the ones that `ycbcr.ToPlanes` converts the image to at 10 bits by the matrix that `EncodeHDR` writes.

The AV1 encoder is checked on the frames that `av1.Encode` writes from every opaque corpus image converted to 8-bit planes, and `av1.EncodePlanes` from the same images converted to 10-bit planes, in 4:2:0 and monochrome, and from a frame wide enough for two tile columns, at `base_q_idx` 0, 40, 128 and 200: the planes that `avifdec` decodes must equal the encoder's reconstruction exactly, at `base_q_idx` 0 the planes encoded, and otherwise reach floors of quality against them.

The ICC profile, Exif and XMP that `avif.Encode` writes are checked on an opaque corpus image and one with alpha, with each kind of metadata and all three: `avifdec` must report unspecified colour primaries and transfer characteristics for a file with an ICC profile and sRGB for one without, and read the metadata byte for byte, as it writes it into the APP segments of a JPEG file, since libpng rejects the test profile, which has no ICC header. The pixels it decodes without the profile must be those it decodes from the file without metadata.

The AV1 Main, High and Professional profile streams of the [Argon conformance suite](https://aomedia.org/av1-video-decoder-verification-tool/), AOMedia's conformance streams for AV1, those of its `core`, `core_special`, `not_annexb`, `not_annexb_special` and `stress` sets of each profile, `profile0_*` to `profile2_*`, and of its `profile_switching` set, must each split into OBUs, in the length delimited format of Annex B or the low overhead format of Section 5 as its set says, with sequence headers that `internal/av1` reads as the `seq_profile` of the set, or as more than one for `profile_switching`, and come with their reference MD5.

Every frame header of each Argon stream, those of inter and switch frames included, is parsed in order against the state of the reference frames that the frames before it leave, and must end where its trailing bits or its tile group starts. The headers must reach every part of the syntax of inter and switch frames: switch frames, `show_existing_frame`, the references signalled in short, `frame_size_with_refs()`, frames smaller than the sequence's maximum, superres, `ref_order_hint`, frame ids, a primary reference frame, segmentation features kept from it, skip mode, each type of global motion, and film grain parameters loaded from a reference frame.

Each Argon stream is decoded temporal unit by temporal unit, with the reference frames kept between its frames, and every frame it shows, written as `aomdec --all-layers --rawvideo` writes it, must hash to that MD5. Every stream must match: the decoder decodes every tool of the Professional profile, and with it of the Main and High profiles, and frames up to the limits of level 6.3, which the stress streams reach. `TestAV1DecodeArgon` decodes the streams of the Main profile, `TestAV1DecodeArgonHigh` those of the High profile, and `TestAV1DecodeArgonProfessional` those of the Professional profile and of `profile_switching`, so that CI can run them apart.

`TestAV1DecodeArgonMemory` decodes the first temporal unit of each stream of those sets that starts with a shown key frame, as `av1.ParseImage` parses the AV1 data of an AVIF image, one at a time in one goroutine, and checks what `av1.Image.Decode` allocates against the bound its documentation states for the subsampling of the frame, which the unit tests check only on the 4:2:0 and monochrome frames that the encoder writes.

A stress stream holds frames of up to 8192 × 4352 samples, and its decoder up to about 1.4 GB while it decodes a 4:2:0 stream and 2.6 GB a 4:4:4 one, so no more than four of them decode at once, which leaves room on a CI runner of 16 GB. They take hours of processor time, so `TestAV1DecodeArgonStress` decodes the stress streams of the Main profile, and `TestAV1DecodeArgonStressHigh` and `TestAV1DecodeArgonStressProfessional` those of the High and Professional profiles, and CI decodes each in several jobs, four, six and seven of them, each the streams that `ARGON_STRESS_SHARD` selects. A stream of the High and Professional profiles takes up to 20 minutes on a CI runner on its own, so their jobs take about 20 minutes, under a timeout of 45.

The streams of the suite's `profile0_error`, `profile1_error` and `profile2_error` sets each break one requirement of bitstream conformance, so the specification defines no output for them and the suite gives them no MD5. Each is decoded temporal unit by temporal unit until the decoder returns an error, which must be a `FormatError` or an `UnsupportedError`: the decoder must not panic or fail to return on any of them.

The image sequences that `avifenc` writes from eight frames panned across a photograph of the corpus, with libaom's good quality usage at 8 and 10 bits and in monochrome, error resilient, without order hints and with film grain, are parsed and decoded in the same way. libaom writes the frames shown again, `ref_order_hint`, frame ids, primary reference frames, skip mode and global motion of rotation and zoom in them; avifenc passes it only the options that `aom_codec_set_option()` takes, which leave out the resize, superres and switch frame modes, so the Argon streams alone cover those.

The inter frames are decoded in full on the image sequences that `avifenc` writes from the same frames in 4:2:0 and monochrome at 8 and 10 bits, and in 4:2:0 at slower speeds, other qualities, of a still image, with tiles, with the adaptive quantization modes that code segment ids, with error resilient frames and without the CDF update, with libaom's options that leave out compound prediction, inter-intra prediction, OBMC and warped and global motion, which the sequences below check: `auto-alt-ref=0` for the frames that predict from frames shown later, which `lag-in-frames` would set but `aom_codec_set_option()` does not take, and `enable-onesided-comp`, `enable-obmc`, `enable-warped-motion`, `enable-global-motion` and `enable-interintra-comp` at 0, with `enable-ref-frame-mvs=1`, so that every frame but the error resilient ones takes motion vector candidates from those of its reference frames. Every frame must equal what `avifdec --index all` (dav1d) decodes.

Compound prediction is decoded on the image sequences that `avifenc` writes from twelve frames panned across the same photograph, in 4:2:0 and monochrome at 8 and 10 bits, and in 4:2:0 at slower speeds, other qualities and with tiles, with libaom's alternate reference frames, which predict from the frames shown after them, and with `enable-onesided-comp` and `enable-dist-wtd-comp` at 1, for compound blocks whose two reference frames are on one side of the frame and those weighted by their distances, but `enable-masked-comp`, `enable-obmc`, `enable-warped-motion`, `enable-global-motion` and `enable-interintra-comp` at 0. Every frame must equal what `avifdec --index all` decodes, and the sequences must reach every compound mode but `GLOBAL_GLOBALMV`, which libaom codes only with global motion, `COMPOUND_DISTANCE`, compound blocks on one side of the frame, and skip mode.

Masked compound prediction and inter-intra prediction are decoded on the same sequences again, with `enable-masked-comp`, `enable-diff-wtd-comp`, `enable-interinter-wedge`, `enable-interintra-comp`, `enable-smooth-interintra` and `enable-interintra-wedge` at 1. Every frame must equal what `avifdec --index all` decodes, and the sequences must reach `COMPOUND_WEDGE`, `COMPOUND_DIFFWTD`, every `interintra_mode` and `wedge_interintra`.

OBMC is decoded on the same sequences once more, with `enable-obmc` at 1 as well, at speed 3, the fastest at which libaom tries it, rather than 6. Every frame must equal what `avifdec --index all` decodes, and every sequence must reach blocks of `motion_mode` `OBMC`. libaom codes them with `use_obmc` only, since `enable-warped-motion` stays at 0 there, so the sequences below code them with `motion_mode` too.

Warped motion is decoded on the same sequences again, with `enable-warped-motion` and `enable-global-motion` at 1 as well, and on sequences of eight frames that zoom into the larger photograph of the corpus by 2% and turn by half a degree from one frame to the next, in 4:2:0 and monochrome at 8 and 10 bits, and in 4:2:0 at speed 6, quality 20 and with tiles. libaom finds global motion of rotation and zoom in those, and none in the smaller panned frames at speed 3. Every frame must equal what `avifdec --index all` decodes, and the sequences must reach blocks of `motion_mode` `LOCALWARP` that warp, blocks of `GLOBALMV` and `GLOBAL_GLOBALMV`, and blocks warped by global motion. libaom codes no `LOCALWARP` block whose `LocalValid` is 0 there, nor global motion of affine type, which the Argon streams code.

libaom codes neither `GLOBALMV` nor two different interpolation filters there, so sequences of eight frames panned across the corpus images are also written with the tile syntax, in 4:2:0 and monochrome at 8 and 10 bits and three qualities, lossless among them, with blocks, reference frames, modes, motion vectors and interpolation filters chosen at random, through frame headers that take turns with switchable and fixed interpolation filters, each precision of motion vectors, global motion, loop filter deltas, segmentation features and segment ids predicted from the frame before, three frames in four with `use_ref_frame_mvs`, three in four with compound prediction and skip mode where `skip_mode_params()` allows it, with every pair of reference frames that `read_ref_frames()` can code, every compound mode and every `compound_type`, inter-intra prediction of every `interintra_mode`, with a wedge and without, in one block in three that predicts from one reference frame where its size allows it, and motion vectors that differ from those predicted by up to 1024 units, so that the motion vectors projected from the reference frames move to other positions. Each is wrapped in an AVIF image sequence of one track, and every frame that `avifdec --index all` decodes, and that `internal/av1` decodes, must equal the reconstruction that writing it leaves.

Three frames in four of those sequences set `is_motion_mode_switchable`, and half of them `allow_warped_motion`, under which `read_motion_mode()` codes `motion_mode` rather than `use_obmc` where the find warp samples process finds samples; one block in two that predicts from one reference frame and can use OBMC uses it, or, half the time where `motion_mode` is coded, `LOCALWARP`. Blocks of `GLOBALMV` and `GLOBAL_GLOBALMV` from reference frames with global motion of rotation and zoom or of affine type are warped by it, in the frames without `force_integer_mv`. Every frame that `avifdec --index all` decodes must equal the reconstruction there too, and the sequences must reach blocks of `OBMC` coded both ways, blocks of `LOCALWARP` that warp, and blocks warped by global motion.

libaom writes inter frames of other sizes and with superres only under its `resize-mode` and `superres-mode`, settings of `aom_codec_enc_cfg` that `avifenc` cannot pass it, so the same sequences are written with the tile syntax again with reference frames of other sizes: before each frame shown, in the same temporal unit, a frame that is not shown, of a random size of at least half the frame's in each direction, and each of them, shown or not, coded with superres one time in three. libavif scales a frame of another size than its track to the track's size, so the frames shown are kept at the size of the sequence, and predict from frames smaller than them and from those of `UpscaledWidth`, and the frames not shown from frames larger than them; each frame `avifdec --index all` decodes, and that `internal/av1` decodes, must equal the reconstruction, with blocks predicted from reference frames of another scale among them.

With `auto-alt-ref=0`, libaom's frames predict only from frames before them, and the frames after them that its alternate reference frames would give come with compound prediction, so the same sequences are written with the tile syntax once more with reference frames after the frames shown: before each frame shown, in the same temporal unit, a frame that is not shown with an order hint 6 later, so that each frame shown has three frames after it among the seven before it, which it takes as its reference frames in a random order. The motion field estimation process then projects the motion vectors of `BWDREF_FRAME`, `ALTREF2_FRAME` and `ALTREF_FRAME` where they come after the frame, up to the limit of `MFMV_STACK_SIZE`, and each frame that `avifdec --index all` decodes, and that `internal/av1` decodes, must equal the reconstruction.

### Gain map checks

Gain map application is checked against `ultrahdr_app`, which assembles an Ultra HDR JPEG from a base image, a gain map and metadata, and decodes it to linear half floats. libultrahdr samples a smaller gain map with a different filter and takes its gains and the sRGB curve from 1024-entry tables, so each sample must lie in the interval that the specification's formula gives for the gain map samples around the pixel, within tolerances that `internal/interop/gainmap_test.go` derives from those differences.

Gain map generation is checked against the gain maps that `ultrahdr_app` generates from the same SDR and HDR renditions, at the size of the base image, single- and multi-channel. libultrahdr chooses the range of the gains in the same way but does not widen it to include a gain of 1.0, so each sample is compared as the gain it stands for, within the rounding of both and the error of the JPEG that `ultrahdr_app` stores the gain map in, as `internal/interop/gainmapgen_test.go` derives. A gain map that `Generate` makes with its default options is also applied by `ultrahdr_app` and checked as above.

### Ultra HDR checks

Ultra HDR decoding is checked on the files that `ultrahdr_app` assembles from a base JPEG, a gain map JPEG and metadata, with ISO 21496-1 metadata located by MPF: `ultrahdr.DecodeAll` must return the two images as `image/jpeg` decodes the JPEGs given to it and the metadata that `ultrahdr_app` reports, and the gain map it returns must reconstruct the HDR rendition of `ultrahdr_app` as above. Files with XMP metadata located by a GContainer directory, and with both kinds of metadata, are assembled by the tests and read by `ultrahdr_app`, which must report the metadata that `DecodeAll` returns.

Ultra HDR encoding is checked on the files that `ultrahdr.EncodeAll` writes from a gain map that `ultrahdr.GenerateGainMap` makes, single- and multi-channel, for each opaque corpus image and an HDR rendition made from it: `ultrahdr_app` must read each as an Ultra HDR file and report the metadata that `DecodeAll` returns, its libjpeg-turbo decoding of the primary image must match that of `image/jpeg` within a PSNR floor, and for a single-channel gain map its HDR rendition must be what the specification's formula gives for the gain map in the file, as above.

The Exif and XMP that `ultrahdr.EncodeAll` writes are checked on a corpus image with and without a gain map: `ultrahdr_app` must still read a file with a gain map as above, and `cwebp`, which reads the file with libjpeg, must read the Exif byte for byte and the XMP packet that the file holds, as `webpmux` extracts them from the WebP file it writes. That packet is the XMP as given without a gain map, and the one merged with the container's otherwise. `ultrahdr.DecodeAll` must return the Exif as given and the XMP as given, or with a gain map the caller's properties without the container's.

The Exif that `ultrahdr.DecodeAll` returns is checked on files that `ultrahdr_app` encodes from the SDR and HDR renditions of a corpus image with big- and little-endian Exif given to it: `DecodeAll` must return the Exif byte for byte, and no XMP, since libultrahdr writes none.

### Gain map AVIF checks

AVIF gain map decoding is checked on the files that `avifgainmaputil combine` writes from the SDR rendition of every opaque corpus image and an HDR rendition made from it, with 4:2:0, monochrome and 4:4:4 gain maps at the size of the base image and downscaled by 2 and 3, at 8, 10 and 12 bits, with the HDR rendition in BT.2100 primaries so that the gain map is applied in the colour space of the alternate rendition, and as grids where the image is large enough, and on the files `gainmap-*.avif` under `avif/testdata`, which also hold metadata that `avifgainmaputil convert` takes from an Ultra HDR JPEG file.

`avif.DecodeGainMap` must return the base image that `avif.Decode` returns, the gain map that `ycbcr.ToImage` converts the planes that `avifgainmaputil extractgainmap` writes to, and the metadata that `avifgainmaputil printmetadata` prints. libavif 1.4.2 prints the values of the red channel for all three channels, so only those are compared. A file whose HDR rendition is nowhere brighter than SDR white gets equal headrooms, which libavif writes but never applies, and `DecodeGainMap` must return it without its gain map and with a `FormatError` in `GainMapError`.

`GainMapImage.HDR` is checked against `avifgainmaputil tonemap` at half the HDR headroom and at all of it, which writes the rendition as 12-bit PQ in the primaries the gain map was applied in. libavif converts the base image and the gain map to RGB through libyuv, with chroma that libyuv interpolates, scales a smaller gain map to the size of the base image with libyuv, and computes in float32, so each sample of both must lie in the interval that the formula of the Ultra HDR specification gives for the base and gain map samples around the pixel. The interval is widened by 1.5 code values of the base image and of the gain map, for libyuv's fixed-point conversion, by 10<sup>-4</sup> of the result, for float32, and by half a 12-bit PQ code value, for the rounding of the output, as `internal/interop/avifgainmapdec_test.go` derives. The intervals around a downscaled gain map are wide where the gain map changes fast, so the largest difference is logged.

AVIF gain map encoding is checked on the files that `avif.EncodeGainMap` writes, at quality 95 for both images, from the gain map that `avif.GenerateGainMap` makes, single- and multi-channel, for each opaque corpus image and an HDR rendition made from it. `avifdec`, which does not apply a gain map, must decode the primary image to exactly the Y′CbCr planes of the image that `avif.Decode` returns, since the AV1 specification defines the decoded samples bit for bit, and report its colour description; `avifgainmaputil` must extract, print and apply the gain map and metadata of each file as the decoding checks above require; and the HDR rendition that `GainMapImage.HDR` reconstructs must be within half a stop of the one the file was generated from, on average, as for Ultra HDR.

Converting an Ultra HDR JPEG file to AVIF is checked against `avifgainmaputil convert`, on the files that `ultrahdr.EncodeAll` writes from each opaque corpus image as above, single- and multi-channel, which `ultrahdr.DecodeAll` reads and `avif.EncodeGainMap` writes with the colour descriptions that `convert` gives: the base image in sRGB with the primaries of the JPEG file and the alternate rendition in those primaries with the transfer characteristics of PQ. `convert` writes them at quality 95 too, and both AVIF files must have the same colour primaries and transfer characteristics, metadata within 10<sup>-9</sup> of each other, since both come to the same fractions, base images and gain maps with a PSNR of at least 35 dB against those that `image/jpeg` decodes from the JPEG file, which `convert` decodes with libjpeg-turbo, and an HDR rendition no more than 0.02 stops further from that of the JPEG file than that of `convert`'s file, on average, as `internal/interop/avifgainmapenc_test.go` derives.

`convert` reads the hdrgm XMP of the JPEG file with libxml2, which the prebuilt `avifgainmaputil` of the libavif release is built without, so with it the comparison above is skipped. The same comparison is made wherever the tests run between `avif/testdata/gainmap-ultrahdr.avif`, which `convert` wrote from `uhdr-xmp.jpg` at quality 60, and the file that `avif.EncodeGainMap` writes from `uhdr-xmp.jpg`, written again as THIRD_PARTY.md describes and checked against its SHA-256, at the same quality and without its ICC profile, as `--ignore-profile` leaves it out.

### HDR PNG checks

HDR PNG decoding is checked on the files that FFmpeg's `png` encoder writes from raw frames of corpus images, in every colour type and bit depth it writes, each with the `cICP` or `sRGB` chunk of BT.2100 PQ and HLG, BT.709 PQ, Display P3, sRGB and narrow-range PQ: `png.DecodeHDR` must return the raw frame, as FFmpeg decodes it too, and the colour chunk FFmpeg was asked for.

The precedence of the colour chunks is checked against FFmpeg's `png` decoder, which takes the colour space from the same chunk and writes that one alone: `Color.Space` must return the same for a file with several colour chunks as for the file FFmpeg writes from it.

`cLLI` is read from the chunk FFmpeg writes from the one it reads; `mDCV` is not, because FFmpeg 9.1 writes its chromaticities at the wrong offsets.

The 16-bit PNG files that `avifdec` writes from AVIF files with BT.2100 PQ and HLG, Display P3 and sRGB code points must carry them in a `cICP` chunk, and decode to the samples FFmpeg decodes.

HDR PNG encoding is checked on the files that `png.EncodeHDR` writes from corpus images as 8- and 16-bit greyscale and truecolour, with each of those colour descriptions and a `cLLI` chunk, and from the PQ and HLG images that `LinearImage.PQImage` and `HLGImage` make in each of their primaries: FFmpeg must decode the samples that `png.DecodeHDR` returns, and write back from what it read the same `cICP` or `sRGB` chunk and light levels.

### JPEG XL checks

JPEG XL parsing is checked against `jxlinfo -v`, which prints what libjxl's decoder reads of a file: the container, the headers and the frames that `internal/jxlcontainer` and `internal/jxl` read must print as it prints them. The files are these:

- The files that `cjxl` writes from the corpus:
  - lossless and lossy, VarDCT and Modular
  - as a naked codestream and in the container
  - with Exif, XMP and JUMBF boxes, compressed and not, around a codestream that `cjxl` then splits across `jxlp` boxes
  - at level 10
  - with an intensity target
  - progressive and with their groups in centre-first order, whose tables of contents are permuted
  - with an LF frame and upsampled
  - from PNG files whose colour chunks `cjxl` keeps as an enumerated colour encoding
  - from PPM files with the ICC profiles that `djxl` writes for those colour encodings, which `cjxl` embeds
- The bitstreams of the [libjxl conformance suite](https://github.com/libjxl/conformance), whose headers must also match the reference values of each test case.

An embedded ICC profile, which is entropy coded, must be the one that `djxl` writes as the profile of the original image, the one given to `cjxl`, and in a conformance file that is not XYB encoded, the profile of the reference values.

A file of version 1 whose `jxlp` boxes `cjxl` writes out of order must give an `UnsupportedError` instead, as the packages document, and what was read before it is still compared. So must an animation given to `jpegxl.Decode` and `jxl.Decode`, which decode still images; the frames, durations and loop count that `jpegxl.DecodeAll` returns must match those of the reference values.

The files that `jxlcontainer.Write` writes from `cjxl`'s codestreams, with a level, metadata boxes, and the codestream whole and split into `jxlp` boxes, must be listed by `jxlinfo` as written and decoded by `djxl` to the pixels it decodes from the codestream alone.

The entropy encoder of `internal/jxl` is checked before an image encoder exists by the codestreams that `jxl.ReplaceICC` and `jxl.PermuteSections` write from `cjxl`'s: with the ICC profiles above written again, and with the sections of each frame of progressive and Modular files of several groups in a random order, reversed and in order, behind tables of contents that it writes. `jxlinfo` must read each as the Go packages read it, and `djxl` must decode the profile given and the pixels it decodes from `cjxl`'s codestream.

The channels of Modular frames are checked on the lossless frames that `cjxl` writes without transforms, in groups of 1024 × 1024, from the corpus images that fit one: greyscale, RGB and with alpha, in 8 bits and in 16 with low bits that vary, with each predictor, the mixtures of predictors that `cjxl` chooses from, the properties of earlier channels, no MA tree and efforts 3, 7 and 9. `jxl.DecodeModular` must decode the samples given to `cjxl`, the colour of transparent pixels included.

The transforms of Modular frames are checked on the lossless frames that `cjxl` writes from the same images with each of the 41 RCTs (`-C`) on the 8-bit colour images of at most 128 × 128 pixels, with a palette of every channel or of every channel but alpha, with palettes of single channels (`-X`), with the transforms that `cjxl` chooses itself at efforts 3, 7 and 9, and with squeeze (`-R 1`), with and without its RCT: `jxl.DecodeModular` must again decode the samples given to `cjxl`.

Lossy palettes (`--modular_lossy_palette`), whose delta entries are added to a prediction, are checked on the frames that `cjxl` writes with the implicit palette alone and with up to 1024 colours: the samples that `jxl.DecodeModular` decodes, clamped to the range of the bit depth, must be those that `djxl` decodes.

Frames of several groups and passes are checked on the lossless frames that `cjxl` writes from the corpus images larger than a group of 128 × 128, in 8 and 16 bits, and from an image of 2049 × 1187 that the tests make by repeating the photograph of the corpus in mirror image, which spans several LF groups: in groups of 128 to 1024 (`-g`), with the transforms that `cjxl` chooses, with their groups in centre-first order from the bottom right corner, which permutes the table of contents, with squeeze (`-R 1`), progressive in passes (`-p`), and with the palettes of a group (`-Y`), which libjxl's encoder applies only to frames of several groups, with and without the other transforms: `jxl.DecodeModular` must decode the samples given to `cjxl`.

Still images are decoded to their samples by `jxl.Decode`, which must return the samples given to `cjxl` and those that `djxl` writes as a NumPy array of its floating-point samples, each integer sample of at most 16 bits converted from it as libjxl rounds it into a 16-bit buffer and every other sample equal to it bit for bit, on these files:

- The files that `cjxl` writes losslessly from the corpus images, greyscale, RGB and with alpha, in 8 bits and in 16 with low bits that vary, by default and at effort 1.
- The files that `cjxl` writes from the images with alpha with the alpha channel downsampled by 2, 4 and 8 (`--ec_resampling`), which the decoder upsamples as `djxl` does on the processors that the tests run on.
- The files that `cjxl` writes losslessly from the corpus images of at most 512 pixels across with the colour channels downsampled by 2, 4 and 8 (`--resampling`) and the alpha channel by as much, which the decoder upsamples as it upsamples alpha; `jpegxl.Decode` must return the samples of `djxl` from them too.
- The files that `cjxl` writes losslessly from PFM files of 32-bit floating-point samples.

On the Modular bitstreams of the conformance suite that `jxl.Decode` decodes, of 8, 9 and 12 bits, with alpha, with a lossy palette and with restoration filters, and of floating-point samples, its samples must also match the reference image of the test case, except for the colour of transparent pixels, which the reference images set to 0; on the bitstreams that it decodes in neither this way nor the lossy one below, it must return an `UnsupportedError`.

Still images of several frames are checked on the bitstreams of layers of the conformance suite (`blendmodes`, `blendmodes_5`, `mul_no_extra_channels`, `sunset_logo` and `patches_lossless`): `jxl.Decode` must decode the samples that `djxl` decodes and that the reference image of the test case holds. They are also checked on the codestreams that `jxl.EncodeLayers` writes of frames of 8-bit RGB with alpha, straight and premultiplied, and of 12-bit greyscale with alpha. The frames are blended by each mode, clamped or not, by different modes and onto different reference slots for the colour and the alpha, and cropped inside the image, across its edges, larger than it, in several groups, and outside it. Among them are ReferenceOnly frames, empty slots, frames kept as they are blended and frames kept before their colour transform. `jxl.Decode` must decode the samples that `djxl` decodes, and must return a `FormatError` for the frames blended onto slots that `djxl` refuses to blend onto, which `djxl` must fail to decode.

Modular frames in YCbCr are checked on the codestreams that `jxl.EncodeLayers` writes of lossless frames of 8-bit RGB with alpha at each chroma subsampling, 4:4:4, 4:2:0, 4:2:2 and 4:4:0, in one group and in several, and with the restoration filters, and of 8-bit greyscale and 16-bit RGB. `jxl.DecodeFloat` must decode the samples that `djxl` decodes within 10^-6, which the rounding of float32 and libjxl's fused multiply-adds leave, and `jxl.Decode` and `jpegxl.Decode` them rounded.

CMYK images are checked on the codestreams that `jxl.EncodeModular` and `jxl.EncodeLayers` write with the ICC profile of the conformance case `cmyk_layers` and a black extra channel: of 5, 8 and 16 bits, in several groups, with another extra channel before the black one, in each orientation, and of two layers. `jpegxl.Decode` must return the colour and black samples that `djxl` writes to a PAM file, scaled to 8 bits and inverted, and must return an `UnsupportedError` for `cmyk_layers` itself, which has an alpha channel.

Spot colour channels are checked on the conformance case `spot`, of 16 bits with alpha, two spot colours and a cropped layer, whose reference image holds the colour before spot colours are rendered, so the tests render them into it as `djxl` renders them by default; `jxl.Decode` must match it and the samples that `djxl` decodes, and `jpegxl.Decode` the colour and alpha that `djxl` decodes. They are also checked on the codestreams that `jxl.EncodeModular` and `jxl.EncodeLayers` write with one and with several spot colours, of 8 and 16 bits, greyscale, with alpha, of colours and solidities outside 0 to 1, subsampled, in several groups and of two layers, which must match `djxl` exactly; on the lossy files that `cjxl` writes of PAM files with spot colour channels, whose colours `jxl.RewriteHeaders` sets, which libjxl renders into linear light; and on a lossy animation that `jpegxl.EncodeAll` writes with alpha, which `jxl.RewriteHeaders` makes a spot colour channel, whose frames are blended and kept after their colour transform. The lossy ones must match `djxl` within the tolerance of lossy files.

Patches are checked on the conformance cases `patches_lossless` and `bike`, above, and on the files that `cjxl` writes of images of squares of 12 × 12 pixels cut from corpus images and stamped again and again onto a flat background, greyscale, RGB and with alpha, in 8 and 16 bits, which it codes with patches drawn from a reference-only frame: lossless, at effort 9 and upsampled by 2, and lossy, VarDCT and Modular, upsampled and with an LF frame. `jxl.Decode` must decode the samples that `djxl` decodes, exactly from a lossless file and within the tolerance of lossy files otherwise, and `jpegxl.Decode` must return them too, the colour of a lossy file within 1. They are also checked on the codestreams that `jxl.EncodeLayers` writes of lossless frames that draw patches by each blend mode, clamped and not, with the colour and the extra channels blended differently, overlapping and reaching the edge of the frame, from two slots, onto a layer that is blended and kept, and from a frame drawn onto by patches itself, which `jxl.Decode` must decode as `djxl` does, sample for sample; patches from an empty slot, from a frame kept after its colour transform, and outside the frame of the slot or the frame drawn onto must give a `FormatError`, and `djxl` must refuse them.

Animations are checked on the animations of the conformance suite (`animation_icos4d`, `animation_icos4d_5`, `animation_newtons_cradle`, `animation_spline` and `animation_spline_5`): each frame that `jpegxl.DecodeAll` returns must match the frame of the reference image of the test case, within its peak error, and the frame that `djxl` decodes, exactly when the file is lossless, with its duration and the loop count of the test case. They are also checked on the files that `cjxl` writes, losslessly and lossily, of APNG files that `png.EncodeAll` writes of the sequences of `imagetest`, cropped, translucent, disposed and with frames of no duration, which `cjxl` codes as layers, with a loop count that `jxl.RewriteHeaders` sets to 3 or to 0, since `cjxl` drops that of the APNG file: the frames must match those that `djxl` decodes, exactly when the file is lossless and within the tolerance of lossy files otherwise, and the durations and loop count those that `jxlinfo` lists. `jxl.DecodeFrames` must also decode the frames that `djxl` decodes from the animations that `jxl.EncodeLayers` writes: of layers cropped and blended onto a frame kept in a slot, and of frames that are shown and blended onto the slot that they are kept in, after or before their colour transform.

Splines are checked on the conformance animations `animation_spline` and `animation_spline_5`, which share a reference image: each frame must match that image within its peak error and the frame that `djxl` decodes within the tolerance of lossy files. They are also checked on the still images that `jxl.EncodeLayers` writes of curves of 8-bit RGB, with alpha, greyscale and of a quantisation adjustment, which `jxl.Decode` must decode as `djxl` does, sample for sample, except one pixel of the quantisation adjustment, which rounds to the neighbouring code value.

The Modular encoder is checked on the files that `jxl.EncodeModular` writes from the corpus images that fit a group of 1024 × 1024, greyscale, RGB and with alpha, in 8 bits and, from the images of at most 256 × 256 pixels, in 16 with low bits that vary, as the PNG files given to `cjxl` above hold them, a codestream of level 10 in a container with a `jxll` box: `jxlinfo` must read each file as the Go packages read it, and `djxl` must decode the samples encoded.

Still images are encoded by `jxl.EncodeImage` from every corpus image, from 16-bit copies of those of at most 128 × 128 pixels with low bits that vary, in greyscale, with colour not multiplied by alpha and with colour multiplied by it, and from the image of 2049 × 1187 above and a part of it at odd bounds, and from an image with alpha of odd bounds in groups of 128 to 1024: `jxlinfo` must read each file as the Go packages read it, and `djxl` must decode the samples that `jxl.EncodeImage` documents, the colour of transparent pixels and colour multiplied by an associated alpha included.

Repeated content is checked on the files that `jpegxl.Encode` writes of images of two copies of a rectangle, greyscale and with alpha, losslessly and at the default quality. The file must hold a reference-only frame and a displayed frame with patches. `djxl` must decode the samples that `jpegxl.Decode` returns, exactly from a lossless file, and `jxlinfo` must read the file as the Go packages read it.

The LF image and the metadata of the blocks of VarDCT frames are checked on the lossy files that `cjxl` writes, without patches, from every corpus image and from an image of 2400 × 64 pixels, three copies of the top of the photograph of the corpus side by side, which spans two LF groups: at distances 0.5, 1, 3 and 6, at efforts 3, 7 and 9, and with the HF coefficients in several passes (`--progressive_ac` and `--qprogressive_ac`). Over the opaque blocks, the LF image that `jxl.DecodeLF` decodes must be the mean of the source image over each 8 × 8 block, converted to XYB, within tolerances that `internal/interop/jxlvardct_test.go` derives, and its varblocks must cover each block once.

The HF coefficients of VarDCT frames are checked on the same files: `jxl.DecodeHF` must decode every group in every pass, which checks the final ANS state of each, and read HfGlobal and each group to the last byte of its section, so that the frame with any of these sections one byte shorter ends early. Truncated and corrupted copies of the files, in one pass and in several, must return a documented error.

The HF coefficients are checked against known values on the files that `cjxl` writes when it recompresses, losslessly, the JPEG files that `image/jpeg` writes from the corpus images: 4:2:0 YCbCr or greyscale, with the quantisation tables of the JPEG file coded as RAW tables. Each coefficient of each block but the lowest must be the quantised coefficient of the JPEG file, transposed, as libjxl's decoder reconstructs a JPEG file from them.

The JPEG files that those coefficients come from are read by `jpegdata.Decode`, which writes each file again and compares it byte for byte. It is also checked on the JPEG files that `djxl` writes from the pixels of every corpus image, the images with alpha over black, with libjpeg and with sjpeg (`--use_sjpeg`) at qualities 50 and 95, and on those that `djxl` reconstructs from the recompressed JPEG files of the conformance suite (`bench_oriented_brg`, `cafe` and `grayscale_jpeg`). Progressive JPEG files, which neither encoder writes, are checked by the unit tests against `image/jpeg` instead.

The colour channels of VarDCT frames are checked against `djxl` on the same lossy files written with the restoration filters turned off (`--gaborish=0 --epf=0`), so that the reconstruction is checked apart from them: decoded to linear sRGB, no sample may differ from what `djxl` decodes by more than 10^-4. On the recompressed JPEG files, and on the recompressed JPEG files of the libjxl conformance suite (`bench_oriented_brg`, `cafe` and `grayscale_jpeg`), oriented as their headers say, no sample may differ by more than 2 × 10^-5. `internal/interop/jxlvardct_test.go` gives the reasons for these tolerances. Truncated and corrupted copies of the lossy files whose HF decodes must reconstruct to channels of the size of the frame.

The restoration filters are checked against `djxl` on the lossy VarDCT files that `cjxl` writes from the same images with the Gabor-like transform alone, with one, two and three iterations of the edge-preserving filter alone, with both, and with the filters that `cjxl` chooses, at distances from 0.5 to 6, and on the VarDCT bitstreams of the conformance suite that use them and that the package reconstructs (`alpha_premultiplied`, `grayscale` and `opsin_inverse`): decoded to linear sRGB, no sample of the colour channels that `jxl.ReconstructColor` filters may differ from what `djxl` decodes by more than 10^-4. On the Modular frames, they are checked on the files that `cjxl` writes losslessly from the corpus images, greyscale, RGB and with alpha, in 8 and 16 bits, with each filter alone and both: the colour samples that `jxl.Decode` filters may differ from those of `djxl` by 1, and the extra channels must be equal. `internal/interop/jxlvardct_test.go` and `internal/interop/jxldecode_test.go` give the reasons for these tolerances, and the unit tests compare the filters with a plain model in float64.

The VarDCT frames that the encoder writes are checked against `djxl` before an entry point of the package writes them. `jxl.EncodeVarDCT`, which only the `interop` build tag builds, encodes every corpus image and the image of 2400 × 64 pixels above, which spans two LF groups, as one XYB VarDCT frame, with a fine and a coarse quantiser. Decoded to linear sRGB, no sample that `jxl.ReconstructColor` reconstructs from the frame may differ from what `djxl` decodes by more than 10^-4, the tolerance of the decoder's tests.

JPEG files are recompressed by `jxl.RecompressJPEG` from the JPEG files that `jpegdata.Decode` is checked on above, those that `image/jpeg` and `djxl` with libjpeg and with sjpeg write of the corpus images and those that `djxl` reconstructs from the conformance suite, and from one with an ICC profile in two chunks, an Exif of orientation 6, an XMP, a second Exif, a COM segment, an APP15 segment and bytes after EOI. It must return an `UnsupportedError` for the files that `cjxl --lossless_jpeg=1` rejects, and recompress the others: `jxlinfo` must read each file as the Go packages read it, `djxl` must write the JPEG file again from it byte for byte, and decode from it the samples that it decodes from the file that `cjxl --lossless_jpeg=1 --jpeg_reconstruction_cfl=0` writes, which does not predict the chroma from luma, and `jxl.Decode` must decode it within the tolerance of the lossy still images below. `jpegxl.DecodeAll` must return the ICC profile, the first Exif and the first XMP of the file with metadata.

The files that `cjxl --lossless_jpeg=1` writes by default from the same JPEG files put the image headers in a first `jxlp` box, then the `jbrd` box, then the frame in a second `jxlp` box. `jxlinfo` must read each as the Go packages read it, and the `jbrd` box, of these files and of those that `jxl.RecompressJPEG` writes, must come no later than the start of the first frame, since libjxl's decoder does not use one after it.

Lossy still images are encoded by `jxl.EncodeLossyImage` from every corpus image, from the 16-bit copies above, and from the image of 2049 × 1187 above and a part of it at odd bounds with alpha, which spans several groups, at qualities 1, 10, 50, 75, 90 and 100: `jxlinfo` must read each file as the Go packages read it, and `djxl` must decode the alpha that `jxl.EncodeImage` would code exactly and the colour within a PSNR for each quality that `internal/interop/jxlvardctenc_test.go` documents.

Lossy still images are decoded to their samples by `jxl.Decode`, whose colour samples may differ from the floating-point samples that `djxl` writes by 10^-4 of the range, besides the rounding of an integer sample, and whose extra channels must be those of `djxl`, on these files:

- The files that `cjxl` writes from every corpus image, in 8 and 16 bits: VarDCT at distances 0.5 to 6 and efforts 1 to 9, with the HF coefficients in several passes (`-p` and `--qprogressive_ac`), with an LF frame of one level and of two (`--progressive_dc`), and lossy Modular (`-m 1`), which codes XYB.
- The files that `cjxl` writes from the corpus images of at most 512 pixels across with the colour channels downsampled (`--resampling`): VarDCT by 2, 4 and 8 with the alpha channel downsampled by as much, VarDCT by 2 with the alpha channel downsampled by 4 (`--ec_resampling`), and lossy Modular by 2. `jpegxl.Decode` must return the samples of `djxl` from them, the colour within 1.
- The files that `cjxl` writes from PNG files with the colour chunks above and that of BT.709, in 8 and 16 bits, which `jxl.Decode` converts to their primaries, white point and transfer function; those of the PQ and HLG transfer functions within the tolerance of the HDR files below.
- The lossy bitstreams of the conformance suite that `jxl.Decode` decodes: VarDCT with premultiplied alpha, with a custom inverse XYB transform, with its colour and alpha upsampled by 2 and with patches, lossy Modular, and recompressed JPEG files, oriented as their headers say. Their samples must also match the reference image of the test case within the peak error that the test case allows.

`internal/interop/jxldecode_test.go` gives the reasons for the tolerance.

Truncated and corrupted copies of files that `cjxl` writes, lossless, VarDCT, with an LF frame and lossy Modular, must return the documented errors.

The `jpegxl` package is checked against `djxl` and `jxlinfo` on these files:

- The files that `cjxl` writes from every corpus image and the 16-bit copies above, lossless, VarDCT, lossy Modular and in a container: `jpegxl.Decode` must return the samples that `djxl` decodes, rounded to 8 or 16 bits, the colour of a lossy file within 10^-4 of the range and 1 for rounding, and the alpha exactly, and `jpegxl.DecodeConfig` and `image.Decode` must agree with it.
- The files that `jxl.EncodeModular` writes from three corpus images with each of the eight orientations of the image header: `jpegxl.Decode` must turn the image as `djxl` turns it.
- The files that `cjxl` writes with Exif and XMP, uncompressed and in its default `brob` boxes, and with an ICC profile that `djxl` writes for Display P3: `jpegxl.DecodeAll` must return the metadata given.
- The files that `jpegxl.Encode` writes from every corpus image and the 16-bit copies, lossless and lossy, and losslessly with the ICC profiles that `djxl` writes for Display P3 and greyscale sRGB, Exif and XMP: `jxlinfo` must read each as the Go packages read it, and `djxl` must decode the samples that `jxl.EncodeImage` documents from a lossless file and those that `jpegxl.Decode` returns from a lossy one, and read the profile given.
- The files that `jpegxl.EncodeAll` writes, losslessly and lossily, played three times and without end, from the canvases of every sequence of `imagetest`, as they are, as the 16-bit versions that `imagetest.Deep` makes and in greyscale, each with the duration of its frame or 1 ms for one of none: `djxl` must decode the frames that `jpegxl.DecodeAll` returns, those of a lossless file being the canvases, and `jxlinfo` must list the durations, rounded to the millisecond, and the loop count given.
- The files that `jpegxl.EncodeAll` writes, losslessly and lossily, of frames that change nothing, one pixel, only the alpha of a block and two opposite corners, which it codes over the pixel at the top left, that pixel, that block and the whole image: `djxl` must decode the frames that `jpegxl.DecodeAll` returns.
- The files that `jpegxl.RecompressJPEG` writes from the JPEG files that `jxl.RecompressJPEG` recompresses above, which must return an `UnsupportedError`, without writing anything, for those that `cjxl --lossless_jpeg=1` rejects: `jxlinfo` must read each as the Go packages read it, with the `jbrd` box before the first frame, `djxl` must write the JPEG file again from it byte for byte, `jpegxl.Decode` must decode it as it decodes the lossy files above, and `jpegxl.DecodeAll` must return the ICC profile, the first Exif and the first XMP of the file with metadata.
- The files that `cjxl` writes, losslessly and lossily, from an opaque and a translucent corpus image as 16-bit PNG files with the colour chunks of BT.2100 PQ and HLG, Display P3, linear BT.709 and a gamma with custom chromaticities, from PFM files of 32-bit floating-point samples of the corpus images, from the corpus images losslessly at 24 and 32 bits per sample, which `cjxl` gives the colour channels and leaves the alpha at 8, and with Exif and XMP, and the floating-point file of the conformance suite: `jpegxl.DecodeHDR` must return the samples that `djxl` decodes, as `jpegxl.Decode` does for an integer image and as they are, within the tolerance of the lossy still images above, for a `*jpegxl.FloatImage`; those of the input for a lossless file; the image that `jpegxl.Decode` returns where it reads the file; the colour encoding and tone mapping that `jxlinfo` prints in `Color`, and the colour space of the colour chunks from `Color.Space`; and the metadata given. `jpegxl.Decode` must return an `UnsupportedError` for PQ, HLG and floating-point samples, and `jpegxl.DecodeHDRConfig` must agree with `jpegxl.DecodeHDR`.
- The files that `cjxl` writes lossily, in XYB, from every corpus image of at most 512 pixels across as 16-bit PNG files of BT.2100 PQ and HLG, greyscale for the greyscale images and with alpha for those that have it, and from PFM files of them with the PQ and HLG colour encodings at intensity targets of 255 and 4000 cd/m² and the one `cjxl` chooses: `jpegxl.DecodeHDR` must return the colour that `djxl` decodes within 5 × 10<sup>-4</sup> in the signal or, where float32 rounds linear light differently near 0, within 10<sup>-5</sup> of the brightest channel of the pixel and 0.003 cd/m² in display light, the alpha exactly, and an HLG pixel of a luminance of at most 0 as black, whose luminance `djxl` must give as at most 0 or within that tolerance of it; `jpegxl.Decode` must return an `UnsupportedError`.
- The files that `jpegxl.RecompressJPEG` and `cjxl --lossless_jpeg=1` write from the same JPEG files, and the recompressed JPEG files of the conformance suite: `jpegxl.ReconstructJPEG` must write, byte for byte, the JPEG file that `djxl` reconstructs from the file of `cjxl` and from the conformance files, and the JPEG file itself from the file of `jpegxl.RecompressJPEG`. Truncated and corrupted copies of the files of `cjxl` must return the documented errors without writing anything.

Gain maps are checked on the files that the tests write, laying the bundle out as `JxlGainMapWriteBundle` in libjxl's `lib/extras/gain_map.cc` writes it: a version byte, the metadata, a colour-encoding bundle, a compressed ICC profile and a naked codestream, in a `jhgm` box and in a `brob` box of that type. `cjxl` and `djxl` have no flag for a gain map, and the pinned tools are the static `cjxl`, `djxl` and `jxlinfo` binaries rather than a library that exports `JxlGainMapWriteBundle`, so the bytes of the bundle are that layout, not a call to it. `jpegxl.DecodeGainMap` must return the base image that `jpegxl.Decode` returns and the gain map that `djxl` decodes from the naked codestream, and `djxl` must decode the primary image of the file, which it does not know holds a gain map, to the base image. The HDR rendition that `GainMapImage.HDR` reconstructs from a gain map that `internal/gainmap` produced must stay within the tolerance that the Ultra HDR checks record, in `internal/interop/gainmap_test.go`. An animation and a still image of several frames must be an `UnsupportedError` from `DecodeGainMap` before a gain map is applied.

Files that `jpegxl.EncodeGainMap` writes, from the gain map that `jpegxl.GenerateGainMap` makes of a small opaque corpus image and an HDR rendition four times as bright, single-channel and multi-channel, are checked the same way, in `internal/interop/jxlgainmapenc_test.go`. The `jhgm` box must be that layout and must not be Brotli-compressed, and `djxl` must decode the primary image and the naked gain map codestream to the samples `jpegxl.Decode` returns. A multi-channel gain map must reconstruct the HDR rendition it was generated from within the tolerance of the Ultra HDR checks. A single-channel gain map is a luminance gain, so a channel that is not the luminance is not that close to the source; the file must reconstruct the HDR rendition of the gain map itself within the same tolerance. An Ultra HDR JPEG file read by `ultrahdr.DecodeAll`, and an AVIF file read by `avif.DecodeGainMap`, each written again by `jpegxl.EncodeGainMap` with the base image lossless, must reconstruct the HDR rendition of the file they were read from within that tolerance.

`internal/brotli`, which decompresses the `brob` boxes, is checked on the boxes that `cjxl` compresses at each Brotli effort from 0 to 11, holding Exif and XMP of words and markup, of text in several scripts, of slowly varying 16-bit integers, of random bytes and of 1 MiB of text: it must decompress each to the metadata given.

`TestJPEGXLDecodeAllocations` checks the budget that the package documentation gives for `jpegxl.Decode`, 160 bytes per pixel and 1 MiB besides twice the file, on the files that `cjxl` and `jpegxl.Encode` write from the corpus and from 16-bit copies of the photograph, lossy, lossless, progressive, with an LF frame and lossy Modular.

`TestJPEGXLDecodeHDRAllocations` checks the same budget for `jpegxl.DecodeHDR`, for each pixel of the size that `jpegxl.DecodeHDRConfig` reports, on the files that `cjxl` writes from the corpus as PFM files of 32-bit floating-point samples, lossless, VarDCT and lossy Modular, and as 16-bit PQ PNG files, lossless.

`TestJPEGXLReconstructJPEGAllocations` checks the budget that the package documentation gives for `jpegxl.ReconstructJPEG`, 32 bytes per pixel and 1 MiB besides twice the file, on the files that `cjxl --lossless_jpeg=1` and `jpegxl.RecompressJPEG` write of the JPEG files above.

### Running the tests

These tests run external executables, so they build only with the `interop` build tag and are not part of `go test ./...`.

The reference releases are pinned: the install script downloads them and checks their SHA-256, and the tests fail on another version unless `INTEROP_UNPINNED=1` is set. Some of them need more than a download:

- libultrahdr publishes no prebuilt tools, so the script builds `ultrahdr_app` from the pinned source releases of libultrahdr and libjpeg-turbo, which needs CMake and a C and C++ compiler.
- FFmpeg publishes none either, so the script builds an `ffmpeg` with only its PNG and APNG codecs from the pinned source releases of FFmpeg and zlib, which needs a C compiler and make.
- libjxl's prebuilt tools are compressed with lzip, which must be installed.
- `avifgainmaputil` has no option that reports its version, so the tests check those of `avifenc` and `avifdec`, which come from the same archive, and not its own. The prebuilt `avifgainmaputil` needs glibc 2.38 or later, which `avifenc` and `avifdec` do not.
- The libjxl conformance suite has no releases: the script downloads it at a pinned commit, checks the SHA-256 of GitHub's archive of that commit, and unpacks it into `.tools/share/jxl-conformance`, where the tests look for it next to `jxlinfo`; `JXL_CONFORMANCE` points them at another copy. The reference images of its test cases of layers are not in the archive, so the script downloads them from the suite's bucket, where each is named by the SHA-256 that the `test.json` of its test case gives, and checks them against it.
- The Argon suite is published only as one archive of 7 GB, so the script runs `scripts/install-argon-streams.sh`, which reads the streams and reference MD5s of the sets that the tests use, about 6.3 GB, out of the pinned archive with HTTP range requests at the offsets that `scripts/argon-streams.txt` lists, and unpacks each with `funzip`, which comes with `unzip`.

  It checks each file against the SHA-256 in that list, keeps the files already installed with the listed hash, and installs them into `.tools/share/argon`, where the tests look for them next to `avifdec`; `ARGON` points them at another copy, and `SKIP_ARGON=1` makes `install-reference-codecs.sh` leave them out. `ARGON_SETS`, an extended regular expression, installs only the sets whose names it matches, such as `^profile0_` for the 1.4 GB of the Main profile, for the tests of those sets alone.

```console
$ scripts/install-reference-codecs.sh
$ PATH="$PWD/.tools/bin:$PATH" go test -tags interop -timeout 30m -v ./internal/interop/
```

The tests take more than ten minutes, `go test`'s default limit, because they decode each libaom case at 8 and 10 bits; `-timeout` raises it.

Prebuilt releases exist for Linux on x86-64, and of libwebp and libjxl on arm64; on another platform, build the pinned versions and point `CWEBP`, `DWEBP`, `IMG2WEBP`, `WEBPMUX`, `ANIM_DUMP`, `AVIFENC`, `AVIFDEC`, `AVIFGAINMAPUTIL`, `CJXL`, `DJXL`, `JXLINFO`, `ULTRAHDR_APP` and `FFMPEG` at them.

The [Interop workflow](.github/workflows/interop.yml) runs the same tests on pull requests, as an informative check. It splits them by `-run` and `-skip` into shards that run side by side, and fails when a test ran in no shard or in more than one, as [`scripts/interop-check-shards.sh`](scripts/interop-check-shards.sh) checks from the names of the tests each shard ran; a shard is run locally by passing the same flags.

A pull request runs only the shards its changes can affect: one that changes only Markdown runs none, and one that changes nothing the AV1 tests depend on skips the AV1 shards, which take most of the workflow's time. [`scripts/interop-shards.sh`](scripts/interop-shards.sh) lists those paths, and run as `git diff --name-only origin/main... | scripts/interop-shards.sh` tells which shards a branch runs; a new file in `internal/interop` that is not another format's test counts as the AV1 tests' until it is named there. A pull request never runs the shards of the stress streams of the AV1 High and Professional profiles, which take more than twice as long as every other shard together; a change that may break them only at the limits of the levels is checked by running the workflow on its branch by hand. `main` runs every shard every three hours, when it has changed since the last scheduled run, rather than after each merge, and the workflow can be run on any branch by hand.

### Benchmarks

The benchmarks report time and allocations, and for encoders the output size (`bytes`, `bits/px`) and the quality of the decoded result (`PSNR-dB`, `SSIM`). Compare encoders by size against SSIM, not by quality setting, and compare runs with [benchstat](https://pkg.go.dev/golang.org/x/perf/cmd/benchstat):

```console
$ PATH="$PWD/.tools/bin:$PATH" go test -tags interop -run '^$' -bench . -count 6 ./internal/interop/ | tee new.txt
$ benchstat old.txt new.txt
```

Benchmarks that run a reference tool measure the whole process, so their time is an upper bound for comparison.

`BenchmarkWebPSize` reports the size of `webp.Encode` output relative to `cwebp` for each image, lossy as `lossy-size/cwebp` and lossless as `lossless-size/cwebp`, where 1.25 means 25% larger. The lossy ratio is taken at equal SSIM rather than at equal quality setting: both encoders are run over a range of settings, and the ratio is the mean of the difference of their logarithmic sizes over the range of SSIM both reach, which `SSIM-min` and `SSIM-max` report (the Bjøntegaard delta rate with SSIM as the quality axis). The lossless ratio is against `cwebp -lossless -exact`, which keeps the colour under alpha 0 as `webp.Encode` does. The figures depend only on the encoders and the corpus, so one iteration is enough, and benchstat's geomean of each is the ratio over the corpus.

`BenchmarkJXLSize` reports the size of the files that `jxl.EncodeImage` writes relative to those of `cjxl -d 0` at its default effort, 7, as `lossless-size/cjxl`, and at effort 3, as `lossless-size/cjxl-e3`. Both are lossless, so no quality axis is needed; `cjxl` is given a PAM file of the samples that `jxl.EncodeImage` codes, with `--premultiply=1` for colour multiplied by alpha, so that both code the same samples, and runs on one thread, as `BenchmarkJXLEncode` runs it.

`BenchmarkJXLSize` also reports the size of the files that `jxl.EncodeLossyImage` writes relative to those of `cjxl -q` at efforts 7 and 3, as `lossy-size/cjxl` and `lossy-size/cjxl-e3`, taken at equal SSIM as for WebP, with `SSIM-min`, `SSIM-max`, `SSIM-min-e3` and `SSIM-max-e3` for the ranges over which each is the mean. `cjxl` is given the same PAM file and runs on one thread, and every file is decoded by `djxl`.

`BenchmarkJXLEncodeAll` reports the time, allocations and size of `jpegxl.EncodeAll`, losslessly and at quality 75, given the canvases of each sequence of `imagetest`, and the mean SSIM of the frames that `jpegxl.DecodeAll` returns against those canvases. It runs `cjxl` with the same settings, on one thread at efforts 7 and 3, on two APNG files of each sequence: that of its frames, cropped and with layers, which `cjxl` codes as they are (`-cropped`), and that of its canvases, which `cjxl` codes whole, where `jpegxl.EncodeAll` codes each frame over the region that changes (`-whole`). The SSIM of the cropped files is taken over the frames that are shown.

`BenchmarkAVIFSize` reports the size of `av1.Encode` output, in the AVIF file the tests wrap it in, relative to `avifenc` as `lossy-size/avifenc`, taken at equal SSIM in the same way. `avifenc` runs at its default speed and writes 4:2:0, the only chroma format the encoder codes, and the images with alpha are left out, since `av1.Encode` codes no alpha image.

`BenchmarkUltraHDREncode` measures the size of the files, the error in stops of the HDR rendition reconstructed from them, and the time and allocations of encoding, against `ultrahdr_app` encoding the same renditions.

`BenchmarkAVIFEncodeGainMap` measures the same of `avif.GenerateGainMap` and `avif.EncodeGainMap` against `avifgainmaputil combine`, given the renditions as PNG files, with single-channel 8-bit gain maps of a quarter size and 4:2:0 base images. `combine` writes a gain map that is never applied for an HDR rendition nowhere brighter than SDR white, so the HDR rendition is brightened by one stop, and the images on which `combine` still writes one are skipped. `combine` is given `GOMAXPROCS` threads with `-j`, as `avifenc` is in `BenchmarkAVIFEncode`, and its times are reported in the same way.

A pull request that changes what an encoder produces reports, from runs before and after the change, the size relative to the reference encoder and the time and allocations of the encode benchmark, so that a gain in size is weighed against what it costs in speed and memory. For WebP:

```console
$ PATH="$PWD/.tools/bin:$PATH" go test -tags interop -run '^$' -bench WebPSize -benchtime 1x ./internal/interop/ | tee size-new.txt
$ PATH="$PWD/.tools/bin:$PATH" go test -tags interop -run '^$' -bench 'WebPEncode$/^webp-' -count 6 ./internal/interop/ | tee encode-new.txt
$ benchstat size-old.txt size-new.txt
$ benchstat encode-old.txt encode-new.txt
```

For JPEG XL, the same with `-bench JXLSize` and `-bench 'JXLEncode$/^jxl-'`. For AV1, the same with `-bench AVIFSize` and `-bench 'AVIFEncode$/^av1-'`.

The AV1 encoder searches in up to `GOMAXPROCS` goroutines, and `BenchmarkAVIFEncode` gives `avifenc` as many threads, so its encode times are reported twice: with `GOMAXPROCS=1` in the environment, and with `GOMAXPROCS` left at the number of cores. Set it in the environment rather than with `-cpu`, under which the testing package takes the first of each sub-benchmark's measurements at the previous setting.

## Working from specifications

Codecs are implemented from their specifications, listed in the [README](README.md). The exceptions, JPEG XL and gain maps, are set out below and in [docs/design.md](docs/design.md). When code is written, cite the section it implements in a comment (for example `// RFC 9649, Section 3.7`), so that a reviewer can check it against the text.

Reading an existing codec to understand a passage of the specification or to compare output is fine. Translating one, wholesale or function by function, is not: it imports that codec's licence and its bugs, and it hides whether the specification was understood. Code adapted from another project needs its licence to be compatible with MIT and a row in [THIRD_PARTY.md](THIRD_PARTY.md).

### JPEG XL

JPEG XL is specified by ISO/IEC 18181-1 (the codestream) and ISO/IEC 18181-2 (the file format), which only ISO and IEC sell and which have no ITU-T edition. Their licence terms forbid using the text with AI models, and this repository is developed with AI assistance, so the text is not read, quoted or summarised here, and it cannot be cited. JPEG XL is written from these sources instead, in this order of precedence:

1. [The JPEG XL Image Coding System](https://arxiv.org/abs/2506.05987) (2025, CC BY-SA 4.0), an article by the authors of the format that describes the published standard. Cite it by section (for example `// Sneyers et al. 2025, Section 3.2`), and do not copy its text.
2. The [Committee Draft](https://arxiv.org/abs/1908.03565) of 2019 (CC BY 4.0), only where it agrees with the article and with libjxl. It predates the freezing of the bitstream, and its headers and entropy coding differ from the published standard.
3. [libjxl](https://github.com/libjxl/libjxl) (BSD-3-Clause), for the bit-level details that the article leaves out, such as how each header field is coded, its default value, and the layout of each box. Read it to learn what the format is, then write the code for this repository. Where a piece of code follows libjxl, name the file and function in a comment; where it adapts libjxl's code, record it in [THIRD_PARTY.md](THIRD_PARTY.md) with libjxl's licence notice.

Without the normative text, conformance to ISO/IEC 18181 is not claimed. Correctness is established by differential tests instead: every JPEG XL decoder and encoder joins `internal/interop`, which checks it against the pinned libjxl tools and the files of the [libjxl conformance suite](https://github.com/libjxl/conformance) (BSD-3-Clause). A disagreement with libjxl is treated as a bug here unless the article shows that libjxl is wrong.

### Gain maps and Ultra HDR

HDR gain maps and the metadata that describes them are specified by ISO 21496-1, which only ISO sells. ISO's licence terms forbid using its publications for artificial intelligence or machine learning purposes, and this repository is developed with AI assistance, so the text is not read, quoted or summarised here, and it cannot be cited. Gain map processing and Ultra HDR JPEG are written from these sources instead, in this order of precedence, with the JPEG marker segments that hold their parts from [ITU-T T.81](https://www.itu.int/rec/T-REC-T.81), Annex B:

1. The [Ultra HDR Image Format v1.1](https://developer.android.com/media/platform/hdr-image-format), published by Android under the Apache 2.0 licence that covers the documentation on developer.android.com. It defines the gain map math, both generation and its application for a display boost, the `hdrgm` XMP metadata, the storage of the gain map image with the Multi-Picture Format, and which metadata a decoder prefers when both are present. Its headings are not numbered, so cite it by heading (for example `// Ultra HDR v1.1, "Use the gain map to create the adapted HDR rendition"`).
2. [libultrahdr](https://github.com/google/libultrahdr) (MIT or Apache-2.0), for what the Android specification leaves to ISO 21496-1, such as the byte layout of the ISO 21496-1 metadata segment, and for details it leaves open, such as the layout of the Multi-Picture Format segment, which the specification cites but which is not among these sources, and the recognition of colour primaries in an ICC profile. Read it to learn what the format is, then write the code for this repository. Where a piece of code follows libultrahdr, name the file and function in a comment; where it adapts libultrahdr's code, record it in [THIRD_PARTY.md](THIRD_PARTY.md) with its licence notice.

3. [libavif](https://github.com/AOMediaCodec/libavif) v1.4.2 (BSD-2-Clause), for how an AVIF file holds a gain map, which the [AVIF](https://aomediacodec.github.io/av1-avif/) specification, v1.2.0, Sections 4.2.2 and 5.1, describes but leaves the syntax of to HEIF: the item data of the tone map derived image item (`tmap`), the order of its inputs, its properties, and the `altr` entity group that makes it the preferred alternative to the primary item (`src/read.c` and `src/write.c`). HEIF's text on them is not read. Read libavif as libultrahdr above, and where a piece of code follows it, name the file and function in a comment.

Other descriptions of gain maps, such as Adobe's Gain Map Specification, are used only once they are added to this list, after their terms have been checked for use with AI assistance.

The colour science around the gain map is that of `internal/hdrcolor`, from the sources listed under [HDR colour](#hdr-colour).

Without the normative text, conformance to ISO 21496-1 is not claimed. Correctness is established by numerical tests derived from the equations of the Android specification and by differential tests: every gain map and Ultra HDR decoder and encoder joins `internal/interop`, which checks it against the pinned libultrahdr tools, and an AVIF one against the pinned libavif tools. A disagreement with libultrahdr or libavif is treated as a bug here unless the Android specification shows that it is wrong.

### HDR colour

`internal/hdrcolor` holds the colour handling that HDR images share, for gain maps and for native HDR codecs alike. It comes from free specifications, cited by section or table:

- [ITU-R BT.2100](https://www.itu.int/rec/R-REC-BT.2100) for the PQ and HLG transfer functions, the BT.2100 primaries, and the matrix of the non-constant luminance Y′C′BC′R of Table 6, by which `avif.EncodeHDR` codes images of those primaries
- [ITU-T H.273](https://www.itu.int/rec/T-REC-H.273) for the code points of colour primaries and transfer characteristics, which `cICP` chunks of PNG and `colr` properties of AVIF carry
- [ITU-T H.265](https://www.itu.int/rec/T-REC-H.265), Annex D, for the fields, units and constraints of the mastering display colour volume and content light level information SEI messages, which the `mdcv` and `clli` properties of AVIF hold
- [ITU-R BT.709](https://www.itu.int/rec/R-REC-BT.709) for the BT.709 primaries
- [Report ITU-R BT.2408](https://www.itu.int/pub/R-REP-BT.2408) for the 203 cd/m² of HDR Reference White
- [CSS Color Module Level 4](https://www.w3.org/TR/css-color-4/) for the sRGB transfer function and the Display P3 primaries
- [ITU-T T.871](https://www.itu.int/rec/T-REC-T.871) for the YCbCr of JFIF

Tone mapping to SDR, which none of them defines, uses the global operator of equation 4 of Reinhard, Stark, Shirley and Ferwerda, [Photographic Tone Reproduction for Digital Images](https://www.cs.utah.edu/docs/techreports/2002/pdf/UUCS-02-001.pdf) (University of Utah, UUCS-02-01, 2002), cited by equation. libultrahdr, which applies the same curve, is read for comparison only; a new algorithm is checked against [PATENTS.md](PATENTS.md) before it is added, as the tone mapping was.

## Package layout

Every package lays out its files by the same rules, so that a reader finds `Encode`, `Decode`, the error types or the Fuzz targets in the same file of every package, and a new package follows these rules rather than whichever package it was modelled on.

A public package has these files:

- `doc.go` holds the package documentation and nothing else.
- `<package>.go`, such as `png.go`, holds the error types, and the types, constants and methods that reading and writing share, the animation types included.
- `reader.go` holds `Decode`, `DecodeConfig`, `DecodeAll` and `DecodeAllConfig`, with their helpers.
- `writer.go` holds `DefaultQuality`, `Options`, `Encode` and `EncodeAll`, with their helpers.
- Code that is neither reading nor writing is in a file named after what it does, such as `canvas.go` and `linear.go` in `png` or `generate.go` in `ultrahdr`.

An internal package follows the same rules, by the kind of package it is:

- Every package has a `doc.go`, and its error types are in `<package>.go`.
- A container package, such as `internal/heif` or `internal/jxlcontainer`, reads in `reader.go` and writes in `writer.go`.
- A bitstream codec, such as `internal/vp8` or `internal/av1`, has its entry points in `decode.go` and `encode.go`, and the rest of its code in files named after the part of the format they implement, such as `loopfilter.go`.
- A file of encoding-side code that pairs with a file reading the same syntax is named after it with `enc`, as `ansenc.go` and `prefixenc.go` in `internal/jxl` write what `ans.go` and `prefix.go` read.

Tests are laid out by the code they test:

- A test file is named after the file whose code it tests, such as `writer_test.go` for `writer.go`.
- Every Fuzz target of a package is in its `fuzz_test.go`, so that what a package's fuzzing covers is read in one place.
- Examples are in `example_test.go`, and the constant that tells a test whether the race detector is on is in `race_test.go` and `norace_test.go`.
- Test code that tests no one file is in a file named after what it holds, and never after a source file, so that it is not taken for that file's tests:
  - The fixtures and the files under `testdata` are read in `fixtures_test.go`.
  - A writer of bitstreams for testing a decoder is named after what it writes, such as `framewriter_test.go` in `internal/vp8`.
  - A plain model of the code in `<file>.go` that its tests compare it with is in `<file>_ref_test.go`.
  - A hash that pins the results of the whole package is in `regression_test.go`.
- `internal/interop` holds tests only, and names each file after the codec and the direction it checks, such as `av1dec_test.go`.

## Dependencies

Production code uses only the standard library and maintained `golang.org/x` packages, and must build with `CGO_ENABLED=0`. It contains no cgo, WASM runtimes, external executables, handwritten assembly, or experimental SIMD packages, so that it stays portable and auditable. Tests follow the same rule, except the interoperability tests above, which run the reference codecs only under the `interop` build tag.

## Test data

Prefer test images that the tests generate or that were created for this repository. `internal/imagetest` generates a corpus of photo-like, illustration, gradient, alpha and odd-sized images from fixed seeds with integer arithmetic, so it is identical on every platform, and adds a natural photograph from its `testdata` directory. It also builds animated sequences from the same generators, with the frame rectangles, durations, blending and disposal of an animated WebP, and a reference assembly of their canvases. A test pins each image and sequence by a hash of its pixels, and a deliberate change to a generator updates the hash. `imagetest` also provides truncated and corrupted variants of a file for testing decoders on malformed input.

Any external file, such as a conformance stream, is recorded in [THIRD_PARTY.md](THIRD_PARTY.md) with its origin and licence.

## Documentation

The Markdown documents divide their text into paragraphs of one topic each, so that a reader finds a point by scanning the paragraphs, and a change that adds a topic adds a paragraph rather than lengthening the one before it.

- A paragraph holds one topic, such as one decision and its reason, one check, or one limit.
- A sentence that moves to another codec, patent family, resource or file starts a new paragraph.
- Parallel items, such as one per codec, file or tool, are a list, a table or subsections, not a run of clauses in one sentence.
- A paragraph of over about 150 words is a sign that it holds more than one topic, and is checked for where it divides. The length is a sign, not a limit: a decision and the reasoning that supports it stay together.

A list item follows the same rules. Its first paragraph states the point, as the bold lead sentence of each decision in [PATENTS.md](PATENTS.md) does, and the reasoning continues in paragraphs of the item, indented by two spaces, one for each patent, source or step it discusses.

Each fact has one authoritative document, and a change updates that document rather than copying the fact into a second one. The [README](README.md) is the entry point: an overview, a summary of the formats, installation, a short example, performance highlights, the untrusted-input warning and the licence notices. Implementation detail, a benchmark table, an API contract or a resource budget is not added to it.

- [docs/design.md](docs/design.md) holds the design principles, including the specification exceptions.
- [docs/formats/](docs/formats.md) holds the scope of each codec, including partial support and features that are not released. The package documentation remains the contract for behaviour and errors.
- [docs/api.md](docs/api.md) holds the API conventions shared by the packages. A package's `doc.go` and its exported comments hold that package's API, errors, safe use and resource limits.
- [docs/benchmarks.md](docs/benchmarks.md) holds the measurements, with their dates, corpus and caveats. A measured consumption is not written up as a guaranteed bound.
- [docs/resource-limits.md](docs/resource-limits.md) holds the cross-package rules for untrusted input and concurrency. The ceilings for one package stay in its documentation.
- [PATENTS.md](PATENTS.md), [THIRD_PARTY.md](THIRD_PARTY.md) and [SECURITY.md](SECURITY.md) stay the authorities for patents, third-party material and vulnerability reports.

A link replaces a restatement. When a section moves, the references to it move with it, including the release check below and the notes in code comments that point at a figure or a scope table.

## Releases

Releases are made by [release-please](https://github.com/googleapis/release-please) in the [Release workflow](.github/workflows/release.yml). From the Conventional Commits subjects on `main`, it keeps a release pull request open that bumps the version and updates `CHANGELOG.md`; merging that pull request tags the commit `vX.Y.Z` and publishes the GitHub release. The tag is the Go module version, so a release has no assets.

Merging the release pull request is the security gate: before merging it, check that the latest Fuzz run on `main` passed, and that every decoder added or changed since the last release has been reviewed for the untrusted-input rules in [docs/resource-limits.md](docs/resource-limits.md) and in that decoder's package documentation (bounded allocation, no panics or unbounded loops on malformed input, and caller-side limits that the documentation does not replace) and has a fuzz target.

Before 1.0.0, a breaking change (`feat!:` or a `BREAKING CHANGE:` footer) bumps the minor version rather than moving to 1.0.0, and `feat` and `fix` both bump the patch version, so that a new minor version is the signal that the API changed incompatibly. From 1.0.0 the usual rules apply: `fix` bumps the patch version, `feat` the minor version and a breaking change the major version. Other types do not appear in the changelog.
