# Changelog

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
