# Contributing to go-ads

You need Go 1.26 or later, [golangci-lint](https://golangci-lint.run/) and [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck).

1. Create a branch and make the change, with tests.
2. Run `make check`, and `make fuzz` when a decoder changed.
3. Open a pull request against `main` that says what changed, why, and how it was tested.

## Rules

- Start every Go file with `// SPDX-License-Identifier: MIT`.
- No dependencies outside the standard library, and no cgo.
- A wire field comes from a source named in [docs/STANDARDS.md](docs/STANDARDS.md). Test it with bytes from that source or a capture, not with the encoder's own output.
- Every decoder of untrusted input has a fuzz target.
- Update the document that owns the topic in the same change.

Contributions are licensed under the [MIT License](LICENSE).
