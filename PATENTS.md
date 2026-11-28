# Patent Notes

This file records the patent terms that apply to the formats this module implements, and the decisions the project takes because of them. It is not legal advice, and it grants nothing: the [MIT License](LICENSE) covers copyright in this code only and carries no patent licence. Users who need certainty about patents should consult their own counsel.

The audit is repeated whenever a new format, bitstream feature, or licence document comes into scope, and this file is updated in the same pull request.

## WebP

### Sources

- **Specifications.** [RFC 9649](https://www.rfc-editor.org/rfc/rfc9649.html) defines the container, the lossless (VP8L) bitstream and the alpha chunk. The lossy bitstream is VP8, defined by [RFC 6386](https://www.rfc-editor.org/rfc/rfc6386.html).
- **IETF disclosures.** Google disclosed five US patents against the WebP draft (IETF IPR disclosures 5840 to 5844), all offered royalty free on the terms of the libwebp `PATENTS` grant: US 8,615,138 (sub-resolution images), US 8,160,372 and US 8,175,403 (backward reference selection), US 8,897,591 (adaptive loop filter) and US 9,924,161 (adaptive segmentation). For VP8, Google filed a blanket royalty-free statement (disclosure 1571).
- **Google's code grant.** The libvpx and libwebp `PATENTS` files grant a licence for "the copyrightable works that implement the WebM codecs distributed by Google as part of the WebM Project". It covers Google's code only, so an independent implementation cannot rely on it.
- **WebM bitstream licence.** The WebM Project's [bitstream licence](https://www.webmproject.org/license/bitstream/) grants a royalty-free licence to Google's necessarily infringed claims for "implementations of the WebM Specifications", defined as the specifications of the WebM codecs "as embodied in the source code to the WebM codecs or any written description of such specifications". It terminates for a licensee who brings patent litigation against an implementation of those specifications.

### Decisions

- **VP8 and VP8L rely on the WebM bitstream licence.** RFC 6386 and RFC 9649 are written descriptions of codecs that Google itself calls WebM codecs: the libwebp grant above describes libwebp as implementing "the WebM codecs distributed by Google as part of the WebM Project". The licence is not tied to Google's code, so it covers this implementation for Google's claims that the specifications necessarily infringe.
- **Encoders avoid encoder techniques the licence does not reach.** The bitstream licence covers only claims that the specification necessarily infringes, and the specification leaves an encoder free to choose its backward references however it likes. US 8,160,372 and US 8,175,403 (filed 2008; expected to expire in 2030 and 2031 according to Google Patents) claim ways of making that choice, so the VP8L encoder in `internal/vp8l` is designed against their claims, and the comment on its `backwardReferences` records how:
    - US 8,175,403 claims selecting backward references, building a statistical model of the distances and lengths selected, and using that model to select references again so as to minimise entropy, over one iteration or several (independent claims 1, 7, 12, 18, 23, 25 and 31). The encoder takes a single greedy pass and compares candidates by match length alone; it estimates no entropy or bit cost, keeps no statistics of its references and never revisits them. The colour cache size is chosen afterwards and does not change the references.
    - US 8,160,372 claims selecting a backward reference aligned to the size of a data element and entropy coding it (independent claims 1, 9 and 17). Every VP8L backward reference is aligned in that sense, because the format counts distances and lengths in whole pixels (RFC 9649, Section 3.6.2.2), so a VP8L encoder cannot use the backward references the specification defines without practising those claims; the project relies on the bitstream licence for them, as for the format itself. The dependent claims add choices the specification does not dictate, choosing among references by a cost function of their distance (claims 5, 13 and 21) and preferring a locality order such as whole rows above (claims 6, 7, 14, 15, 22 and 23), and the encoder does neither.

  The same check applies to any other encoder-side search whose method the specification does not dictate.
- **The VP8 encoder keeps its own choices simple.** Its encoder-side methods are a squared-error choice among the four whole-macroblock intra prediction modes, scalar quantization with a dead zone, token probabilities counted from the frame being coded, and one loop filter level for the whole frame derived from the quantizer step size. It uses neither segmentation nor per-macroblock loop filter adjustment, the features that US 9,924,161 and US 8,897,591 are named after; a change that adds either, or another encoder-side search, repeats this check against the claims of those patents.
- **The VP8 encoder's use of alpha is fixed arithmetic, not a search.** For an image with alpha it weights each pixel by its alpha when subsampling chroma, leaves fully transparent pixels out of the squared error of the mode choice, sets their residual to the mean residual of the visible pixels in the same 4 × 4 block, and gives a transparent chroma sample next to a visible one the mean of its visible neighbours. Each is computed once from the source; none tries alternatives, adapts the loop filter or segments the frame.
- **The alpha encoder adds no method of its own.** The 'ALPH' chunk is part of RFC 9649 (Section 2.7.1.2), and its compressed form is a VP8L image-stream written by the same VP8L encoder, so the decisions above for VP8L cover it. The encoder applies neither the chunk's filtering methods nor level reduction, and chooses between the compressed and the raw values by their size alone.
- **Decoding is delegated to `golang.org/x/image/webp`.** A decoder carries out the decoding process that RFC 6386 and RFC 9649 define and makes no choices of its own, so it practises only what the specifications necessarily require, which the bitstream licence decision above covers. The `webp` package adds container checks around it and no decoding method.
- **The VP8 Patent Cross-License is not signed.** The WebM Project's [VP8 Patent Cross-License](https://www.webmproject.org/cross-license/) is an agreement for organisations licensing their own VP8 patents to each other. The project holds no patents, so it has nothing to contribute and does not need it.

## AVIF

### Sources

- **Specifications.** The [AV1 Bitstream & Decoding Process Specification](https://aomediacodec.github.io/av1-spec/) defines the coded image. The [AV1 Image File Format](https://aomediacodec.github.io/av1-avif/) (AVIF) v1.2.0 defines how it is stored in a HEIF container, and is an AOM Final Deliverable like AV1.
- **AOMedia Patent License 1.0.** AOMedia working group participants make their essential claims for each Final Deliverable available under the [AOMedia Patent License 1.0](https://aomedia.org/license/patent-license/), according to the [AOM legal page](https://aomedia.org/about/legal/), so the licence applies to AV1 and to AVIF. It attaches to implementations of the specification, not to a particular codebase, and has these conditions:
    - Section 1.2.1: the licence is reproduced in the root directory of source distributions, and in the documentation or legal notices of other distributions; and the licensee makes its own necessary claims available under it.
    - Section 1.3: the licence terminates for a licensee who sues over an implementation.
    - Section 2.3: a "Decoder" is one that "conforms fully with all non-optional portions of the Specification". Section 2.4: an "Encoder" is one that produces a bitstream a Decoder can decode. Section 2.6 covers components "only to the extent they are used as part of an Implementation".
- **AV1 conformance.** The AV1 specification defines decoder conformance by profile: a Main profile decoder decodes every stream with `seq_profile` 0, that is 8-bit and 10-bit 4:2:0 and monochrome. When film grain parameters are present, a conformant decoder "shall implement a film grain synthesis process", so film grain is not optional. The AVIF Baseline profile requires the AV1 Main profile.

### Decisions

- **`avif` exposes decoding only as a conformant AV1 Main profile decoder.** A decoder that handles only part of the Main profile is not a "Decoder" under Section 2.3, and its parts are not covered on their own under Section 2.6. The package therefore exposes `Decode` only once its AV1 decoder conforms to the Main profile, including 10-bit and monochrome streams, film grain synthesis, and the inter prediction tools that Main profile streams may use, even though the public API returns still images only. README.md lists the resulting scope.
- **The encoder may implement a subset.** An encoder is covered as long as its output is a conformant bitstream that a Decoder can decode, so the `avif` encoder can start with 8-bit 4:2:0 intra frames.
- **The licence text is shipped.** It is reproduced verbatim in [AOM_PATENT_LICENSE](AOM_PATENT_LICENSE), and README.md tells users that a binary embedding the `avif` package carries that text in its legal notices.
- **Claims outside the licence are not licensed by the project.** The licence binds only its licensors. Third parties have announced patent pools claiming patents essential to AV1, and the HEIF, MIAF and ISO Base Media File Format standards that AVIF builds on are ISO/IEC standards with their own patent declarations. The project takes no licence from them and takes no position on those claims; users who need certainty about them decide for themselves. The `avif` package implements only the parts of those container standards that AVIF requires.

## Required notices

- [AOM_PATENT_LICENSE](AOM_PATENT_LICENSE): the AOMedia Patent License 1.0, required by its Section 1.2.1 for an AV1 or AVIF implementation.

No other notice is required. If code or data from another project is incorporated later, any patent notice that comes with it is recorded in [THIRD_PARTY.md](THIRD_PARTY.md) and reproduced as its licence requires.
