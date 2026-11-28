# How to Contribute

manael.org/x/image welcomes your contribution!

## Development environment

The repository includes a Dev Container (`.devcontainer/devcontainer.json`) with Go, Node.js, and pnpm. Outside it, install a supported Go release (1.26 or 1.27), and Node.js with pnpm for the formatting and commit hooks:

```console
$ go mod download
$ pnpm install
```

## Run test

Tests run with cgo disabled, as in CI:

```console
$ CGO_ENABLED=0 go test -v ./...
```

Before opening a pull request, also run:

```console
$ go vet ./...
$ golangci-lint run
$ pnpm format-check
```

## Working from specifications

Codecs are implemented from their specifications, listed in the [README](README.md). When code is written, cite the section it implements in a comment (for example `// RFC 9649, Section 3.7`), so that a reviewer can check it against the text.

Reading an existing codec to understand a passage of the specification or to compare output is fine. Translating one, wholesale or function by function, is not: it imports that codec's licence and its bugs, and it hides whether the specification was understood. Code adapted from another project needs its licence to be compatible with MIT and a row in [THIRD_PARTY.md](THIRD_PARTY.md).

## Dependencies

Production code uses only the standard library and maintained `golang.org/x` packages, and must build with `CGO_ENABLED=0`. It contains no cgo, WASM runtimes, external executables, handwritten assembly, or experimental SIMD packages, so that it stays portable and auditable. Tests follow the same rule.

## Test data

Prefer test images that the tests generate or that were created for this repository. Any external file, such as a conformance stream, is recorded in [THIRD_PARTY.md](THIRD_PARTY.md) with its origin and licence.
