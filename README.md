# manael.org/x/image

[![Go Reference](https://pkg.go.dev/badge/manael.org/x/image.svg)](https://pkg.go.dev/manael.org/x/image)
[![CI](https://github.com/manaelproxy/image/actions/workflows/ci.yml/badge.svg)](https://github.com/manaelproxy/image/actions/workflows/ci.yml)

Pure Go image codecs for WebP, AVIF, JPEG XL, PNG with its animation and HDR extensions, and Ultra HDR JPEG, written from the format specifications.

> **Status.** The module is v0.x, so the API may still change between minor versions until v1.0.0. Released packages decode and encode still WebP, AVIF, JPEG XL, PNG and Ultra HDR JPEG; animated WebP, PNG and JPEG XL; AVIF image sequences; HDR PNG, HDR AVIF and HDR JPEG XL; and gain maps in Ultra HDR, AVIF and JPEG XL. JPEG XL also recompresses a JPEG file losslessly and reconstructs it. A cell marked partial, "not in scope" or "later" in the [format documents](docs/formats.md) is not a released capability. Nothing is available until a release says so.

## Packages

| Package                       | Format         | Specification                                                                                                                                                                    |
| ----------------------------- | -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `manael.org/x/image/webp`     | WebP           | [RFC 9649](https://www.rfc-editor.org/rfc/rfc9649.html)                                                                                                                          |
| `manael.org/x/image/avif`     | AVIF           | [AV1 Image File Format](https://aomediacodec.github.io/av1-avif/), [AV1 Bitstream](https://aomediacodec.github.io/av1-spec/), [ITU-T H.273](https://www.itu.int/rec/T-REC-H.273) |
| `manael.org/x/image/jpegxl`   | JPEG XL        | [The JPEG XL Image Coding System](https://arxiv.org/abs/2506.05987) and [libjxl](https://github.com/libjxl/libjxl), in place of ISO/IEC 18181; see [Design](docs/design.md)       |
| `manael.org/x/image/png`      | PNG, APNG      | [PNG Specification (Third Edition)](https://www.w3.org/TR/png-3/), [ITU-T H.273](https://www.itu.int/rec/T-REC-H.273), [ITU-R BT.2100](https://www.itu.int/rec/R-REC-BT.2100)    |
| `manael.org/x/image/ultrahdr` | Ultra HDR JPEG | [Ultra HDR Image Format v1.1](https://developer.android.com/media/platform/hdr-image-format), [ITU-T T.81](https://www.itu.int/rec/T-REC-T.81)                                   |

All live in a single module, `manael.org/x/image`, and are versioned together. Code shared between them, or too specific to export, goes under `internal/`.

## Design

- **Specification first.** Each codec is written from its specification. JPEG XL and HDR gain maps are the exceptions, because the licence terms of ISO/IEC 18181 and ISO 21496-1 forbid using those texts with AI models. [Design](docs/design.md) states the sources that stand in for them.
- **Portable Go.** Production code builds with `CGO_ENABLED=0`: no cgo, assembly, or experimental SIMD. Dependencies are the standard library and maintained `golang.org/x` packages.
- **Untrusted input.** Malformed input returns an error. It does not panic, loop, or allocate without bound. Callers still impose their own limits; see the warning below.

## Supported formats

The matrix is a summary. Partial support and features that are not released are called out in the notes. The tables in the [format documents](docs/formats.md) are the scope.

| Package    | Still images                                      | Animation                                      | HDR                                      | Gain maps                          |
| ---------- | ------------------------------------------------- | ---------------------------------------------- | ---------------------------------------- | ---------------------------------- |
| `webp`     | Lossy and lossless, with alpha                    | Decode and encode                              | —                                        | —                                  |
| `avif`     | Decode every profile; encode is partial           | Decode sequences; encode is key frames only    | Decode and encode                        | Decode and encode                  |
| `jpegxl`   | Decode and encode; lossy tools are restricted     | Decode and encode, cropped to what changes     | Decode only; encoding is later           | Decode and encode                  |
| `png`      | As `image/png`                                    | Decode and encode                              | Decode and encode                        | —                                  |
| `ultrahdr` | SDR primary image, as `image/jpeg`                | —                                              | Gain-map rendition in linear light       | Decode, generate and encode        |

AVIF encoding is 8-bit or 10-bit, 4:2:0 or monochrome, not the High or Professional profiles and not inter frames. JPEG XL lossy encoding leaves out tools that [PATENTS.md](PATENTS.md) records, noise is not decoded or encoded, splines are decoded only, and CMYK is decoded only. JPEG XL HDR encoding is not released ([#31](https://github.com/manaelproxy/image/issues/31)).

## Installation

Go 1.26 or 1.27, the versions [CONTRIBUTING.md](CONTRIBUTING.md) lists:

```console
go get manael.org/x/image
```

The module builds with `CGO_ENABLED=0`.

## Usage

Importing `webp`, `avif` or `jpegxl` registers the format, so `image.Decode` reads it. `png` and `ultrahdr` do not register: a PNG file is read by `image/png`, and an Ultra HDR file's primary image by `image/jpeg`. Call the package functions for animation, HDR, gain maps and metadata. [API conventions](docs/api.md) states which.

```go
package main

import (
	"image"
	"log"
	"os"

	_ "manael.org/x/image/webp"
)

func main() {
	m, format, err := image.Decode(os.Stdin)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%s %v", format, m.Bounds())
}
```

`Encode` takes a nil `*Options` for lossy quality 75, as `image/jpeg` does. WebP and JPEG XL also offer lossless encoding. The package examples on pkg.go.dev show animation, HDR and a caller that bounds untrusted input.

## Performance

Figures are this module divided by the pinned reference, so a size under 1 is smaller. They are measurements of those runs on the corpus in `internal/imagetest`, not a bound on size, speed or memory, and not a promise that a later build matches them. [Benchmarks](docs/benchmarks.md) has the dates, versions, methodology and caveats. Lossy WebP, AVIF and JPEG XL still images are compared at equal SSIM on luma.

| Encoder                         | Reference                         | Size, corpus | Encode time, corpus   |
| ------------------------------- | --------------------------------- | ------------ | --------------------- |
| WebP lossy                      | `cwebp` 1.6.0                     | 0.93         | 3.0×, one core        |
| WebP lossless                   | `cwebp` 1.6.0                     | 1.01         | 1.4×, one core        |
| AVIF, measured as `av1.Encode`  | `avifenc` 1.4.2, `-s 6`           | 1.01         | 4.6×, one thread      |
| JPEG XL lossless                | `cjxl` 0.13.0, effort 7           | 0.88         | 11×, one thread       |
| JPEG XL lossy                   | `cjxl` 0.13.0, effort 7           | 1.15         | 2.0×, one thread      |
| Ultra HDR                       | `ultrahdr_app` 2.0.2              | 0.86         | 0.96×                 |

The AVIF row is not `avif.Encode`. The JPEG XL rows were measured before the still-image encoder wrote patches. Ultra HDR is not at equal quality. The gaps follow from [design choices](docs/design.md): patented encoder methods are left out, there is no handwritten SIMD, and the searches prefer a stated cost over peak speed.

## Untrusted input

Decoders are written for arbitrary bytes. Malformed input returns an error rather than panicking, looping, or allocating from a size that was not checked.

A file of a few dozen bytes can still declare the largest image the format allows, and the packages will allocate it. A program that decodes untrusted input limits the bytes it reads and checks the size from the format's config function against its own budget before it decodes. The ceilings in the package documentation are what the decoder itself refuses. They are not a guarantee that decoding arbitrary input is safe without a caller-side limit, and a measured allocation is not a bound for every file.

[Resource limits](docs/resource-limits.md) is the cross-package guidance. Each package's documentation, under "Untrusted input", is the budget for that package, with an example. A panic, a hang, or memory use beyond what the declared size accounts for is reported as [SECURITY.md](SECURITY.md) describes.

## Documentation

| Topic                                      | Where it is authoritative                                                                                          |
| ------------------------------------------ | ------------------------------------------------------------------------------------------------------------------ |
| Design principles                          | [docs/design.md](docs/design.md)                                                                                   |
| Codec scope and limitations                | [docs/formats.md](docs/formats.md)                                                                                 |
| Shared API conventions                     | [docs/api.md](docs/api.md)                                                                                         |
| One package's API, errors and safe use     | That package's documentation on [pkg.go.dev](https://pkg.go.dev/manael.org/x/image)                                |
| Benchmarks                                 | [docs/benchmarks.md](docs/benchmarks.md)                                                                           |
| Cross-package resource limits              | [docs/resource-limits.md](docs/resource-limits.md); package ceilings in the package documentation                  |
| Patents                                    | [PATENTS.md](PATENTS.md)                                                                                           |
| Third-party code and test assets           | [THIRD_PARTY.md](THIRD_PARTY.md)                                                                                   |
| Security reports                           | [SECURITY.md](SECURITY.md)                                                                                         |
| Building, testing, specifications          | [CONTRIBUTING.md](CONTRIBUTING.md)                                                                                 |

## License

[MIT](LICENSE). The MIT License grants no patent rights; see [PATENTS.md](PATENTS.md) for the patent terms that apply to WebP, AV1, APNG, HDR PNG, HDR gain maps and Ultra HDR, and [THIRD_PARTY.md](THIRD_PARTY.md) for the provenance of third-party code and assets.

A binary that includes the `avif` package must carry [AOM_PATENT_LICENSE](AOM_PATENT_LICENSE) in its legal notices, as Section 1.2.1 of that licence requires.

The static dictionary and the other tables of RFC 7932 in `internal/brotli`, which the `jpegxl` package uses, are Code Components of the RFC, which the IETF Trust licenses under the Revised BSD License; a binary that includes the `jpegxl` package reproduces the notice that `internal/brotli/doc.go` carries in its legal notices, as that licence requires, and [THIRD_PARTY.md](THIRD_PARTY.md) records their origin.

This product includes Gain Map technology under license by Adobe. The `ultrahdr` package, the gain map functions of the `avif` package and the HDR gain map code under `internal/gainmap` that they use carry the notice that Adobe's Gain Map Specification Patent License requires.
