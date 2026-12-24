# Testing

| Command | What it does |
|---|---|
| `make check` | Everything the pull request gate runs, except fuzzing and cross-compilation |
| `make test` | Tests with the race detector |
| `make fuzz` | Every fuzz target for `FUZZTIME` (10 s by default) |
| `make coverage-check coverage-pkg-check` | The coverage gates: 90 % in total, 80 % per package |
| `make cross` | Compiles for the supported platforms, 32-bit ARM included |

No test needs hardware. Interoperability tests against the images of [ads-interop](https://github.com/otfabric/ads-interop) come with the client and server.
