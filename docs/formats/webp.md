# WebP

[Package documentation](https://pkg.go.dev/manael.org/x/image/webp). Behaviour, errors and resource limits are specified there. This page is the scope.

WebP is specified by [RFC 9649](https://www.rfc-editor.org/rfc/rfc9649.html). The lossy bitstream is VP8, [RFC 6386](https://www.rfc-editor.org/rfc/rfc6386.html). The decoder and the encoder are written from those specifications, for the container and for the VP8, VP8L and `ALPH` bitstreams alike. Each frame of an animation is decoded as a still image would be. [`golang.org/x/image/webp`](https://pkg.go.dev/golang.org/x/image/webp) is an independent control in the interoperability tests and benchmarks, not a dependency.

Images and canvases are at most 16383 × 16383 pixels.

## Support

Every row is released. There is no partial WebP feature in the current release.

| Feature                               | Decode    | Encode           |
| ------------------------------------- | --------- | ---------------- |
| Lossy (`VP8 `)                        | Supported | Supported        |
| Lossless (`VP8L`)                     | Supported | Supported        |
| Alpha (`ALPH` with lossy, VP8L alpha) | Supported | Supported        |
| Extended format header (`VP8X`)       | Supported | Supported        |
| Animation (`ANIM`, `ANMF`)            | Supported | Supported        |
| Metadata (`ICCP`, `EXIF`, `XMP `)     | Returned  | Written as given |

`Decode` and `DecodeConfig` return an `UnsupportedError` for an animated file, so a caller can tell it from a still image. `DecodeAll` decodes it, and also reads a still file as one frame.

## Encoder choices

The encoders leave out encoder-side methods claimed by patents in force. The WebM bitstream licence covers what the specifications require, so the encoders keep clear of the claimed ways of making the choices the specifications leave to an encoder, as [PATENTS.md](../../PATENTS.md) records.

The VP8L encoder finds its backward references in a single greedy pass, compared by match length, and never selects them again from a model of the references it found or by a cost of their distance.

The VP8L encoder chooses each predictor block's mode without weighing the modes of the blocks around it, fits the color transform without an estimate of entropy, and gives prefix code groups to fixed tiles rather than to clusters of blocks with similar statistics.

The VP8 encoder uses one quantizer and one loop filter level for the whole frame. Segmentation and per-macroblock loop filter adjustment are left out until [PATENTS.md](../../PATENTS.md) is checked against the claims that name them. Rate control, which would aim at a file size, is not implemented.

Each choice is a plain search whose cost the code states. `Options` offers no setting that trades size for speed. The encoders run in one goroutine. Goroutines are allowed by the [design](../design.md); these encoders have not been made to use them. There is no handwritten assembly or experimental SIMD.

How those choices compare with `cwebp` is in [Benchmarks](../benchmarks.md#webp). The checks against libwebp are in [CONTRIBUTING.md](../../CONTRIBUTING.md).
