# Changelog

## [0.1.4](https://github.com/manaelproxy/image/compare/v0.1.3...v0.1.4) (2026-12-01)


### Features

* extract shared HDR colour management with explicit SDR tone mapping ([#211](https://github.com/manaelproxy/image/issues/211)) ([8ad261b](https://github.com/manaelproxy/image/commit/8ad261b0e6e777f7754a6fd45fabd844965de907)), closes [#162](https://github.com/manaelproxy/image/issues/162)
* **hdrpng:** decode PNG images with HDR colour signalling ([#216](https://github.com/manaelproxy/image/issues/216)) ([9a8ba28](https://github.com/manaelproxy/image/commit/9a8ba289316d3b02fabf0f1bafa40b0d0caeab64)), closes [#213](https://github.com/manaelproxy/image/issues/213)
* **hdrpng:** encode PNG images with HDR colour signalling ([#217](https://github.com/manaelproxy/image/issues/217)) ([8fd1d1f](https://github.com/manaelproxy/image/commit/8fd1d1f7367615489c5378e28943003ee5a5b671)), closes [#214](https://github.com/manaelproxy/image/issues/214)
* **ycbcr:** convert decoded AV1 samples to RGB images for the AVIF decoder ([#215](https://github.com/manaelproxy/image/issues/215)) ([3db9df5](https://github.com/manaelproxy/image/commit/3db9df5a19060dbe32dc908b577da0d4520a109c)), closes [#209](https://github.com/manaelproxy/image/issues/209)
* **ycbcr:** convert RGB images to 8-bit AV1 samples for the AVIF encoder ([#210](https://github.com/manaelproxy/image/issues/210)) ([824ae09](https://github.com/manaelproxy/image/commit/824ae092dc7744bf769f26df6c23c3f435af58c4)), closes [#208](https://github.com/manaelproxy/image/issues/208)

## [0.1.3](https://github.com/manaelproxy/image/compare/v0.1.2...v0.1.3) (2026-11-30)


### Features

* **apng:** decode animated PNG images ([#135](https://github.com/manaelproxy/image/issues/135)) ([4df1d03](https://github.com/manaelproxy/image/commit/4df1d03239fdcfa7b9b24c199ca1a545a243d470)), closes [#46](https://github.com/manaelproxy/image/issues/46)
* **apng:** encode animated PNG images ([#141](https://github.com/manaelproxy/image/issues/141)) ([c4be1ad](https://github.com/manaelproxy/image/commit/c4be1ad1ea1380e40cc3309ba38e47df4b34fe1a)), closes [#47](https://github.com/manaelproxy/image/issues/47)
* **apng:** reduce frames to the region that changes ([#166](https://github.com/manaelproxy/image/issues/166)) ([d4f66a7](https://github.com/manaelproxy/image/commit/d4f66a71c443eb55a980679600d611af0c740beb)), closes [#140](https://github.com/manaelproxy/image/issues/140)
* **av1:** add AV1 bitstream primitives and symbol coding ([#146](https://github.com/manaelproxy/image/issues/146)) ([3c551f0](https://github.com/manaelproxy/image/commit/3c551f0116f8384a0bbdf32e5b840c1398876536))
* **av1:** add the inverse and forward transforms ([#159](https://github.com/manaelproxy/image/issues/159)) ([ff0b8d9](https://github.com/manaelproxy/image/commit/ff0b8d95f995c676f8e1c8bc4024d91d1f25a312))
* **av1:** choose encoder modes and quantizer from a quality setting ([#168](https://github.com/manaelproxy/image/issues/168)) ([e1d22c9](https://github.com/manaelproxy/image/commit/e1d22c98747623d67a8753618bec8c352693f2d3))
* **av1:** encode intra frames from block partitioning and intra prediction ([#155](https://github.com/manaelproxy/image/issues/155)) ([77c1c5e](https://github.com/manaelproxy/image/commit/77c1c5e8c66b369147f195f45389019b9fdca856))
* **av1:** quantize and code transform coefficients in the encoder ([#161](https://github.com/manaelproxy/image/issues/161)) ([1f15e3c](https://github.com/manaelproxy/image/commit/1f15e3c12b96e0d39dd615b524f37d54d492924c)), closes [#152](https://github.com/manaelproxy/image/issues/152)
* **gainmap:** apply HDR gain maps ([#149](https://github.com/manaelproxy/image/issues/149)) ([00d2c53](https://github.com/manaelproxy/image/commit/00d2c536b6022c3b122ac6c05f2932f82795fea8)), closes [#143](https://github.com/manaelproxy/image/issues/143)
* **gainmap:** generate HDR gain maps from SDR and HDR renditions ([#158](https://github.com/manaelproxy/image/issues/158)) ([fb1bcea](https://github.com/manaelproxy/image/commit/fb1bcead20c7c0a6e5df071bce91a0c5a033b869)), closes [#144](https://github.com/manaelproxy/image/issues/144)
* **heif:** read and write the AVIF still-image container ([#134](https://github.com/manaelproxy/image/issues/134)) ([f1f51b2](https://github.com/manaelproxy/image/commit/f1f51b2ee52f62481dfef64e2632ca25f93d039b))
* **ultrahdr:** decode Ultra HDR JPEG images ([#160](https://github.com/manaelproxy/image/issues/160)) ([34f6df6](https://github.com/manaelproxy/image/commit/34f6df65ec32e1487cf1900391a76e10c6d6415b)), closes [#49](https://github.com/manaelproxy/image/issues/49)
* **ultrahdr:** encode Ultra HDR JPEG images ([#167](https://github.com/manaelproxy/image/issues/167)) ([d21e235](https://github.com/manaelproxy/image/commit/d21e2356a6ff2519b98d6e0af7d9e6675d0d2383)), closes [#50](https://github.com/manaelproxy/image/issues/50)


### Bug Fixes

* **apng:** keep size arithmetic within a 32-bit int and test concurrent use ([#154](https://github.com/manaelproxy/image/issues/154)) ([6e6cb72](https://github.com/manaelproxy/image/commit/6e6cb72f5d6723d0b42896e4b177434921260b46)), closes [#85](https://github.com/manaelproxy/image/issues/85)
* **ultrahdr:** keep EncodeAll's file size within an int and test concurrent use ([#182](https://github.com/manaelproxy/image/issues/182)) ([2370e77](https://github.com/manaelproxy/image/commit/2370e77620cebb7a681475555e34af8efbe6709c)), closes [#91](https://github.com/manaelproxy/image/issues/91)
* **ultrahdr:** reject images whose linear buffers overflow an int ([#180](https://github.com/manaelproxy/image/issues/180)) ([1735410](https://github.com/manaelproxy/image/commit/1735410a529aaae469df25ac188b8725bb473a6e)), closes [#179](https://github.com/manaelproxy/image/issues/179)
* **ultrahdr:** reject JPEG images whose buffers overflow an int ([#178](https://github.com/manaelproxy/image/issues/178)) ([823bd89](https://github.com/manaelproxy/image/commit/823bd899bade8c99511971d6707368453d2c4303)), closes [#174](https://github.com/manaelproxy/image/issues/174)
* **ultrahdr:** skip stray bytes before markers and fuzz the decoder and encoder ([#171](https://github.com/manaelproxy/image/issues/171)) ([af7615b](https://github.com/manaelproxy/image/commit/af7615b21016ba26041f9b43b802e7155a4b40e9)), closes [#89](https://github.com/manaelproxy/image/issues/89)


### Performance Improvements

* **av1:** cost the encoder's coefficient levels without coding them ([#200](https://github.com/manaelproxy/image/issues/200)) ([09c4f0a](https://github.com/manaelproxy/image/commit/09c4f0a4cd28826e0d019ffe6292b28dad3c1978))
* **av1:** predict intra blocks a row at a time ([#204](https://github.com/manaelproxy/image/issues/204)) ([56548cd](https://github.com/manaelproxy/image/commit/56548cdb2397412337b82172c155167eb36ff909))
* **av1:** read the coefficient contexts from a padded level array ([#181](https://github.com/manaelproxy/image/issues/181)) ([e346fcd](https://github.com/manaelproxy/image/commit/e346fcd95a1edc30cce5633862a1e28d5fe0ea49))
* **av1:** search the encoder's superblocks in several goroutines ([#201](https://github.com/manaelproxy/image/issues/201)) ([73988b0](https://github.com/manaelproxy/image/commit/73988b008dfa182954ef741a1b9f171c9a45a856))
* **av1:** stop the encoder from reconstructing a chosen block again ([#202](https://github.com/manaelproxy/image/issues/202)) ([cdd98f7](https://github.com/manaelproxy/image/commit/cdd98f7e52345440618d2ff18d5837971f4817b6))
* **av1:** stop the encoder's search from coding chosen blocks again ([#196](https://github.com/manaelproxy/image/issues/196)) ([c59029c](https://github.com/manaelproxy/image/commit/c59029c535202181bc7205d6eb4ab251669936bc))
* **av1:** stop the encoder's search from copying BlockDecoded for every candidate ([#207](https://github.com/manaelproxy/image/issues/207)) ([b89a2aa](https://github.com/manaelproxy/image/commit/b89a2aa1f3bbafddd354a01f5c57ef69f2316579))
* **av1:** unroll the encoder's forward transforms for each length ([#175](https://github.com/manaelproxy/image/issues/175)) ([3366820](https://github.com/manaelproxy/image/commit/336682045511edf6e735874c94affd707428de72))
* **av1:** unroll the inverse transforms for each length ([#183](https://github.com/manaelproxy/image/issues/183)) ([fba9459](https://github.com/manaelproxy/image/commit/fba9459f31e312ecd367513f23b686d485cfd9bb))

## [0.1.2](https://github.com/manaelproxy/image/compare/v0.1.1...v0.1.2) (2026-11-29)


### Features

* **alph:** decode ALPH chunks ([#113](https://github.com/manaelproxy/image/issues/113)) ([e90b58f](https://github.com/manaelproxy/image/commit/e90b58fadb3520d88b7e962c92f81ce846e160f4)), closes [#109](https://github.com/manaelproxy/image/issues/109)
* **vp8:** choose B_PRED subblock intra prediction in the encoder ([#123](https://github.com/manaelproxy/image/issues/123)) ([add47f6](https://github.com/manaelproxy/image/commit/add47f6fb71ec319e708ce4ab3800d4be837821f)), closes [#117](https://github.com/manaelproxy/image/issues/117)
* **vp8:** choose modes and coefficient levels by rate-distortion cost ([#127](https://github.com/manaelproxy/image/issues/127)) ([9d4df4a](https://github.com/manaelproxy/image/commit/9d4df4add51384ebfd689fe11a168b092ba34be1)), closes [#118](https://github.com/manaelproxy/image/issues/118)
* **vp8:** decode VP8 key frames ([#112](https://github.com/manaelproxy/image/issues/112)) ([7db22cb](https://github.com/manaelproxy/image/commit/7db22cbf7db475bb731730eb51365bce0c01c162)), closes [#108](https://github.com/manaelproxy/image/issues/108)
* **vp8l:** choose transforms and block sizes by estimated entropy ([#126](https://github.com/manaelproxy/image/issues/126)) ([bf22ce0](https://github.com/manaelproxy/image/commit/bf22ce095ba268d0ca843b2a28648c90c5b6ad42)), closes [#119](https://github.com/manaelproxy/image/issues/119)
* **vp8l:** code the ARGB image with meta prefix codes over fixed tiles ([#128](https://github.com/manaelproxy/image/issues/128)) ([fe642a4](https://github.com/manaelproxy/image/commit/fe642a40a7fffeeb497fd562d1e1487ee4a22f5b)), closes [#120](https://github.com/manaelproxy/image/issues/120)
* **vp8l:** decode VP8L lossless bitstreams ([#111](https://github.com/manaelproxy/image/issues/111)) ([b85d6c0](https://github.com/manaelproxy/image/commit/b85d6c0dbe9337b63fd3126dd0f82b5ea0fa3854)), closes [#107](https://github.com/manaelproxy/image/issues/107)
* **webp:** add DecodeAllConfig to bound animated decoding ([#115](https://github.com/manaelproxy/image/issues/115)) ([f5d617d](https://github.com/manaelproxy/image/commit/f5d617dada7cca86d7be8a9d2981aaf1873708f1)), closes [#103](https://github.com/manaelproxy/image/issues/103)
* **webp:** decode animated images ([#104](https://github.com/manaelproxy/image/issues/104)) ([9103951](https://github.com/manaelproxy/image/commit/9103951a46ffb2920e8027bc9f8fe3327aada63e)), closes [#99](https://github.com/manaelproxy/image/issues/99)
* **webp:** decode with the internal VP8, VP8L and ALPH decoders ([#114](https://github.com/manaelproxy/image/issues/114)) ([794ef8d](https://github.com/manaelproxy/image/commit/794ef8da2daff6f50748d126e432cfa20d3ab85a)), closes [#110](https://github.com/manaelproxy/image/issues/110)
* **webp:** encode animated images ([#106](https://github.com/manaelproxy/image/issues/106)) ([23a1275](https://github.com/manaelproxy/image/commit/23a127553ae0b132ff9d70c6148f2d0314d1fef0)), closes [#100](https://github.com/manaelproxy/image/issues/100)

## [0.1.1](https://github.com/manaelproxy/image/compare/v0.1.0...v0.1.1) (2026-11-28)


### Features

* **webp:** add Encode, Decode and DecodeConfig ([#59](https://github.com/manaelproxy/image/issues/59)) ([a072af3](https://github.com/manaelproxy/image/commit/a072af38ccc9a7ff0758148e2983f4390a183db3)), closes [#7](https://github.com/manaelproxy/image/issues/7)

## 0.1.0 (2026-11-28)


### Features

* **vp8:** implement VP8 lossy key frame encoding ([#40](https://github.com/manaelproxy/image/issues/40)) ([2cf38c7](https://github.com/manaelproxy/image/commit/2cf38c74a1792fd41538d5af569acb0af7eb8fbc)), closes [#5](https://github.com/manaelproxy/image/issues/5)
* **vp8l:** implement VP8L lossless encoding ([#43](https://github.com/manaelproxy/image/issues/43)) ([9d16e75](https://github.com/manaelproxy/image/commit/9d16e753f127391017d41d97c563a6909c6d0d29)), closes [#4](https://github.com/manaelproxy/image/issues/4)
* **webp:** implement alpha channel encoding for lossy WebP ([#51](https://github.com/manaelproxy/image/issues/51)) ([9ee0863](https://github.com/manaelproxy/image/commit/9ee0863449916b4811694a40c346148fb99520c7)), closes [#6](https://github.com/manaelproxy/image/issues/6)
* **webp:** implement RIFF container writing ([#36](https://github.com/manaelproxy/image/issues/36)) ([c5526c2](https://github.com/manaelproxy/image/commit/c5526c211fd6eee593acd6f3d810a55ec937c442)), closes [#3](https://github.com/manaelproxy/image/issues/3)
