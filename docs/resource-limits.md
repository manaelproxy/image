# Resource limits

Decoders take untrusted input. Malformed input returns an error and must not panic, loop, or allocate from a size read from the stream before that size is checked. That property does not remove the caller's own limit.

A file of a few dozen bytes can declare the largest image the format allows. The decoder then allocates that image, up to the ceiling the package documentation states. A program that decodes images from sources it does not trust therefore:

- limits the bytes it reads, for example with `io.LimitReader` or `http.MaxBytesReader`;
- calls the config function below first, and rejects a file whose declared size exceeds its budget before it decodes;
- keeps the bytes the config function read and gives them to the decoder, rather than reading the input twice;
- bounds how many decodes run at once.

The package examples show the pattern. The ceilings, the byte rates and which errors they return are authoritative in the package documentation, under "Untrusted input". This page does not restate them, and a measured consumption is not a guaranteed bound.

## Ceilings are not a caller's budget

Each package refuses some inputs with an `UnsupportedError`: an image past the format's maximum, too many frames, metadata past its bound, a JPEG XL frame whose patches draw more than 16 times its pixels, and the other cases the package lists. Those refusals are the decoder's own ceiling. A caller with a smaller budget still checks the size before decoding.

Where the package documentation gives a rate, such as a number of bytes per pixel the decoder allocates at most, that rate is a ceiling for a file the package accepts. It is the figure a caller multiplies by the size the config function reports. It is not a promise about a file the caller has not checked.

Some figures in the package documentation and in [Benchmarks](benchmarks.md) are measurements of particular files: the bytes allocated decoding the corpus, the resident set of one encode, the 160 bytes per `FramePixels` observed for the JPEG XL files that were checked. The `jpegxl` documentation says so. Those measurements are not a bound for every file, and they are not a reason to skip the caller's check. Peak resident set and benchmark allocations are how a change to an encoder is compared. They are not a limit the decoder enforces.

`vp8l.Decode` states the WebP lossless decoder's allowance for prefix codes and subresolution images, and returns an `UnsupportedError` past it. That allowance is part of the lossless decoder's ceiling. Reference output from `cwebp` stays within it. It does not cap the image the headers declare.

## Which function to call first

| Before calling                                      | Call first                                                                                         |
| --------------------------------------------------- | -------------------------------------------------------------------------------------------------- |
| `webp.Decode`                                       | `webp.DecodeConfig`                                                                                |
| `webp.DecodeAll`                                    | `webp.DecodeAllConfig`, and the canvas size times the frame count if every canvas is consumed     |
| `png.Decode`, `png.DecodeAll`, `png.DecodeHDR`      | `png.DecodeConfig`, `png.DecodeAllConfig` or `png.DecodeHDRConfig`                                 |
| `avif.Decode`, `avif.DecodeHDR`, `avif.DecodeGainMap` | `avif.DecodeFrameConfig` or `avif.DecodeHDRConfig`; the frame can be larger than the cropped image |
| `avif.DecodeAll`                                    | `avif.DecodeAllConfig`; a still file's frame size comes from `avif.DecodeFrameConfig`              |
| `jpegxl.Decode`, `jpegxl.DecodeAll`, `jpegxl.DecodeGainMap` | `jpegxl.DecodeAllConfig`, and its `FramePixels`                                              |
| `jpegxl.DecodeHDR`                                  | `jpegxl.DecodeHDRConfig`                                                                           |
| `jpegxl.RecompressJPEG`                             | `image/jpeg.DecodeConfig`                                                                          |
| `jpegxl.ReconstructJPEG`                            | `jpegxl.DecodeConfig`                                                                              |
| `ultrahdr.DecodeAll`                                | `image/jpeg.DecodeConfig` on the primary image                                                     |

`png.Canvases` and `webp.Canvases` yield the whole canvas for each frame. A caller that reads, copies or encodes each one does work in proportion to the frame count times the canvas size, which the pixel count of the frames does not bound. The `png` example checks that product.

`avif.Decode` allocates from the frame `DecodeFrameConfig` reports, not from the size `DecodeConfig` reports after a clean aperture. `jpegxl.DecodeConfig` does not bound a still image composited from many frames. `FramePixels` does.

`ultrahdr.Image.HDR`, `GenerateGainMap` and the PQ and HLG conversions can refuse an image that `DecodeAll` accepted, where an `int` cannot count the linear buffers. The `ultrahdr` documentation states when.

## Concurrency and cancellation

The packages keep no mutable state. `Decode`, `DecodeConfig`, `DecodeAll`, `DecodeAllConfig`, `Encode` and `EncodeAll`, in every package, and the gain-map, HDR, recompress and reconstruct functions, may run in any number of goroutines at once, each with its own reader or writer. `HDR`, `GenerateGainMap` and `EncodeGainMap` only read the images they are given, so several goroutines may call them on the same values as long as none of them changes those values. `Canvases` only reads the `Animation`. A caller stops it between frames by leaving the loop.

The AV1 encoder used by `avif.Encode`, `EncodeAll`, `EncodeHDR` and `EncodeGainMap` searches in up to `GOMAXPROCS` goroutines besides the caller, or up to `avif.Options.MaxGoroutines` if that is fewer, and writes the same bytes either way. Each extra goroutine holds scratch space while the encode runs. The AV1 decoder used by `avif.Decode` decodes the tiles of a frame in up to `GOMAXPROCS` goroutines, and in no more than the frame has tiles. A frame of one tile, which is what the encoder writes for an image up to 4096 samples wide and 4096 × 2304 samples in area, decodes in the caller's goroutine. The memory a decode holds does not grow with the number of tiles. The `avif` documentation states the scratch sizes.

Every other encoder and decoder runs in the goroutine that calls it.

A server that encodes many images at once bounds how many encodes run, as it bounds decodes. Bounding AVIF encodes to K calls does not bound them to K cores, because each may search in up to `GOMAXPROCS` goroutines. Such a server sets `MaxGoroutines` to keep each encode to fewer goroutines, and so to fewer cores and less scratch space, without lowering `GOMAXPROCS` for the whole program. When every core is already busy, searching one image in several goroutines adds the synchronisation of the wavefront and its scratch space, and not throughput. `MaxGoroutines` 1 keeps each encode to the caller's goroutine. The option plays the part of libavif's `maxThreads` and `avifenc`'s `-j`.

As in `image/jpeg` and `image/png`, the functions take no context. A reader that returns an error stops a decoder while it is reading, not once it is decoding. `ultrahdr.DecodeAll`, `avif.Decode`, `avif.DecodeGainMap`, `jpegxl.Decode` and `jpegxl.DecodeGainMap` read their input to the end before they decode, so such a reader stops them before they decode anything. `HDR` and `GenerateGainMap` run to the end once called. `ultrahdr.EncodeAll` and `avif.EncodeGainMap` compress both images before they write, so an error from the writer does not stop them early. A server bounds how many decodes and encodes run rather than relying on cancellation.

## Release check

Before a release, every decoder added or changed since the last release is reviewed against this page and against its package documentation: bounded allocation, no panics or unbounded loops on malformed input, a fuzz target, and documentation that tells the caller to apply its own limit. [CONTRIBUTING.md](../CONTRIBUTING.md) states that check. [SECURITY.md](../SECURITY.md) says what is reported when a decoder exceeds it.
