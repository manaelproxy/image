# manael.org/x/image

[![Go Reference](https://pkg.go.dev/badge/manael.org/x/image.svg)](https://pkg.go.dev/manael.org/x/image)
[![CI](https://github.com/manaelproxy/image/actions/workflows/ci.yml/badge.svg)](https://github.com/manaelproxy/image/actions/workflows/ci.yml)

Pure Go image codecs for WebP and AVIF, written from the format specifications.

> **Status:** the module layout and conventions are in place, but no codec is implemented yet. The packages export no identifiers, and nothing below is available until a release says so.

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
| Lossy (`VP8 `)                        | Planned      | Planned      |
| Lossless (`VP8L`)                     | Planned      | Planned      |
| Alpha (`ALPH` with lossy, VP8L alpha) | Planned      | Planned      |
| Extended format header (`VP8X`)       | Planned      | Planned      |
| Animation (`ANIM`, `ANMF`)            | Not in scope | Not in scope |
| Metadata (`ICCP`, `EXIF`, `XMP `)     | Skipped      | Not written  |

### AVIF

| Feature                                          | Decode       | Encode       |
| ------------------------------------------------ | ------------ | ------------ |
| Single still image, 8-bit, 4:2:0 / 4:4:4 / 4:0:0 | Planned      | Planned      |
| Alpha auxiliary image                            | Planned      | Planned      |
| Image sequences (`avis`)                         | Not in scope | Not in scope |
| Grid (`grid`) derived images                     | Later        | Not in scope |
| 10-bit and 12-bit, HDR transfer characteristics  | Later        | Not in scope |
| Film grain synthesis                             | Later        | Not in scope |
| Metadata (ICC, Exif, XMP)                        | Skipped      | Not written  |

### Limitations

- Animated WebP and AVIF image sequences are rejected with an unsupported-feature error rather than decoded as their first frame, so callers can tell them apart from a still image.
- Colour management is out of scope: ICC profiles and colour information boxes are not applied, and decoded pixels are returned in the coded colour space.
- Encoders target correct, conformant output first; compression efficiency and speed come after.

## API conventions

Each package follows `image/jpeg` and `image/png`, so that it is a drop-in for code using those packages.

```go
func Decode(r io.Reader) (image.Image, error)
func DecodeConfig(r io.Reader) (image.Config, error)
func Encode(w io.Writer, m image.Image, o *Options) error
```

- **Registration.** Each package's `init` registers its format with `image.RegisterFormat` (`"webp"` with the `RIFF????WEBP` magic, `"avif"` with its `ftyp` brand), so a blank import makes `image.Decode` understand it.
- **Image types.** `Decode` returns the standard library type that matches the coded data without conversion: `*image.YCbCr` for opaque lossy data, `*image.NYCbCrA` for lossy data with alpha, and `*image.NRGBA` for WebP lossless.
- **Options.** `Encode` accepts a nil `*Options` for defaults. `Quality` ranges from 1 to 100 as in `jpeg.Options`, and out-of-range values are clamped. WebP additionally offers `Lossless`, which ignores `Quality`.
- **Alpha.** Alpha is preserved when present. An image whose alpha is fully opaque is encoded without an alpha channel.
- **Errors.** Malformed input returns a `FormatError`, and valid input that uses a feature outside the scope returns an `UnsupportedError`, both string types as in `image/png`. A truncated stream returns `io.ErrUnexpectedEOF`. Errors from the `io.Reader` or `io.Writer` are returned as is.
- **Resource limits.** `DecodeConfig` reads only the headers. `Decode` checks the dimensions from the headers before allocating the image and rejects ones that would overflow or exceed the format's maximum (16383 × 16383 for WebP; the limit for AVIF is documented with the decoder). Memory use is proportional to the image size, never to values read from the stream.

## License

[MIT](LICENSE). The MIT License grants no patent rights; see [PATENTS.md](PATENTS.md) for the patent terms that apply to WebP and AV1, and [THIRD_PARTY.md](THIRD_PARTY.md) for the provenance of third-party code and assets.
