# manael.org/x/image

[![Go Reference](https://pkg.go.dev/badge/manael.org/x/image.svg)](https://pkg.go.dev/manael.org/x/image)
[![CI](https://github.com/manaelproxy/image/actions/workflows/ci.yml/badge.svg)](https://github.com/manaelproxy/image/actions/workflows/ci.yml)

Pure Go image codecs for WebP and AVIF, written from the format specifications.

> **Status:** the `webp` package decodes and encodes still and animated WebP images. The `avif` package exports no identifiers yet, and nothing marked "Planned" below is available until a release says so.

## Packages

| Package                   | Format | Specification                                                                                                                |
| ------------------------- | ------ | ---------------------------------------------------------------------------------------------------------------------------- |
| `manael.org/x/image/webp` | WebP   | [RFC 9649](https://www.rfc-editor.org/rfc/rfc9649.html)                                                                      |
| `manael.org/x/image/avif` | AVIF   | [AV1 Image File Format](https://aomediacodec.github.io/av1-avif/), [AV1 Bitstream](https://aomediacodec.github.io/av1-spec/) |

Both live in a single module, `manael.org/x/image`, and are versioned together. Code shared between them, or too specific to export, goes under `internal/`.

## Design principles

- **Specification first.** Each codec is developed from its specification. Existing codecs may be consulted to understand behaviour or to cross-check output, but are not translated wholesale; see [CONTRIBUTING.md](CONTRIBUTING.md).
- **Portable Go.** Production code builds with `CGO_ENABLED=0` on every platform Go supports: no cgo, WASM runtimes, external executables, handwritten assembly, or experimental SIMD packages. Dependencies are limited to the standard library and maintained `golang.org/x` packages.
- **Untrusted input.** Decoders are written to be fed arbitrary bytes. Malformed input returns an error; it does not panic, loop, or allocate without bound.

## Initial scope

The first releases cover **still images**, and animated WebP.

### WebP

| Feature                               | Decode       | Encode       |
| ------------------------------------- | ------------ | ------------ |
| Lossy (`VP8 `)                        | Supported    | Supported    |
| Lossless (`VP8L`)                     | Supported    | Supported    |
| Alpha (`ALPH` with lossy, VP8L alpha) | Supported    | Supported    |
| Extended format header (`VP8X`)       | Supported    | Supported    |
| Animation (`ANIM`, `ANMF`)            | Supported    | Supported    |
| Metadata (`ICCP`, `EXIF`, `XMP `)     | Skipped      | Not written  |

The decoder and the encoder are written from the specifications, for the container and for the VP8 and VP8L bitstreams and the `ALPH` data alike; each frame of an animation is decoded as a still image would be. [`golang.org/x/image/webp`](https://pkg.go.dev/golang.org/x/image/webp) serves only as an independent control in the interoperability tests and benchmarks.

### AVIF

The decoder is an AV1 Main profile decoder, because the AOMedia Patent License covers only a decoder that conforms to every non-optional part of the AV1 specification; see [PATENTS.md](PATENTS.md). `Decode` is not exposed until it conforms.

| Feature                                                  | Decode       | Encode       |
| -------------------------------------------------------- | ------------ | ------------ |
| AV1 Main profile: 8-bit and 10-bit, 4:2:0 and monochrome | Planned      | 8-bit 4:2:0  |
| Film grain synthesis                                     | Planned      | Not in scope |
| Alpha auxiliary image                                    | Planned      | Planned      |
| AV1 High profile (4:4:4), Professional profile (12-bit)  | Later        | Not in scope |
| Grid (`grid`) derived images                             | Later        | Not in scope |
| Image sequences (`avis`)                                 | Not in scope | Not in scope |
| Metadata (ICC, Exif, XMP)                                | Skipped      | Not written  |

### Limitations

- `Decode` and `DecodeConfig` reject animated WebP and AVIF image sequences with an unsupported-feature error rather than decode them as their first frame, so callers can tell them apart from a still image. Animated WebP is decoded by `webp.DecodeAll` instead.
- A binary that includes the `avif` package must carry [AOM_PATENT_LICENSE](AOM_PATENT_LICENSE) in its legal notices, as Section 1.2.1 of that licence requires.
- Colour management is out of scope: ICC profiles and colour information boxes are not applied, and decoded pixels are returned in the coded colour space.
- Encoders target correct, conformant output first; compression efficiency and speed come after.

## API conventions

Each package follows `image/jpeg` and `image/png`, so that it is a drop-in for code using those packages.

```go
func Decode(r io.Reader) (image.Image, error)
func DecodeConfig(r io.Reader) (image.Config, error)
func Encode(w io.Writer, m image.Image, o *Options) error
```

Animated WebP is decoded and encoded by functions modelled on `image/gif`'s `DecodeAll` and `EncodeAll`, the standard library's precedent for animation:

```go
func DecodeAll(r io.Reader) (*Animation, error)
func DecodeAllConfig(r io.Reader) (AnimationConfig, error)
func EncodeAll(w io.Writer, a *Animation, o *Options) error
func (a *Animation) Canvases() iter.Seq2[int, *image.NRGBA]
```

- **Registration.** Importing a package registers its format with `image.RegisterFormat`, so a blank import makes `image.Decode` understand it. The `avif` package registers `"avif"` with its `ftyp` brand in its own `init`. The `webp` package registers `"webp"` in its own `init`, so `image.Decode` reads WebP with `webp.Decode`, with the checks and errors below. `golang.org/x/image/webp` registers the same name and magic, and `image.Decode` uses the first registered format whose magic matches, so a program that links both gets whichever registration comes first, which by the Go specification's initialization order is that of `golang.org/x/image/webp`; such a program calls `webp.Decode` directly where the checks matter.
- **Image types.** `Decode` returns the standard library type that matches the coded data, converting only when none does: `*image.YCbCr` for opaque 8-bit lossy data, `*image.NYCbCrA` for 8-bit lossy data with alpha, `*image.Gray` for 8-bit monochrome, and `*image.NRGBA` for WebP lossless. The standard library has no YCbCr type deeper than 8 bits, so 10-bit AVIF is returned as `*image.NRGBA64`, or `*image.Gray16` when monochrome.
- **Options.** `Encode` and `EncodeAll` accept a nil `*Options` for defaults, which is lossy at `DefaultQuality`, 75, as in `image/jpeg`. `Quality` ranges from 1 to 100 as in `jpeg.Options`, and out-of-range values are clamped, so a zero `Quality` means 1. WebP additionally offers `Lossless`, which ignores `Quality`. `EncodeAll` applies the options to every frame, as `Encode` does to a still image.
- **Image bounds.** `Encode` accepts any image from 1 × 1 to the format's maximum, whose bounds need not start at the origin, and returns a `FormatError` for a nil or larger image before writing anything. `Decode` returns an image whose bounds start at the origin.
- **Alpha.** Alpha is preserved when present, exactly in lossy WebP as well, whose `ALPH` chunk is coded losslessly. An image whose alpha is fully opaque is encoded without an alpha channel. Lossless WebP also keeps the colour of fully transparent pixels, as `image/png` does, so that decoding returns exactly the pixels that were encoded. Lossy WebP does not keep it: the encoder replaces it, so that it costs nothing to code and does not bleed into the visible pixels at the edge.
- **Animation.** `DecodeAll` returns the frames as they are coded, as `image/gif` does: each `Frame` holds its image, whose bounds are its rectangle on the canvas, its duration, and its blending and disposal methods, and the `Animation` holds the canvas size, the loop count and the background colour. Frames as coded keep memory in proportion to the input and let an animation be encoded again without loss; whole canvases would cost frames × canvas pixels, which a small file can make very large. `Canvases` assembles the canvas as RFC 9649, Section 2.7.2, describes, one frame at a time into a single canvas that it updates in place; that canvas is as large as the `VP8X` chunk declares, whatever the size of the frames, so a caller checks `Animation.Config` against its budget before calling `Canvases`. The background colour is a hint that a viewer need not use, and `Canvases` uses transparent black instead, at the start and on disposal, as libwebp's `anim_dump` does. Frames are alpha-blended with the formula of Section 2.7.1.1 on the coded values, rounded to nearest, rather than in linear light as that section recommends, since colour management is out of scope. A frame duration of 0, whose meaning the specification leaves to the application, is returned as 0. `DecodeAll` also reads a still file, as one frame that covers the canvas, played once. `DecodeAllConfig` is to `DecodeAll` what `DecodeConfig` is to `Decode`: it returns an `AnimationConfig` with the canvas configuration, as `Animation.Config` holds it, the number of frames and the number of pixels of all the frames together, and reports a still file as its one frame, so that one check serves every file. `EncodeAll` takes an `Animation` of the same form and writes each frame as it is given, with its rectangle, duration, blending and disposal, so that `DecodeAll` returns it again; it returns a `FormatError`, before writing anything, for an animation without frames, a frame outside the canvas or at an odd offset, a canvas larger than the format's maximum, or a duration or loop count that its field cannot hold. Durations are rounded to the nearest millisecond. `EncodeAll` makes no choice of its own: it does not compare frames, reduce them to the rectangle that changes, or choose their blending, disposal or format, which an encoder such as `img2webp` searches for and the specification leaves to the encoder.
- **Errors.** Malformed input returns a `FormatError`, and valid input that uses a feature outside the scope returns an `UnsupportedError`, both string types as in `image/png`. A truncated stream returns `io.ErrUnexpectedEOF`. Errors from the `io.Reader` or `io.Writer` are returned as is.
- **Resource limits.** `DecodeConfig` reads only the headers; for WebP it reads past, without keeping, the chunks that precede the bitstream. `Decode` checks the dimensions from the headers before allocating the image and rejects ones that would overflow or exceed the format's maximum (16383 × 16383 for WebP, with an `UnsupportedError` for a larger `VP8X` canvas or `VP8L` image; the limit for AVIF is documented with the decoder). Memory use is proportional to the size of the input and of the image, and no allocation is sized from a field of the stream before the data it describes has been read: WebP's `Decode` reads the compressed data into memory as it arrives, and decodes it only once it is complete. Its lossless decoder also bounds the prefix code tables that a stream can ask for, at 4 bytes per pixel plus 16 MiB, and returns an `UnsupportedError` for a stream that needs more; `cwebp` output stays far below that. The image itself is still as large as its headers declare, and a file of a few dozen bytes can declare the largest one, about 1 GiB at 4 bytes per pixel for WebP's maximum. A caller decoding untrusted input therefore limits the bytes it reads and checks the size from `DecodeConfig` against its own budget before calling `Decode`, as the package documentation and example show. `DecodeAll` reads and checks every chunk and frame header of an animation before it decodes a frame, and returns an `UnsupportedError` for more than 65536 frames or for frames that hold more pixels together than the largest still image; its memory use is proportional to the size of the input and of the frames, whatever the canvas size. Those limits remain a ceiling for a caller that checks nothing. A caller with a smaller budget calls `DecodeAllConfig` first, which checks the same headers and returns the same errors for them without keeping or decoding a frame, and allocates a fixed amount whatever the input; it rejects an animation whose frame count, or whose frame pixels plus the canvas that `Canvases` adds, exceed its budget before calling `DecodeAll`. Reading an animation's headers means reading past every `ANMF` chunk to the end of the file, so the caller keeps the bytes that `DecodeAllConfig` reads, with `io.TeeReader`, and gives them to `DecodeAll` rather than reading the input twice, as the package example shows.
- **Concurrency and cancellation.** The packages keep no mutable state, so `Decode`, `DecodeConfig`, `DecodeAll`, `DecodeAllConfig`, `Encode` and `EncodeAll` may run in any number of goroutines at once, each with its own reader or writer. As in `image/jpeg` and `image/png`, they take no context: a reader that returns an error stops `Decode` while it is reading, but not once it is decoding, so a server bounds how many decodes run at once rather than relying on cancellation.

## License

[MIT](LICENSE). The MIT License grants no patent rights; see [PATENTS.md](PATENTS.md) for the patent terms that apply to WebP and AV1, and [THIRD_PARTY.md](THIRD_PARTY.md) for the provenance of third-party code and assets.
