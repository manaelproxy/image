# PNG

[Package documentation](https://pkg.go.dev/manael.org/x/image/png). Chunk rules, animation, HDR colour, metadata, errors and resource limits are specified there. This page is the scope.

The specification is the [PNG Specification (Third Edition)](https://www.w3.org/TR/png-3/), with [ITU-T H.273](https://www.itu.int/rec/T-REC-H.273) and [ITU-R BT.2100](https://www.itu.int/rec/R-REC-BT.2100) for the HDR code points.

`Decode`, `DecodeConfig` and `Encode` are those of `image/png`, so the package is a drop-in for it and `image.Decode` agrees with `png.Decode`. They read and write no colour chunk. The rest of the table is what `DecodeAll`, `DecodeHDR`, `EncodeAll` and `EncodeHDR` add.

## Support

"Unsupported" is not a released conversion. The other rows are released.

| Feature                                                                              | Decode                                                      | Encode                                                         |
| ------------------------------------------------------------------------------------ | ----------------------------------------------------------- | -------------------------------------------------------------- |
| Every colour type and bit depth, with `PLTE`, `tRNS` and Adam7 interlacing, alpha    | Supported, as `image/png` decodes them                      | Those `image/png` writes, without interlacing                  |
| Animation (`acTL`, `fcTL`, `fdAT`), default image in or out of it                    | Supported                                                   | Supported                                                      |
| Blending (`SOURCE`, `OVER`) and disposal (`NONE`, `BACKGROUND`, `PREVIOUS`)          | Supported                                                   | Supported, as each frame gives them                            |
| `cICP`, `mDCV` and `cLLI` (Section 11.3.2)                                           | Read and checked, kept as coded                             | Checked and written as given                                   |
| `iCCP`, `sRGB`, `gAMA` and `cHRM`                                                    | Read and checked, kept as coded; the profile is not applied | Checked and written as given; the profile is not read          |
| Linear light from sRGB, PQ or HLG, BT.709, Display P3 or BT.2100 primaries           | Supported, full range                                       | Encoded as PQ or HLG with its `cICP`                           |
| Linear light from an ICC profile, `gAMA` and `cHRM`, narrow range, other code points | Unsupported                                                 | —                                                              |
| HDR animation (`cICP`, `mDCV` and `cLLI` for every frame)                            | Supported; each canvas converts with `HDRImage.Linear`      | Supported; frames encoded by `LinearImage.PQ` or `HLG`         |
| Metadata (`eXIf`, `iTXt` with XMP)                                                   | Returned                                                    | Written as given                                               |
| Other text chunks                                                                    | Skipped                                                     | Not written                                                    |

The decoder reads and checks the chunks itself, from the specification, with one scanner for animations and still images, and decodes the default image and each frame with `image/png`. The samples are exactly those that `image/png` returns, and the zlib decompression, filtering and interlacing are the standard library's. A PNG file without an `acTL` chunk is read by `DecodeAll` as an animation of one frame.

The encoder writes the chunks itself and compresses each image with `image/png`. It writes the colour chunks as they are given, and checks them against PNG Third Edition before writing anything. It does not read an ICC profile, so giving one that matches the colour type is the caller's part.

The colour space used for linear light is the colour chunk of highest precedence. An ICC profile is not applied. The shared linear-light model is in [API conventions](../api.md#hdr-colour).

The decoder and the encoder are checked against FFmpeg's `apng` and `png` encoders and decoders, and the decoder also against `avifdec`, as [CONTRIBUTING.md](../../CONTRIBUTING.md) describes. The package registers nothing with `image.RegisterFormat`.
