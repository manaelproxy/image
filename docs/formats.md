# Formats

Each page is the scope of one codec: what is released, what is partial, and what is not written yet. The package documentation is the contract for behaviour, errors and resource limits. [Design](design.md) is why the codecs are shaped this way, and [Benchmarks](benchmarks.md) is how the encoders compare with the reference codecs.

A cell that says Supported, Returned or Written, with no qualifier, is released. A qualifier in the cell is partial support and is part of the released behaviour only as far as the qualifier says. "Not in scope", "Not written", "Unsupported" and "Later" are not released capabilities. "Later" is work that is still open. "Not in scope" is a limit that is kept on purpose, often because [PATENTS.md](../PATENTS.md) leaves the tool out or because the package has no colour management system for it.

| Package    | Document                         | Package documentation                                      |
| ---------- | -------------------------------- | ---------------------------------------------------------- |
| `webp`     | [WebP](formats/webp.md)           | [pkg.go.dev/manael.org/x/image/webp](https://pkg.go.dev/manael.org/x/image/webp) |
| `avif`     | [AVIF](formats/avif.md)           | [pkg.go.dev/manael.org/x/image/avif](https://pkg.go.dev/manael.org/x/image/avif) |
| `jpegxl`   | [JPEG XL](formats/jpegxl.md)     | [pkg.go.dev/manael.org/x/image/jpegxl](https://pkg.go.dev/manael.org/x/image/jpegxl) |
| `png`      | [PNG](formats/png.md)             | [pkg.go.dev/manael.org/x/image/png](https://pkg.go.dev/manael.org/x/image/png) |
| `ultrahdr` | [Ultra HDR](formats/ultrahdr.md) | [pkg.go.dev/manael.org/x/image/ultrahdr](https://pkg.go.dev/manael.org/x/image/ultrahdr) |

`Decode` and `DecodeConfig` reject an animation rather than returning its first frame. `DecodeAll` decodes it. The same split applies to HDR images that `Decode` rejects and `DecodeHDR` returns. [API conventions](api.md) states the shared shape.
