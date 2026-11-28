# Patent Notes

This file records what the maintainers found when auditing the patent terms that apply to the formats this module implements. It is not legal advice, and it grants nothing: the [MIT License](LICENSE) covers copyright in this code only and carries no patent licence. Users who need certainty about patents should consult their own counsel.

The audit is repeated whenever a new format, bitstream feature, or licence document comes into scope, and this file is updated in the same pull request.

## WebP (VP8 and VP8L)

- **Specification.** [RFC 9649](https://www.rfc-editor.org/rfc/rfc9649.html) defines the container, the lossless (VP8L) bitstream and the alpha chunk. The lossy bitstream is VP8, defined by [RFC 6386](https://www.rfc-editor.org/rfc/rfc6386.html). IETF intellectual property disclosures for both are listed on the [IETF IPR page](https://datatracker.ietf.org/ipr/).
- **Google's code grants.** Google distributes libvpx and libwebp with an "Additional IP Rights Grant (Patents)" in each project's `PATENTS` file. Those grants are worded to cover "this implementation", that is, Google's own code. This module is an independent implementation and contains none of that code, so it does not rely on them and does not reproduce them.
- **VP8 bitstream licence.** Separately, the WebM Project's [bitstream licence](https://www.webmproject.org/license/bitstream/) grants a royalty-free patent licence, for Google's essential claims, to implementations of the WebM specifications, including written descriptions of them, so it is not tied to Google's code. It terminates for a licensee who brings patent litigation against an implementation of those specifications. It names the WebM codecs, which covers VP8; whether it also reaches the VP8L lossless bitstream and the WebP container, which are not WebM codecs, is an open item.
- **VP8 cross-licence.** The WebM Project also runs a [VP8 Patent Cross-License](https://www.webmproject.org/cross-license/) that organisations sign to license their own VP8-essential patents to each other. It is an agreement between signatories, not a licence attached to code, and nothing in this repository depends on signing it.

## AVIF (AV1)

- **Specification.** The [AV1 Bitstream & Decoding Process Specification](https://aomediacodec.github.io/av1-spec/) defines the coded image, and the [AV1 Image File Format](https://aomediacodec.github.io/av1-avif/) defines how it is stored in a HEIF container.
- **AOMedia Patent License 1.0.** Members of the Alliance for Open Media, and every licensee that distributes an implementation, license their claims necessary for AV1 royalty free under the [AOMedia Patent License 1.0](https://aomedia.org/license/patent-license/). The licence attaches to implementations of the specification generally, not to a particular codebase, but it has conditions:
    - Section 1.2.1 requires the licence to be reproduced in the root directory of source distributions, and in the documentation or legal notices of any other distribution. It is reproduced verbatim in [AOM_PATENT_LICENSE](AOM_PATENT_LICENSE), and a binary that embeds the `avif` package has to carry that file too.
    - The same section makes the licence reciprocal: a licensee makes its own necessary claims available under it. The project holds no patents.
    - Section 1.3 terminates the licence for a licensee who sues over an AV1 implementation.
    - Section 2.3 defines a decoder as one that "conforms fully with all non-optional portions of the Specification". A decoder that supports only part of the bitstream, as the initial scope here does, may not qualify until it is complete; the conformance requirements are to be reviewed before the first release of `avif`.
- **Outside AOMedia.** The licence binds only its licensors. Third parties have announced patent pools that claim patents essential to AV1; this project takes no position on those claims. The HEIF and ISO Base Media File Format containers are ISO/IEC standards outside the AOMedia licence, and their patent status is an open item.

## Required notices

- [AOM_PATENT_LICENSE](AOM_PATENT_LICENSE): the AOMedia Patent License 1.0, required by its Section 1.2.1 for an AV1 implementation.

No other notice is required. If code or data from another project is incorporated later, any patent notice that comes with it is recorded in [THIRD_PARTY.md](THIRD_PARTY.md) and reproduced as its licence requires.
