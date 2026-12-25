# AGENTS.md — go-ads

## What this is

A pure Go implementation of ADS/AMS, the protocol of Beckhoff TwinCAT devices. Packages: `ams` and `adscodec` (wire format), `client`, `server`, `discovery`. Profile: **protocol-library**.

## Organisation standards

This repository follows **otfabric/engineering policy 1.11**, profile **protocol-library** (`.otfabric/policy.yaml`, mode `enforce`). Where this file and the organisation standards disagree, this file wins here — say so in your report.

## Where the truth lives

| Question | Source |
|---|---|
| Wire behaviour | docs/STANDARDS.md and the sources it names |
| What is missing or unverified | LIMITATIONS.md |
| What comes next | docs/ROADMAP.md |
| Design decisions | docs/adr/; do not build on a record that is only proposed |
| What was tested against whom | INTEROPERABILITY.md |
| How to test | TESTING.md |

## Hard rules

1. Never lower `COVER_MIN`, add `//nolint` or skip tests to make CI pass.
2. Never invent protocol semantics: cite a Beckhoff page, or mark the behaviour as observed with its source.
3. Never claim interoperability beyond recorded evidence.
4. No third-party runtime dependency in this module and no cgo.
5. Every decoder of untrusted input has a fuzz target and checks lengths before it allocates.
6. No implicit retry of anything that changes a device.
7. `table.write` is the only way a client changes a symbol of the server. A new command goes through it (ADR 0003).
8. A deviation of another implementation is accepted only through a named `WithCompatibility` option (ADR 0004) and listed in docs/STANDARDS.md.

## Commands

| When you change… | Run |
|---|---|
| anything | `make check` |
| a decoder, the request path of the server or the responder | `make fuzz` |
| anything on the wire | `make interop` (Docker) |
| packages | update `coverpkg` in `.github/workflows/ci.yml` (`make coverpkg-check`) |

## Git and releases

Work on a branch and open a PR. Do not push to `main`, create tags or run release workflows unless the maintainer asks for it in the session.
