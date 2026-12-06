# manael.org/x/image Agent Guide

Repository-specific conventions for agents. This file is the source of truth for implementation and review. Claude Code reads it directly, as other coding agents do, so every line here is loaded in every session; keep it to norms and the reasons behind them. Do not add a `CLAUDE.md` or `CLAUDE.local.md`: while either exists, Claude Code reads that file instead of this one.

## Output language

Respond to the user in the language they wrote in, even though this guide and the rest of this repository's documentation are written in English. A Japanese message is answered in Japanese, an English one in English.

Judge the language from the user's own prose, not from what the prompt quotes: a log line, an error message, or a snippet of code pasted into an English question does not make the question Japanese. Respond in **English** when no user prose has settled the language, such as a run started from CI or a scheduled run.

Code, identifiers, commit messages, and quoted technical terms stay as-is in either direction; only the explanations, summaries, and questions to the user follow the user's language.

## Documentation, test names, and GitHub: English

Every Markdown document this repository owns (`README.md`, `docs/`, `CONTRIBUTING.md`, `SECURITY.md`, `PATENTS.md`, `THIRD_PARTY.md`, this file) is written in English, and so are Go test names (`t.Run` labels and `Test*` functions). There are no translated copies, because a translation nothing checks drifts from its original.

Each paragraph of those documents holds one topic, as "Documentation" in `CONTRIBUTING.md` describes. A change that adds a topic starts a paragraph or a list item of its own rather than appending sentences to the paragraph before it, because paragraphs grown that way have reached thousands of words that no reader can scan.

Documentation has one authoritative place, so a fact is updated there and linked from anywhere else. The README is the entry point: overview, a summary of the formats, installation, a short example, performance highlights, the untrusted-input warning and the licence notices. Do not append implementation detail, a benchmark table, an API contract or a resource budget to it. `docs/design.md` holds the design principles, `docs/formats/` the codec scope, `docs/api.md` the shared API conventions, `docs/benchmarks.md` the measurements and `docs/resource-limits.md` the cross-package caller guidance. A package's `doc.go` and its exported comments are authoritative for that package's behaviour, errors, safe use and resource limits. `PATENTS.md`, `THIRD_PARTY.md`, `SECURITY.md` and `CONTRIBUTING.md` stay authoritative for their subjects. A measured consumption is not restated as a guaranteed bound.

What is filed on GitHub is English too: Issue titles and bodies, pull request titles and bodies, and commit messages, whatever language the session is held in. They outlive the session and are read by contributors who never saw it.

## Issue references in documentation and code comments

Long-lived documentation and code comments state the rule or decision and the reason for it, and do not cite the Issue it came out of; provenance belongs in the commit message and the pull request body (`Closes #NNN`). A reference to an **open** Issue describing something not done yet may stay, like a TODO, and is removed when that Issue closes.

## Git commits and pull requests

- Commit subjects follow [Conventional Commits](https://www.conventionalcommits.org/); CodeRabbit checks the pull request title, which becomes the squash commit subject.
- release-please derives the next version and `CHANGELOG.md` from those subjects, and only `feat` and `fix` (and a breaking change) produce a release entry. Use them for changes to what the module's code does, including a feature built in an internal package that a later change exposes through the public API, and `chore`, `docs`, `ci`, `test`, `build` or `refactor` for CI, tooling, documentation, tests and restructuring that leave what the code does unchanged, so that the changelog records the module's features and fixes rather than its upkeep.
- Disclose AI assistance with a single trailer in the form `Assisted-by: <tool>:<model>`, for example `Assisted-by: Claude Code:claude-opus-5-5`. Do not add `Co-Authored-By:` lines for an agent, or a "Generated with" footer to a pull request; `.claude/settings.json` turns Claude Code's own attribution off for this reason.
- Link the Issue the pull request closes (`Closes #NNN`) in its body.
- Pull requests are squash-merged and the merge commit message is the pull request body, so the per-commit trailers do not survive the merge. End the body with the same `Assisted-by:` trailer as its last paragraph.
- Commit or push only when asked, and branch off `main` first.

### Verification before a push

Run the checks for what changed, from the repository root, and do not describe an unrun command as passing.

| Changed area                       | Command                                                                                                                                                                                    |
| ---------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Go code (`*.go`)                   | `go build ./...`, `go vet ./...`, `go test ./...`, `golangci-lint run`                                                                                                                     |
| Interop-tagged code or a new codec | `go vet -tags interop ./...`, `golangci-lint run --build-tags interop`, and `go test -tags interop -timeout 30m ./internal/interop/` with the reference codecs installed (CONTRIBUTING.md) |

## Implementation constraints

- Production code and tests build with `CGO_ENABLED=0`, which the devcontainer and CI set. Use only the standard library and maintained `golang.org/x` packages: no cgo, WASM runtimes, external executables, handwritten assembly, or experimental SIMD packages, so that the module stays portable and auditable.
- The one exception is `internal/interop`, whose differential tests and benchmarks run the pinned reference codecs (cwebp, dwebp, img2webp, webpmux, anim_dump, avifenc, avifdec, cjxl, djxl, jxlinfo, ultrahdr_app, ffmpeg). They build only with the `interop` build tag, so `go build ./...` and `go test ./...` never need a native tool. A new decoder or encoder joins the lists there, so that it is checked against the reference.
- Test images come from the corpus in `internal/imagetest`, generated images plus files under its `testdata` recorded in `THIRD_PARTY.md`, all pinned by pixel hash; a generator change updates the hashes deliberately, because benchmark figures are only comparable on the same corpus.
- Implement from the specifications linked in `README.md`, with the exceptions in `docs/design.md` and in `CONTRIBUTING.md`, and cite the section a piece of code implements in a comment. Reading another codec to understand the text or to compare output is fine; translating one is not, because it imports that codec's licence and hides whether the specification was understood.
- JPEG XL is the exception, from the sources that CONTRIBUTING.md lists under "JPEG XL". Never ask for, accept or read the text of ISO/IEC 18181, or a summary of it, because its licence terms forbid using it with AI models and there is no other edition of it.
- Gain maps and Ultra HDR are the same kind of exception, from the sources that CONTRIBUTING.md lists under "Gain maps and Ultra HDR". Never ask for, accept or read the text of ISO 21496-1, or a summary of it, because ISO's licence terms forbid using its publications with AI models.
- Decoders take untrusted input. Malformed input returns an error and must not panic, loop, or allocate from an unchecked size read from the stream.
- Each decoder and encoder has a `Fuzz` target, which the scheduled Fuzz workflow finds by name, so that a new codec is fuzzed without anyone listing it. An input that made one fail is committed under the package's `testdata/fuzz` with the fix, so that `go test` keeps checking it.
- Files are laid out as "Package layout" in `CONTRIBUTING.md` describes: which file of a package holds its documentation, error types, decoding and encoding entry points, Fuzz targets and other tests. Agents load this file but not `CONTRIBUTING.md`, so read that section before adding a file or a package, rather than copying the layout of a neighbouring package, which may not follow it yet.
- The licence header at the top of a Go file is followed by a blank line. Go takes the comment directly above the package clause as the package documentation, so a header joined to it shows in godoc in place of the package's own. The godoclint rules in `.golangci.yml` check this.
- The public API follows `image/jpeg` and `image/png` as described in `docs/api.md`. A change to a shared convention updates that file in the same pull request. A change to one package's contract updates that package's documentation, not the README.
- A file not written for this repository (adapted code, conformance streams, test images) gets a row in `THIRD_PARTY.md`. A new format or bitstream feature is checked against `PATENTS.md`, which is updated with it.
