# Changelog

## [0.2.2](https://github.com/manaelproxy/image/compare/v0.2.1...v0.2.2) (2026-12-06)


### Features

* **jpegxl:** decode JPEG XL gain maps ([f39ab26](https://github.com/manaelproxy/image/commit/f39ab2688e0594f718173c3be7cd231c5acdccca)), closes [#479](https://github.com/manaelproxy/image/issues/479)
* **jpegxl:** decode JPEG XL gain maps ([#487](https://github.com/manaelproxy/image/issues/487)) ([f39ab26](https://github.com/manaelproxy/image/commit/f39ab2688e0594f718173c3be7cd231c5acdccca))
* **jpegxl:** encode JPEG XL gain maps ([da10f65](https://github.com/manaelproxy/image/commit/da10f653fd51c0c0f3cc6b54f1cf9112379c3c01)), closes [#480](https://github.com/manaelproxy/image/issues/480)
* **jpegxl:** encode JPEG XL gain maps ([#489](https://github.com/manaelproxy/image/issues/489)) ([da10f65](https://github.com/manaelproxy/image/commit/da10f653fd51c0c0f3cc6b54f1cf9112379c3c01))

## [0.2.1](https://github.com/manaelproxy/image/compare/v0.2.0...v0.2.1) (2026-12-06)


### Features

* **jpegxl:** decode animated JPEG XL images ([#469](https://github.com/manaelproxy/image/issues/469)) ([a061694](https://github.com/manaelproxy/image/commit/a061694f13ee2bd194969a7ca4292a138b8e0d20)), closes [#419](https://github.com/manaelproxy/image/issues/419)
* **jpegxl:** decode CMYK JPEG XL images ([#475](https://github.com/manaelproxy/image/issues/475)) ([fb623fb](https://github.com/manaelproxy/image/commit/fb623fb284f370699981cbf9e4888211bb4a2657)), closes [#428](https://github.com/manaelproxy/image/issues/428)
* **jpegxl:** decode frames that upsample their colour channels ([#474](https://github.com/manaelproxy/image/issues/474)) ([f05d6db](https://github.com/manaelproxy/image/commit/f05d6dbc7b9f1d598bf40bc2a7cd9538aa5b4efd)), closes [#425](https://github.com/manaelproxy/image/issues/425)
* **jpegxl:** decode JPEG XL patches ([#477](https://github.com/manaelproxy/image/issues/477)) ([cb90423](https://github.com/manaelproxy/image/commit/cb90423f0f8f900e8e4178bd30a092594d7adca0)), closes [#422](https://github.com/manaelproxy/image/issues/422)
* **jpegxl:** decode JPEG XL splines ([#486](https://github.com/manaelproxy/image/issues/486)) ([afe47e7](https://github.com/manaelproxy/image/commit/afe47e7a03952a31f3d36a6f5f8585ad70db51f6)), closes [#423](https://github.com/manaelproxy/image/issues/423)
* **jpegxl:** decode YCbCr in Modular frames ([#473](https://github.com/manaelproxy/image/issues/473)) ([339dea7](https://github.com/manaelproxy/image/commit/339dea7588c4bc4db113674d7aaa4944ed7ce4f2)), closes [#426](https://github.com/manaelproxy/image/issues/426)
* **jpegxl:** encode animated JPEG XL images with EncodeAll ([#470](https://github.com/manaelproxy/image/issues/470)) ([22d65e7](https://github.com/manaelproxy/image/commit/22d65e76d2a02b1e9161932aaabd7791b8ee6ca0)), closes [#420](https://github.com/manaelproxy/image/issues/420)
* **jpegxl:** encode repeated content as patches ([#478](https://github.com/manaelproxy/image/issues/478)) ([90f8d26](https://github.com/manaelproxy/image/commit/90f8d26be17075ea1184c72debf40d8da117aa1e)), closes [#430](https://github.com/manaelproxy/image/issues/430)
* **jpegxl:** render spot colour channels into the colour ([#476](https://github.com/manaelproxy/image/issues/476)) ([4a86f9a](https://github.com/manaelproxy/image/commit/4a86f9a1652f216512a2171fc2609caa26af9e18)), closes [#427](https://github.com/manaelproxy/image/issues/427)
* **jpegxl:** write animation frames over the region that changes ([#472](https://github.com/manaelproxy/image/issues/472)) ([ce884be](https://github.com/manaelproxy/image/commit/ce884be8bc90660716fbabb597f07bef878dc1ac)), closes [#429](https://github.com/manaelproxy/image/issues/429)

## [0.2.0](https://github.com/manaelproxy/image/compare/v0.1.6...v0.2.0) (2026-12-05)


### ⚠ BREAKING CHANGES

* **png:** the `apng` and `hdrpng` packages are removed. Use `png` instead: `apng.DecodeAll`, `DecodeAllConfig` and `EncodeAll` become `png.DecodeAll`, `DecodeAllConfig` and `EncodeAll`, with `Animation.Color.ICCProfile` in place of `Animation.ICCProfile`, and `hdrpng.Decode`, `DecodeConfig`, `Encode`, `Image` and `Config` become `png.DecodeHDR`, `DecodeHDRConfig`, `EncodeHDR`, `HDRImage` and `HDRConfig`.

### Features

* **avif:** decode AV1 High and Professional profile images ([#454](https://github.com/manaelproxy/image/issues/454)) ([a6f6328](https://github.com/manaelproxy/image/commit/a6f6328fb0add997c530dc3ee8bcb0c1511e94a2)), closes [#58](https://github.com/manaelproxy/image/issues/58)
* **avif:** decode gain maps ([#457](https://github.com/manaelproxy/image/issues/457)) ([2c0a59e](https://github.com/manaelproxy/image/commit/2c0a59e7359b7fc50beacc6ccc649c787bb67358)), closes [#451](https://github.com/manaelproxy/image/issues/451)
* **avif:** decode grid derived images ([#438](https://github.com/manaelproxy/image/issues/438)) ([ebf4f40](https://github.com/manaelproxy/image/commit/ebf4f40828a9178caaf105cfbd753383b629a9a7)), closes [#57](https://github.com/manaelproxy/image/issues/57)
* **avif:** encode gain maps ([#462](https://github.com/manaelproxy/image/issues/462)) ([10c52ca](https://github.com/manaelproxy/image/commit/10c52caa5729f0b37c9a9cbf9b53f3a1fffaaa5a)), closes [#452](https://github.com/manaelproxy/image/issues/452)
* **jpegxl:** decode high-bit-depth and HDR images with DecodeHDR ([#463](https://github.com/manaelproxy/image/issues/463)) ([731ea07](https://github.com/manaelproxy/image/commit/731ea071aeaabd0da2066e1cbfc68c17101cd01e)), closes [#460](https://github.com/manaelproxy/image/issues/460)
* **jpegxl:** decode still images of several frames ([#464](https://github.com/manaelproxy/image/issues/464)) ([dcb1d19](https://github.com/manaelproxy/image/commit/dcb1d191e8256cc3222314d94c5dd69250241ec0)), closes [#418](https://github.com/manaelproxy/image/issues/418)
* **jpegxl:** decode XYB-encoded PQ and HLG images with DecodeHDR ([#468](https://github.com/manaelproxy/image/issues/468)) ([ec093e6](https://github.com/manaelproxy/image/commit/ec093e61e843da67da5917cc6681c859fcdeaf1f)), closes [#461](https://github.com/manaelproxy/image/issues/461)
* **jpegxl:** decompress Brotli-compressed Exif and XMP boxes ([#449](https://github.com/manaelproxy/image/issues/449)) ([664fac1](https://github.com/manaelproxy/image/commit/664fac1ff10b2f0b7327672684c5dd4b24bea95c)), closes [#400](https://github.com/manaelproxy/image/issues/400)
* **jpegxl:** parse JPEG files into the data that writes them again byte for byte ([#432](https://github.com/manaelproxy/image/issues/432)) ([73cf4f6](https://github.com/manaelproxy/image/commit/73cf4f689f40e434577a09a2c63c590419bbe4e7)), closes [#412](https://github.com/manaelproxy/image/issues/412)
* **jpegxl:** recompress JPEG files losslessly with RecompressJPEG ([#456](https://github.com/manaelproxy/image/issues/456)) ([98f3161](https://github.com/manaelproxy/image/commit/98f316167fcffa24747e32fa28e090f55478cdab)), closes [#415](https://github.com/manaelproxy/image/issues/415)
* **jpegxl:** reconstruct JPEG files with ReconstructJPEG ([#458](https://github.com/manaelproxy/image/issues/458)) ([df31d42](https://github.com/manaelproxy/image/commit/df31d428d1e08f4354c047b73d67b67c59f0d716)), closes [#416](https://github.com/manaelproxy/image/issues/416)
* **jpegxl:** report what decoding takes with DecodeAllConfig ([#459](https://github.com/manaelproxy/image/issues/459)) ([559e7d1](https://github.com/manaelproxy/image/commit/559e7d1d858f0c77fc2e3faf762fd9e3d62e851f)), closes [#417](https://github.com/manaelproxy/image/issues/417)
* **jxl:** recompress JPEG files losslessly to JPEG XL ([#447](https://github.com/manaelproxy/image/issues/447)) ([ef7a9f7](https://github.com/manaelproxy/image/commit/ef7a9f7193f4351900d13769ae56702e2142aa79)), closes [#413](https://github.com/manaelproxy/image/issues/413)
* **jxl:** reconstruct JPEG files from JPEG XL files ([#455](https://github.com/manaelproxy/image/issues/455)) ([0f5d00f](https://github.com/manaelproxy/image/commit/0f5d00ff60db8b5d348d1ea3ba605e91c8799d37)), closes [#414](https://github.com/manaelproxy/image/issues/414)
* **png:** merge apng and hdrpng into a png package ([#434](https://github.com/manaelproxy/image/issues/434)) ([e6483b7](https://github.com/manaelproxy/image/commit/e6483b7e024e4065bd4d9b8a2dd7c1a60350487f))


### Bug Fixes

* **jpegxl:** return unrounded colour of lossy frames in FloatImage ([#467](https://github.com/manaelproxy/image/issues/467)) ([313ff96](https://github.com/manaelproxy/image/commit/313ff96fd72efad59eaa01fe7a31843aad2164bb)), closes [#466](https://github.com/manaelproxy/image/issues/466)
* **jxlcontainer:** read 'jbrd' boxes between 'jxlp' boxes ([#448](https://github.com/manaelproxy/image/issues/448)) ([aa58fcc](https://github.com/manaelproxy/image/commit/aa58fcccb4883bbecef918ebf4c9ca66325ba764)), closes [#443](https://github.com/manaelproxy/image/issues/443)
* **jxl:** predict B from Y by default in VarDCT frames without XYB ([#465](https://github.com/manaelproxy/image/issues/465)) ([23faf99](https://github.com/manaelproxy/image/commit/23faf996d41fdbaa386a44245ff7f931c225b0a8)), closes [#444](https://github.com/manaelproxy/image/issues/444)

## [0.1.6](https://github.com/manaelproxy/image/compare/v0.1.5...v0.1.6) (2026-12-04)


### Features

* **av1:** encode 10-bit frames ([#390](https://github.com/manaelproxy/image/issues/390)) ([2b1c1b8](https://github.com/manaelproxy/image/commit/2b1c1b887b305994d51b80de3fc32238c84b5752)), closes [#386](https://github.com/manaelproxy/image/issues/386)
* **avif:** decode AVIF image sequences ([#391](https://github.com/manaelproxy/image/issues/391)) ([a4b435b](https://github.com/manaelproxy/image/commit/a4b435bd6959c9bb8b1111970b24b8fce65459b9)), closes [#383](https://github.com/manaelproxy/image/issues/383)
* **avif:** decode HDR AVIF images ([#402](https://github.com/manaelproxy/image/issues/402)) ([43c237a](https://github.com/manaelproxy/image/commit/43c237a4d4d415823986533330bc4b5e5d018d91)), closes [#388](https://github.com/manaelproxy/image/issues/388)
* **avif:** encode 16-bit images as 10-bit AVIF images ([#397](https://github.com/manaelproxy/image/issues/397)) ([fcd2529](https://github.com/manaelproxy/image/commit/fcd25294bda663cd65ec1ffbb34d8fcbc6e16e92)), closes [#387](https://github.com/manaelproxy/image/issues/387)
* **avif:** encode HDR AVIF images ([#406](https://github.com/manaelproxy/image/issues/406)) ([7d4c4e0](https://github.com/manaelproxy/image/commit/7d4c4e02d1a100f9fd20f86276d2bcb72f4a2776)), closes [#389](https://github.com/manaelproxy/image/issues/389)
* **avif:** encode image sequences with EncodeAll ([#408](https://github.com/manaelproxy/image/issues/408)) ([e243709](https://github.com/manaelproxy/image/commit/e2437090f494008a5e8e5152c6cbb242d555cba4)), closes [#385](https://github.com/manaelproxy/image/issues/385)
* **avif:** let callers bound image sequence decoding by their budget ([#399](https://github.com/manaelproxy/image/issues/399)) ([bec4120](https://github.com/manaelproxy/image/commit/bec4120e9ffed21a57466564d78d87dbecbab960)), closes [#384](https://github.com/manaelproxy/image/issues/384)
* **jpegxl:** add the public JPEG XL package ([#401](https://github.com/manaelproxy/image/issues/401)) ([79fe797](https://github.com/manaelproxy/image/commit/79fe79788b479f58a4e05c922984ec3dc633e2ee)), closes [#28](https://github.com/manaelproxy/image/issues/28)
* **jxl:** add fixed MA trees with the left and top predictors ([#392](https://github.com/manaelproxy/image/issues/392)) ([6aec6ad](https://github.com/manaelproxy/image/commit/6aec6ad605c7a73751abf329aae83cd22b35e08f)), closes [#361](https://github.com/manaelproxy/image/issues/361)


### Bug Fixes

* **jpegxl:** bound what decoding does by the size of the image ([#411](https://github.com/manaelproxy/image/issues/411)) ([01fd71c](https://github.com/manaelproxy/image/commit/01fd71c5bbf43370a8dc067c67f0f77f5bd1d847)), closes [#81](https://github.com/manaelproxy/image/issues/81)
* **jpegxl:** return the 32-bit sample limit of Decode from DecodeConfig ([#409](https://github.com/manaelproxy/image/issues/409)) ([815cf80](https://github.com/manaelproxy/image/commit/815cf80a3cb74d8b6161bff288b2782e885fe2ca)), closes [#407](https://github.com/manaelproxy/image/issues/407)

## [0.1.5](https://github.com/manaelproxy/image/compare/v0.1.4...v0.1.5) (2026-12-03)


### Features

* **apng:** return ICC profiles, Exif and XMP from APNG decoding ([#319](https://github.com/manaelproxy/image/issues/319)) ([8866ac1](https://github.com/manaelproxy/image/commit/8866ac1920301f63f2f3108d72675627e0ca718f)), closes [#282](https://github.com/manaelproxy/image/issues/282)
* **apng:** write ICC profiles, Exif and XMP in APNG output ([#313](https://github.com/manaelproxy/image/issues/313)) ([dbe03c3](https://github.com/manaelproxy/image/commit/dbe03c35b28641d63305c7aafe412cbd1630252f)), closes [#281](https://github.com/manaelproxy/image/issues/281)
* **av1:** apply CDEF to decoded frames ([#239](https://github.com/manaelproxy/image/issues/239)) ([6bc3d6e](https://github.com/manaelproxy/image/commit/6bc3d6e6dd113af644c44082c4f93be67e214567)), closes [#193](https://github.com/manaelproxy/image/issues/193)
* **av1:** apply loop restoration to decoded frames ([#244](https://github.com/manaelproxy/image/issues/244)) ([4f93678](https://github.com/manaelproxy/image/commit/4f93678af3b4e32182cc843e8720d2e17ff4a3e3)), closes [#195](https://github.com/manaelproxy/image/issues/195)
* **av1:** apply superres upscaling to decoded frames ([#242](https://github.com/manaelproxy/image/issues/242)) ([ed49cbb](https://github.com/manaelproxy/image/commit/ed49cbb451ff921dc013a1a69fb0e0a0f46a5ab4)), closes [#194](https://github.com/manaelproxy/image/issues/194)
* **av1:** apply the loop filter to decoded frames ([#238](https://github.com/manaelproxy/image/issues/238)) ([929aa2f](https://github.com/manaelproxy/image/commit/929aa2f85601eb984ba297c2a490c0d78fac3e1c)), closes [#192](https://github.com/manaelproxy/image/issues/192)
* **av1:** decode 10-bit Main profile frames ([#231](https://github.com/manaelproxy/image/issues/231)) ([1756c62](https://github.com/manaelproxy/image/commit/1756c623cc39969eaa2bb6480c176e3c27a99ac1)), closes [#191](https://github.com/manaelproxy/image/issues/191)
* **av1:** decode compound prediction and skip mode ([#349](https://github.com/manaelproxy/image/issues/349)) ([a1c316a](https://github.com/manaelproxy/image/commit/a1c316aa689f7fb85919026085ce6a16cef2b7c3)), closes [#324](https://github.com/manaelproxy/image/issues/324)
* **av1:** decode filter intra, the intra edge filter and chroma from luma ([#218](https://github.com/manaelproxy/image/issues/218)) ([d6ffffc](https://github.com/manaelproxy/image/commit/d6ffffc84292eb8b4aecaac41f9c43f8b3127a39)), closes [#186](https://github.com/manaelproxy/image/issues/186)
* **av1:** decode inter frames predicted from one reference by translation ([#334](https://github.com/manaelproxy/image/issues/334)) ([8a06f8e](https://github.com/manaelproxy/image/commit/8a06f8ea06a1004071adf7ac7efa7be21a735f6f)), closes [#321](https://github.com/manaelproxy/image/issues/321)
* **av1:** decode inter frames that predict from references of another size ([#344](https://github.com/manaelproxy/image/issues/344)) ([c838268](https://github.com/manaelproxy/image/commit/c8382685b79d5e5caa2b5832a11fbbd12aac3196)), closes [#322](https://github.com/manaelproxy/image/issues/322)
* **av1:** decode inter frames with temporal motion vectors ([#347](https://github.com/manaelproxy/image/issues/347)) ([0442133](https://github.com/manaelproxy/image/commit/044213314f3396b2f6ecd244107ced9ec10a8433)), closes [#323](https://github.com/manaelproxy/image/issues/323)
* **av1:** decode masked compound and inter-intra prediction ([#352](https://github.com/manaelproxy/image/issues/352)) ([594f899](https://github.com/manaelproxy/image/commit/594f8991b182df4938f2e9e18ee4c21d88a3cf15)), closes [#325](https://github.com/manaelproxy/image/issues/325)
* **av1:** decode overlapped block motion compensation ([#353](https://github.com/manaelproxy/image/issues/353)) ([6109a74](https://github.com/manaelproxy/image/commit/6109a74415065b4f1f024a9dad98c9b154bea01f)), closes [#326](https://github.com/manaelproxy/image/issues/326)
* **av1:** decode palette mode and intra block copy ([#222](https://github.com/manaelproxy/image/issues/222)) ([b08f8d3](https://github.com/manaelproxy/image/commit/b08f8d3ba0b8ba39fb7deca343b58f2b39afba4a)), closes [#187](https://github.com/manaelproxy/image/issues/187)
* **av1:** decode segmentation, delta q and delta lf ([#224](https://github.com/manaelproxy/image/issues/224)) ([0aa9bb6](https://github.com/manaelproxy/image/commit/0aa9bb601528b61a6fa6d876a13744e6a4053bb1)), closes [#188](https://github.com/manaelproxy/image/issues/188)
* **av1:** decode streams of intra frames with their reference frames ([#301](https://github.com/manaelproxy/image/issues/301)) ([4f3207f](https://github.com/manaelproxy/image/commit/4f3207ff537ec951b927e1f61a057ffab18b4d71)), closes [#274](https://github.com/manaelproxy/image/issues/274)
* **av1:** decode transform size selection ([#229](https://github.com/manaelproxy/image/issues/229)) ([c0d85ea](https://github.com/manaelproxy/image/commit/c0d85eaf88b783d516c5c32c845cde00109e879c)), closes [#190](https://github.com/manaelproxy/image/issues/190)
* **av1:** parse inter and switch frame headers against the reference frames ([#331](https://github.com/manaelproxy/image/issues/331)) ([7c28ae7](https://github.com/manaelproxy/image/commit/7c28ae7a5de3d1b26cb00b039ba71e2352974cb2)), closes [#320](https://github.com/manaelproxy/image/issues/320)
* **av1:** synthesize film grain in the output process ([#268](https://github.com/manaelproxy/image/issues/268)) ([66a1918](https://github.com/manaelproxy/image/commit/66a19185ab494901d4180480f1068876251e3a26)), closes [#53](https://github.com/manaelproxy/image/issues/53)
* **avif:** apply the transformative properties in decoding ([#371](https://github.com/manaelproxy/image/issues/371)) ([9659656](https://github.com/manaelproxy/image/commit/9659656e39ec975a9f4d943fc21869ae65846489)), closes [#367](https://github.com/manaelproxy/image/issues/367)
* **avif:** decode still AVIF images with Decode and DecodeConfig ([#368](https://github.com/manaelproxy/image/issues/368)) ([6ed8625](https://github.com/manaelproxy/image/commit/6ed862526afabfd34df6ee82d22b869fb529167e)), closes [#55](https://github.com/manaelproxy/image/issues/55)
* **avif:** encode still AVIF images with avif.Encode ([#255](https://github.com/manaelproxy/image/issues/255)) ([6d7cb2f](https://github.com/manaelproxy/image/commit/6d7cb2f4b4e80b32bab88ac38dddbb7d5276c9d8)), closes [#13](https://github.com/manaelproxy/image/issues/13)
* **avif:** let Options cap the goroutines an encode runs in ([#381](https://github.com/manaelproxy/image/issues/381)) ([8aed587](https://github.com/manaelproxy/image/commit/8aed58700bbcba6ec3618eaa73709982cc156f55)), closes [#339](https://github.com/manaelproxy/image/issues/339)
* **avif:** return ICC profiles, Exif and XMP from decoding ([#375](https://github.com/manaelproxy/image/issues/375)) ([6a2e8a2](https://github.com/manaelproxy/image/commit/6a2e8a27ab452e074bb65383b03fa214d7a6cbae)), closes [#283](https://github.com/manaelproxy/image/issues/283)
* **avif:** write ICC profiles, Exif and XMP when encoding ([#379](https://github.com/manaelproxy/image/issues/379)) ([dd13fe9](https://github.com/manaelproxy/image/commit/dd13fe976daf6f2cdc649d3bbed5944e2dbea90e)), closes [#278](https://github.com/manaelproxy/image/issues/278)
* **hdrpng:** return Exif and XMP from HDR PNG decoding ([#330](https://github.com/manaelproxy/image/issues/330)) ([3086fb1](https://github.com/manaelproxy/image/commit/3086fb1196568fd637129b897686e4de955837d2)), closes [#297](https://github.com/manaelproxy/image/issues/297)
* **hdrpng:** write Exif and XMP in HDR PNG output ([#328](https://github.com/manaelproxy/image/issues/328)) ([2d3964e](https://github.com/manaelproxy/image/commit/2d3964eb390db3fc7912b476d71a6585b2efc519)), closes [#296](https://github.com/manaelproxy/image/issues/296)
* **jxl:** apply RCT and palettes when encoding JPEG XL Modular streams ([#262](https://github.com/manaelproxy/image/issues/262)) ([3167f80](https://github.com/manaelproxy/image/commit/3167f80459279faee2512c00e25f03809a8976dd)), closes [#247](https://github.com/manaelproxy/image/issues/247)
* **jxl:** apply the restoration filters of JPEG XL frames ([#332](https://github.com/manaelproxy/image/issues/332)) ([6fc1b91](https://github.com/manaelproxy/image/commit/6fc1b9102a7f6148219e58b4d49823ce75bd2fb2)), closes [#307](https://github.com/manaelproxy/image/issues/307)
* **jxlcontainer:** read and write the JPEG XL container ([#219](https://github.com/manaelproxy/image/issues/219)) ([291dbc9](https://github.com/manaelproxy/image/commit/291dbc9e6b754e9f4be53dfaff784e843fa55e22)), closes [#130](https://github.com/manaelproxy/image/issues/130)
* **jxl:** decode JPEG XL entropy-coded streams, ICC profiles and permuted tables of contents ([#230](https://github.com/manaelproxy/image/issues/230)) ([e5e12f6](https://github.com/manaelproxy/image/commit/e5e12f622f8ce277ab7ac8b1d88f4f1430c217ad)), closes [#227](https://github.com/manaelproxy/image/issues/227)
* **jxl:** decode JPEG XL Modular frames of several groups and passes ([#241](https://github.com/manaelproxy/image/issues/241)) ([3a57ce9](https://github.com/manaelproxy/image/commit/3a57ce94e041774388eaa9f620b79c5c86297a18)), closes [#235](https://github.com/manaelproxy/image/issues/235)
* **jxl:** decode JPEG XL Modular still images to pixels ([#243](https://github.com/manaelproxy/image/issues/243)) ([640d710](https://github.com/manaelproxy/image/commit/640d710ad83d08b61eb6673727805c568a419fba)), closes [#236](https://github.com/manaelproxy/image/issues/236)
* **jxl:** decode JPEG XL VarDCT still images to pixels ([#336](https://github.com/manaelproxy/image/issues/336)) ([c6176ec](https://github.com/manaelproxy/image/commit/c6176ec81b2053116d979a199aa5eb766c35ad92)), closes [#308](https://github.com/manaelproxy/image/issues/308)
* **jxl:** decode the channels of JPEG XL Modular frames ([#237](https://github.com/manaelproxy/image/issues/237)) ([e335441](https://github.com/manaelproxy/image/commit/e335441dba273b77999df46bfd36d12e2a098be9)), closes [#233](https://github.com/manaelproxy/image/issues/233)
* **jxl:** decode the HF coefficients of JPEG XL VarDCT frames ([#314](https://github.com/manaelproxy/image/issues/314)) ([55bafd2](https://github.com/manaelproxy/image/commit/55bafd2a0018690f6462814fbda8cf798c9779e2)), closes [#305](https://github.com/manaelproxy/image/issues/305)
* **jxl:** decode the JPEG XL frame header and table of contents ([#223](https://github.com/manaelproxy/image/issues/223)) ([ea5941e](https://github.com/manaelproxy/image/commit/ea5941e7cde1e348627ff300e7fa4ededfaac285)), closes [#132](https://github.com/manaelproxy/image/issues/132)
* **jxl:** decode the JPEG XL image headers ([#221](https://github.com/manaelproxy/image/issues/221)) ([a783dc2](https://github.com/manaelproxy/image/commit/a783dc2b3e2de747e7a58102e796d63938fe064d)), closes [#131](https://github.com/manaelproxy/image/issues/131)
* **jxl:** decode the LF image and the HF metadata of JPEG XL VarDCT frames ([#310](https://github.com/manaelproxy/image/issues/310)) ([53a7bb3](https://github.com/manaelproxy/image/commit/53a7bb360a6f2a4af769d46df6ef09265ae1613f)), closes [#304](https://github.com/manaelproxy/image/issues/304)
* **jxl:** encode JPEG XL entropy-coded streams, ICC profiles and permuted tables of contents ([#232](https://github.com/manaelproxy/image/issues/232)) ([e3b0b9f](https://github.com/manaelproxy/image/commit/e3b0b9f723623b564f9606a69ceae4b89b4ab1c0)), closes [#228](https://github.com/manaelproxy/image/issues/228)
* **jxl:** encode JPEG XL Modular frames of several groups ([#270](https://github.com/manaelproxy/image/issues/270)) ([250f01a](https://github.com/manaelproxy/image/commit/250f01ae847a615d27ba36336875db766e4f2a09)), closes [#248](https://github.com/manaelproxy/image/issues/248)
* **jxl:** encode still images to JPEG XL Modular codestreams ([#284](https://github.com/manaelproxy/image/issues/284)) ([b77cfaf](https://github.com/manaelproxy/image/commit/b77cfaffd1fa92de925c6feefff34d17dc0fb77f)), closes [#249](https://github.com/manaelproxy/image/issues/249)
* **jxl:** encode still images to lossy JPEG XL VarDCT codestreams ([#346](https://github.com/manaelproxy/image/issues/346)) ([e2d6722](https://github.com/manaelproxy/image/commit/e2d672239dfd52ba4d934a841a8ff946567037fe)), closes [#342](https://github.com/manaelproxy/image/issues/342)
* **jxl:** encode the channels of JPEG XL Modular frames ([#251](https://github.com/manaelproxy/image/issues/251)) ([3990cba](https://github.com/manaelproxy/image/commit/3990cbab45521324cc3d2768f8ac56a9733e9234)), closes [#246](https://github.com/manaelproxy/image/issues/246)
* **jxl:** encode the HF coefficients of JPEG XL VarDCT frames ([#345](https://github.com/manaelproxy/image/issues/345)) ([5028b35](https://github.com/manaelproxy/image/commit/5028b35301b8b3b9a0e2b2bdc8c855422f2f834f)), closes [#341](https://github.com/manaelproxy/image/issues/341)
* **jxl:** encode the LF image and the HF metadata of JPEG XL VarDCT frames ([#343](https://github.com/manaelproxy/image/issues/343)) ([88378c2](https://github.com/manaelproxy/image/commit/88378c2a5f074cf7793f5a79218996b614eef968)), closes [#340](https://github.com/manaelproxy/image/issues/340)
* **jxl:** encode VarDCT frames with varblocks larger than DCT8 ([#369](https://github.com/manaelproxy/image/issues/369)) ([09b8646](https://github.com/manaelproxy/image/commit/09b86462f7d37ef41a203fc8f64ce988d0ba9c52)), closes [#357](https://github.com/manaelproxy/image/issues/357)
* **jxl:** estimate the colour correlation of VarDCT tiles ([#376](https://github.com/manaelproxy/image/issues/376)) ([28420f5](https://github.com/manaelproxy/image/commit/28420f53822a682733a3b1230f94ea7d61fbf486)), closes [#358](https://github.com/manaelproxy/image/issues/358)
* **jxl:** permute the coefficient orders of VarDCT frames ([#380](https://github.com/manaelproxy/image/issues/380)) ([9aa959e](https://github.com/manaelproxy/image/commit/9aa959efe3f67851ec64d3f60a76ef74c815a05a)), closes [#359](https://github.com/manaelproxy/image/issues/359)
* **jxl:** quantise VarDCT HF coefficients with a dead zone ([#364](https://github.com/manaelproxy/image/issues/364)) ([a671efd](https://github.com/manaelproxy/image/commit/a671efd9913dbc236603aef24b19f90aeecc04f1)), closes [#356](https://github.com/manaelproxy/image/issues/356)
* **jxl:** reconstruct the colour channels of JPEG XL VarDCT frames ([#329](https://github.com/manaelproxy/image/issues/329)) ([1e4d9b3](https://github.com/manaelproxy/image/commit/1e4d9b35f401811029fefcceae47a6583946cfd5)), closes [#306](https://github.com/manaelproxy/image/issues/306)
* **jxl:** undo the transforms of JPEG XL Modular streams ([#240](https://github.com/manaelproxy/image/issues/240)) ([3e3f8ed](https://github.com/manaelproxy/image/commit/3e3f8ed5c44cb8efa89c6a601603f1cee81fcc1b)), closes [#234](https://github.com/manaelproxy/image/issues/234)
* **ultrahdr:** return Exif and XMP from Ultra HDR decoding ([#335](https://github.com/manaelproxy/image/issues/335)) ([9df0830](https://github.com/manaelproxy/image/commit/9df0830e32cc97a5b86848b77f3d5cf4e0cf2163)), closes [#299](https://github.com/manaelproxy/image/issues/299)
* **ultrahdr:** write Exif and XMP in Ultra HDR output ([#333](https://github.com/manaelproxy/image/issues/333)) ([7ef1530](https://github.com/manaelproxy/image/commit/7ef1530f2714bf7c2cf87510e2bc7b2dd4d49a1b)), closes [#298](https://github.com/manaelproxy/image/issues/298)
* **webp:** return ICC profiles, Exif and XMP from WebP decoding ([#312](https://github.com/manaelproxy/image/issues/312)) ([085896d](https://github.com/manaelproxy/image/commit/085896dbdfd5154d1c2d538453509e71494cc5ca)), closes [#279](https://github.com/manaelproxy/image/issues/279)
* **webp:** write ICC profiles, Exif and XMP in WebP output ([#302](https://github.com/manaelproxy/image/issues/302)) ([238bf97](https://github.com/manaelproxy/image/commit/238bf973c2d30fbca57b243e812aadc566940f05)), closes [#277](https://github.com/manaelproxy/image/issues/277)


### Bug Fixes

* **avif:** bound what decoding allocates for the container and AV1 data ([#382](https://github.com/manaelproxy/image/issues/382)) ([aa00caa](https://github.com/manaelproxy/image/commit/aa00caa05f3027ad249b54090176b58ade6ee349)), closes [#75](https://github.com/manaelproxy/image/issues/75)
* **ultrahdr:** bound the memory of merging XMP in Ultra HDR encoding ([#338](https://github.com/manaelproxy/image/issues/338)) ([d010115](https://github.com/manaelproxy/image/commit/d0101156016df2fcb198a30c098f35257afdda4f)), closes [#337](https://github.com/manaelproxy/image/issues/337)


### Performance Improvements

* **av1:** decode the tiles of a frame in several goroutines ([#252](https://github.com/manaelproxy/image/issues/252)) ([45d14e0](https://github.com/manaelproxy/image/commit/45d14e06c14b8a22300b17c166467b8645d9c831))
* **jxl:** count the sizes of Modular stream candidates without writing them ([#351](https://github.com/manaelproxy/image/issues/351)) ([bc0e09e](https://github.com/manaelproxy/image/commit/bc0e09ed8a6629f672f90de1c4429c6eec1a323c)), closes [#293](https://github.com/manaelproxy/image/issues/293)
* **jxl:** share residuals across the candidates of the Modular encoder ([#354](https://github.com/manaelproxy/image/issues/354)) ([20d1f23](https://github.com/manaelproxy/image/commit/20d1f23d903f80201d555209f958f8f5a7514104)), closes [#350](https://github.com/manaelproxy/image/issues/350)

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
