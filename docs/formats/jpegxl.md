# JPEG XL

[Package documentation](https://pkg.go.dev/manael.org/x/image/jpegxl). What returns an `UnsupportedError`, how frames are composited, and the resource limits are specified there. This page is the scope.

The decoder and the encoder are written from [the article by the authors of the format](https://arxiv.org/abs/2506.05987) and from [libjxl](https://github.com/libjxl/libjxl), as [Design](../design.md) explains, and checked against `cjxl`, `djxl` and `jxlinfo` from libjxl 0.13.0 and the files of its [conformance suite](https://github.com/libjxl/conformance), as [CONTRIBUTING.md](../../CONTRIBUTING.md) describes. Conformance to ISO/IEC 18181 is not claimed.

The package exposes `Decode`, `DecodeConfig`, `DecodeAll`, `DecodeAllConfig`, `DecodeHDR`, `DecodeHDRConfig`, `DecodeGainMap`, `GenerateGainMap`, `Encode`, `EncodeGainMap`, `EncodeAll`, `RecompressJPEG` and `ReconstructJPEG`, and registers `"jxl"` for a naked codestream and for a container file.

Exif and XMP that a file holds in Brotli-compressed `brob` boxes are decompressed by `internal/brotli`, a Brotli decoder written from [RFC 7932](https://www.rfc-editor.org/rfc/rfc7932.html). The notice that decoder carries is in the [README](../../README.md).

## Support

A qualifier is partial support. "Not in scope", "Not written" and "Later" are not released. "Later" is open work, including HDR encoding in [#31](https://github.com/manaelproxy/image/issues/31).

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
| Patches                                                          | Supported                 | Still images, by a fixed rule          |
| Splines                                                          | Supported                 | Not in scope                           |
| Noise                                                            | Later                     | Later                                  |
| YCbCr and chroma subsampling, VarDCT and Modular frames          | Supported                 | `RecompressJPEG` only                  |
| Upsampled colour and extra channels (`--resampling`)             | Supported                 | Not in scope                           |
| Floating-point samples, more than 16 bits                        | Supported, `DecodeHDR`    | Later                                  |
| PQ and HLG transfer functions                                    | Supported, `DecodeHDR`    | Later                                  |
| Gain map (`jhgm` box)                                            | `DecodeGainMap`           | `GenerateGainMap`, `EncodeGainMap`     |
| CMYK (CMYK ICC profile and black channel), without alpha         | `*image.CMYK`             | Not in scope                           |
| Spot colour channels                                             | Rendered into the colour  | Not in scope                           |
| Lossless JPEG recompression (`jbrd`)                             | Pixels, `ReconstructJPEG` | Supported, `RecompressJPEG`            |

`Decode` and `DecodeConfig` return an `UnsupportedError` for an animation. `DecodeAll` decodes it, coalesced, as `djxl` does by default. `Decode` returns an `UnsupportedError` for floating-point samples, integers of more than 16 bits, and PQ and HLG. `DecodeHDR` returns them. Encoding those is not released.

## Deliberate limitations

The lossy encoder writes no adaptive quantisation, no AFV varblocks, and no restoration filter, and its transforms stay inside 8 × 8 to 32 × 32. The lossless encoder takes its MA trees from a fixed set rather than learning one from the image. [PATENTS.md](../../PATENTS.md) records the claims, and [Benchmarks](../benchmarks.md#jpeg-xl) gives the sizes that follow. The still-image figures were measured before the encoder wrote patches, and have not been measured again.

`Decode` rejects a frame whose patches draw more than 16 times its pixels, which libjxl's decoder draws. The patches of a small frame can each cover the frame, so drawing them would take time that grows with the square of its size. The patches `cjxl` writes do not overlap. It also rejects patches that hold more blendings than the bound libjxl checks as the patches grow. `Encode` writes patches only by the fixed rule PATENTS.md records, and `EncodeAll` writes none.

`Decode` rejects splines whose estimated area exceeds the point at which libjxl's decoder warns and still draws. The hard bound on that estimate counts a fixed 2^32 pixels, so a small frame would otherwise ask for a draw cache of that size. `Encode` and `EncodeAll` write no splines.

`Decode` renders spot colour channels into the colour channels, as `djxl` does by default, and returns neither the channels nor the colour before them. The encoders write no spot colour channel.

`Decode` returns a CMYK image as an `*image.CMYK` of the inks it codes, without applying the ICC profile, and rejects one with an alpha channel, which `image.CMYK` cannot hold. The encoders write no CMYK image.

`EncodeAll` codes each frame after the first over one rectangle that replaces the canvas the frame before leaves, without the other blend modes, and a lossless animation frame is coded without the reversible colour transforms of still images. PATENTS.md gives the reasons. The files are larger than `cjxl`'s on the cropped sources, as the benchmarks record.

An ICC profile is written only on a lossless frame. The lossy encoder codes XYB, and the package has no colour management system to convert the colour to it.

`RecompressJPEG` leaves out choices `cjxl` makes from the statistics of the file, including the prediction of chroma from luma, and it keeps reconstruction data and metadata uncompressed. `ReconstructJPEG` writes the JPEG file again from a `jbrd` box. The package documentation lists the JPEG files both functions refuse.

Gain maps are the `jhgm` box, checked by the byte layout libjxl writes, because `cjxl` and `djxl` have no flag for one and the pinned tools are not a linkable library. Conformance to ISO 21496-1 is not claimed. The Adobe notice is in the package documentation and in the [README](../../README.md).
