# AVIF

[Package documentation](https://pkg.go.dev/manael.org/x/image/avif). Image types, grids, transformative properties, sequences, gain maps, errors and resource limits are specified there. This page is the scope.

The specifications are the [AV1 Image File Format](https://aomediacodec.github.io/av1-avif/), the [AV1 Bitstream](https://aomediacodec.github.io/av1-spec/) and [ITU-T H.273](https://www.itu.int/rec/T-REC-H.273). `avif.Decode` reads the container with `internal/heif`, decodes the AV1 frames with `internal/av1`, and converts samples with `internal/ycbcr`. The image of an item is the first frame of its AV1 data, the shown key frame that AVIF requires it to start with, with film grain added when the frame applies it.

## Support

A qualifier is partial support. "Not in scope" and "Not written" are not released.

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

`Decode` returns an `UnsupportedError` for an image sequence. `DecodeAll` decodes it. `Decode` returns an `UnsupportedError` for PQ and HLG. `DecodeHDR` returns them. A 10-bit image from `Encode` is still SDR: the file describes its colour as it describes an 8-bit one.

There is no option to choose the bit depth. `*image.Gray16`, `*image.NRGBA64` and `*image.RGBA64` are coded at 10 bits, and every other type at 8 bits.

## Decoder conformance

The decoder is an AV1 Professional profile decoder, which decodes the streams of the Main and High profiles as well, because the AOMedia Patent License covers only a decoder that conforms to every non-optional part of the AV1 specification. The package exposes `Decode`, `DecodeConfig`, `DecodeFrameConfig`, `DecodeAll`, `DecodeAllConfig`, `DecodeHDR`, `DecodeHDRConfig` and `DecodeGainMap` on that basis, and registers `"avif"` for a file whose major brand is `avif`. [PATENTS.md](../../PATENTS.md) records why a partial profile is not exposed on its own.

The decoder is judged conformant on the AV1 Main, High and Professional profile streams of the [Argon conformance suite](https://aomedia.org/av1-video-decoder-verification-tool/), version 2.1.1: it decodes all 3015 streams of its `core`, `core_special`, `not_annexb`, `not_annexb_special` and `stress` sets of each profile, `profile0_*` to `profile2_*`, and of its `profile_switching` set to the reference MD5 of each. It does not implement large scale tile decoding, which the specification makes optional, so the suite's `large_scale_tile` sets are not run. PATENTS.md records this evidence and the sets left out.

A binary that includes the package must carry [AOM_PATENT_LICENSE](../../AOM_PATENT_LICENSE) in its legal notices, as Section 1.2.1 of that licence requires.

## Encoding

`Encode` converts the image to 4:2:0, or to monochrome when the colour model is greyscale, codes one AV1 intra frame, and writes the container. The frame is coded at the maximum parameters level of AV1, so the file declares no AVIF profile brand, such as the `MA1B` of the Baseline profile, which requires level 5.1 or lower.

`EncodeAll` writes an image sequence of key frames only. No frame is predicted from another, so a sequence takes about as many bytes as its frames do as still images. Inter frames wait for the encoder methods they need, such as motion search, to be checked against [PATENTS.md](../../PATENTS.md).

The in-loop filters and the optional coding tools are off. Using one is a choice the specification leaves to the encoder, and how an encoder makes such choices is outside what the AOMedia licence covers, so adding one first records its check in PATENTS.md. The rate-distortion search has fixed bounds, and `Options` offers no setting that trades size for speed. [Benchmarks](../benchmarks.md#avif) measures `av1.Encode`, which is not `avif.Encode`. The checks against libavif are in [CONTRIBUTING.md](../../CONTRIBUTING.md).

Gain maps are read as libavif reads them, because AVIF leaves the syntax of the tone-map item to HEIF and that text is not used here. [Design](../design.md) states why ISO 21496-1 is not the source. Conformance to ISO 21496-1 is not claimed. The Adobe notice is in the package documentation and in the [README](../../README.md).
