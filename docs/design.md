# Design

The principles below are why the codecs are shaped as they are. Codec scope is in the [format documents](formats.md), shared API conventions in [API conventions](api.md), and patent terms in [PATENTS.md](../PATENTS.md).

## Specification first

Each codec is developed from its specification. Existing codecs may be consulted to understand behaviour or to cross-check output, but are not translated wholesale; see [CONTRIBUTING.md](../CONTRIBUTING.md).

JPEG XL, which the `jpegxl` package decodes and encodes, is the exception: the licence terms of its specification, ISO/IEC 18181, forbid using it with AI models, so it is written from [an article describing the format](https://arxiv.org/abs/2506.05987) and from [libjxl](https://github.com/libjxl/libjxl), and checked against libjxl and its [conformance suite](https://github.com/libjxl/conformance) rather than against the specification. Conformance to ISO/IEC 18181 is not claimed.

HDR gain maps, which the `ultrahdr` package applies and generates, the `avif` package reads, applies, generates and writes, and the `jpegxl` package reads, applies, generates and writes, are an exception for the same reason: ISO's licence terms forbid using ISO 21496-1 with AI models, so they are written from the [Ultra HDR Image Format](https://developer.android.com/media/platform/hdr-image-format) and from [libultrahdr](https://github.com/google/libultrahdr), with how an AVIF file holds them from [libavif](https://github.com/AOMediaCodec/libavif) and how a JPEG XL file holds them from [libjxl](https://github.com/libjxl/libjxl), and checked against libultrahdr, libavif and libjxl rather than against ISO 21496-1. Conformance to ISO 21496-1 is not claimed.

The specifications of the other formats are linked from the [README](../README.md). [CONTRIBUTING.md](../CONTRIBUTING.md) lists the JPEG XL, gain map and HDR colour sources in the order they are used, and the section a piece of code implements is cited in a comment.

## Portable Go

Production code builds with `CGO_ENABLED=0` on every platform Go supports: no cgo, WASM runtimes, external executables, handwritten assembly, or experimental SIMD packages. Dependencies are limited to the standard library and maintained `golang.org/x` packages.

Part of the difference in encode time against the reference codecs is that those libraries have SIMD versions of their inner loops. That difference is not meant to be closed until a stable, portable SIMD API exists in Go, which [#17](https://github.com/manaelproxy/image/issues/17) waits for.

## Untrusted input

Decoders are written to be fed arbitrary bytes. Malformed input returns an error; it does not panic, loop, or allocate without bound.

That is a property of the decoder, not a promise that a caller can decode arbitrary input with no limit of its own. A small file can declare a very large image, and the decoder allocates the image the headers declare once those headers are within the format's ceiling. [Resource limits](resource-limits.md) is the caller-side guidance. The ceiling for each package is in that package's documentation.

## Version

The module is released as v0.x, so its API may still change between minor versions until v1.0.0. A feature described as partial, not in scope, or later in a [format document](formats.md) is not available until a release says so.

## Colour

Colour management is limited to what HDR renditions need. ICC profiles and colour-information boxes are not applied, and decoded pixels are returned in the coded colour space. The shared linear-light model is in [API conventions](api.md#hdr-colour).

The `png` package returns the colour chunks of a PNG image as they are coded and writes them as they are given, converts sRGB, PQ and HLG samples in the BT.709, Display P3 and BT.2100 primaries to linear light, and encodes linear light as PQ or HLG, but applies no ICC profile.

The `ultrahdr` package returns the primary image's ICC profile and the primaries it names, which an HDR rendition shares, and on request converts an HDR rendition between BT.709, Display P3 and BT.2100 primaries, tone-maps it to SDR and encodes it as sRGB, PQ or HLG, but applies no profile. The encoder writes a profile it is given and generates none, so an SDR rendition in Display P3 or BT.2100 primaries needs the caller's profile. The ICC specification is not among the sources yet.

The JPEG XL encoders write an ICC profile only with a lossless frame, because the lossy encoder codes XYB and the package has no colour management system to convert the colour to it.

## Encoders

Three choices apply to every encoder, and they are why the [benchmarks](benchmarks.md) sit where they do against the reference codecs.

Encoder-side methods claimed by patents in force are left out. The bitstream licences cover what the specifications require of a decoder, and of the bitstream an encoder writes, not every way of choosing among the options a specification leaves open. [PATENTS.md](../PATENTS.md) records the claims that were compared and the choices that were refused. Adding a coding tool repeats that check before the tool is written.

Maintainability and a stated cost come before peak speed. Each search tries a fixed set of candidates and keeps the cheapest or the smallest. No `Options` field trades size for speed. `avif.Options.MaxGoroutines` changes how many goroutines search, not the bytes written.

There is no handwritten assembly or experimental SIMD, as [Portable Go](#portable-go) requires.

The AVIF encoder targets correct, conformant output first. Compression efficiency and speed come after. The WebP encoders run in one goroutine. Goroutines are allowed; those encoders have not been made to use them. The AV1 encoder searches in several, as [Resource limits](resource-limits.md) describes.

## What a still-image `Decode` refuses

`Decode` and `DecodeConfig` reject animated WebP, AVIF image sequences and animated JPEG XL with an unsupported-feature error rather than decoding the first frame, so a caller can tell an animation from a still image. `DecodeAll` on that package decodes the animation. The same split applies to HDR: `avif.Decode` and `jpegxl.Decode` reject PQ and HLG, and `DecodeHDR` returns them.
