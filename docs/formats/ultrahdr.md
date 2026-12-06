# Ultra HDR

[Package documentation](https://pkg.go.dev/manael.org/x/image/ultrahdr). Container rules, the SDR fallback, metadata rewriting, errors and resource limits are specified there. This page is the scope.

An Ultra HDR JPEG file, as the [Ultra HDR Image Format v1.1](https://developer.android.com/media/platform/hdr-image-format) defines it, is a JPEG file whose primary image is an SDR rendition, followed by a gain map. The JPEG marker segments are those of [ITU-T T.81](https://www.itu.int/rec/T-REC-T.81). Gain-map details that the Android specification leaves to ISO 21496-1 are taken from [libultrahdr](https://github.com/google/libultrahdr), as [Design](../design.md) explains. Conformance to ISO 21496-1 is not claimed.

The package registers nothing. `image.Decode` reads the primary image with `image/jpeg`. `DecodeAll` reads the gain map.

## Support

"Unsupported" and "Not written" are not released. The other rows are released.

| Feature                                                                       | Decode                                         | Encode                                               |
| ----------------------------------------------------------------------------- | ---------------------------------------------- | ---------------------------------------------------- |
| SDR primary image, as `image/jpeg` decodes it                                 | Supported                                      | Supported, as `image/jpeg` encodes it                |
| Gain map image, single- and multi-channel, located by GContainer XMP or MPF   | Supported                                      | Supported, located by both                           |
| Gain map generated from SDR and HDR renditions                                | —                                              | Supported, from linear, PQ or HLG HDR                |
| hdrgm XMP metadata, single values and per-channel arrays                      | Supported                                      | Supported, written with ISO 21496-1                  |
| ISO 21496-1 metadata, preferred when both are present                         | Supported, minimum version 0                   | Supported, version 0                                 |
| HDR rendition for a given display boost                                       | Supported, in linear light                     | —                                                    |
| Colour profile of the primary image                                           | Kept; BT.709, Display P3, BT.2100 named        | Written as given; none generated                     |
| ISO 21496-1 metadata whose base image is the HDR rendition                    | Unsupported                                    | Not written                                          |
| Gain map applied in the colour space of the alternate rendition               | Unsupported unless it is the base image's      | Not written                                          |
| JPEG encodings that `image/jpeg` does not read (arithmetic, 12-bit, lossless) | Unsupported                                    | Not written; baseline, chroma 4:2:0, as `image/jpeg` |
| Metadata (Exif, XMP) of the primary image                                     | Returned; XMP serialized again with a gain map | Written; XMP merged into the container's packet      |

Both images are decoded and encoded by `image/jpeg`, so the primary image is exactly what `jpeg.Decode` returns for the file. The decoder reads and checks the container itself: the JPEG marker segments, the MPF segment, the GContainer directory, and the hdrgm XMP and ISO 21496-1 metadata. The gain map is applied by the formulas of the Android specification, sampled bilinearly, and checked against `ultrahdr_app`.

The encoder generates a single-channel gain map of a quarter of the base image's width and height, a gamma of 1.0 and offsets of 1/64, the defaults of the specification's tips. It writes the gain map's location as both a GContainer directory and an MPF segment, and the metadata as both hdrgm XMP and ISO 21496-1, holding the same values. It writes an ICC profile it is given and generates none.

A JPEG file without a usable gain map is returned as an image whose gain map is nil, with the reason in `GainMapError`, so the SDR image is still displayed. The package documentation states that fallback. The Adobe notice is in the package documentation and in the [README](../../README.md).

How the encoder compares with `ultrahdr_app` is in [Benchmarks](../benchmarks.md#ultra-hdr). The checks are in [CONTRIBUTING.md](../../CONTRIBUTING.md).
