# manael.org/x/image

[![Go Reference](https://pkg.go.dev/badge/manael.org/x/image.svg)](https://pkg.go.dev/manael.org/x/image)
[![CI](https://github.com/manaelproxy/image/actions/workflows/ci.yml/badge.svg)](https://github.com/manaelproxy/image/actions/workflows/ci.yml)

Pure Go image codecs for WebP and AVIF, written from the format specifications.

> **Status:** the `webp` package decodes and encodes still WebP images. The `avif` package exports no identifiers yet, and nothing marked "Planned" below is available until a release says so.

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

The first releases cover **still images only**.

### WebP

| Feature                               | Decode       | Encode       |
| ------------------------------------- | ------------ | ------------ |
| Lossy (`VP8 `)                        | Supported    | Supported    |
| Lossless (`VP8L`)                     | Supported    | Supported    |
| Alpha (`ALPH` with lossy, VP8L alpha) | Supported    | Supported    |
| Extended format header (`VP8X`)       | Supported    | Supported    |
| Animation (`ANIM`, `ANMF`)            | Not in scope | Not in scope |
| Metadata (`ICCP`, `EXIF`, `XMP `)     | Skipped      | Not written  |

The decoder checks the container itself and leaves the VP8 and VP8L bitstreams, and the `ALPH` data, to the maintained [`golang.org/x/image/webp`](https://pkg.go.dev/golang.org/x/image/webp) rather than duplicate it. The encoder is written from the specifications.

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

- Animated WebP and AVIF image sequences are rejected with an unsupported-feature error rather than decoded as their first frame, so callers can tell them apart from a still image.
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

- **Registration.** Importing a package registers its format with `image.RegisterFormat`, so a blank import makes `image.Decode` understand it. The `avif` package registers `"avif"` with its `ftyp` brand in its own `init`. The `webp` package imports `golang.org/x/image/webp`, whose `init` registers `"webp"`, and registers nothing itself: `image.Decode` uses the first registered format whose magic matches, which is always that one, so `image.Decode` reads WebP with `golang.org/x/image/webp` directly, and `webp.Decode` adds the checks and errors below.
- **Image types.** `Decode` returns the standard library type that matches the coded data, converting only when none does: `*image.YCbCr` for opaque 8-bit lossy data, `*image.NYCbCrA` for 8-bit lossy data with alpha, `*image.Gray` for 8-bit monochrome, and `*image.NRGBA` for WebP lossless. The standard library has no YCbCr type deeper than 8 bits, so 10-bit AVIF is returned as `*image.NRGBA64`, or `*image.Gray16` when monochrome.
- **Options.** `Encode` accepts a nil `*Options` for defaults, which is lossy at `DefaultQuality`, 75, as in `image/jpeg`. `Quality` ranges from 1 to 100 as in `jpeg.Options`, and out-of-range values are clamped, so a zero `Quality` means 1. WebP additionally offers `Lossless`, which ignores `Quality`.
- **Image bounds.** `Encode` accepts any image from 1 × 1 to the format's maximum, whose bounds need not start at the origin, and returns a `FormatError` for a nil or larger image before writing anything. `Decode` returns an image whose bounds start at the origin.
- **Alpha.** Alpha is preserved when present, exactly in lossy WebP as well, whose `ALPH` chunk is coded losslessly. An image whose alpha is fully opaque is encoded without an alpha channel. Lossless WebP also keeps the colour of fully transparent pixels, as `image/png` does, so that decoding returns exactly the pixels that were encoded. Lossy WebP does not keep it: the encoder replaces it, so that it costs nothing to code and does not bleed into the visible pixels at the edge.
- **Errors.** Malformed input returns a `FormatError`, and valid input that uses a feature outside the scope returns an `UnsupportedError`, both string types as in `image/png`. A truncated stream returns `io.ErrUnexpectedEOF`. Errors from the `io.Reader` or `io.Writer` are returned as is.
- **Resource limits.** `DecodeConfig` reads only the headers; for WebP it reads past, without keeping, the chunks that precede the bitstream. `Decode` checks the dimensions from the headers before allocating the image and rejects ones that would overflow or exceed the format's maximum (16383 × 16383 for WebP, with an `UnsupportedError` for a larger `VP8X` canvas or `VP8L` image; the limit for AVIF is documented with the decoder). Memory use is proportional to the size of the input and of the image, and no allocation is sized from a field of the stream before the data it describes has been read: WebP's `Decode` reads the compressed data into memory as it arrives, and decodes it only once it is complete. The image itself is still as large as its headers declare, and a file of a few dozen bytes can declare the largest one, about 1 GiB at 4 bytes per pixel for WebP's maximum. A caller decoding untrusted input therefore limits the bytes it reads and checks the size from `DecodeConfig` against its own budget before calling `Decode`, as the package documentation and example show.
- **Concurrency and cancellation.** The packages keep no mutable state, so `Decode`, `DecodeConfig` and `Encode` may run in any number of goroutines at once, each with its own reader or writer. As in `image/jpeg` and `image/png`, they take no context: a reader that returns an error stops `Decode` while it is reading, but not once it is decoding, so a server bounds how many decodes run at once rather than relying on cancellation.

## License

[MIT](LICENSE). The MIT License grants no patent rights; see [PATENTS.md](PATENTS.md) for the patent terms that apply to WebP and AV1, and [THIRD_PARTY.md](THIRD_PARTY.md) for the provenance of third-party code and assets.
