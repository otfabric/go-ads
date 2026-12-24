# Security policy

## Reporting a vulnerability

Do not open a public issue. Report it in a [private advisory](https://github.com/otfabric/go-ads/security/advisories/new) or to **security@otfabric.io**, with a description, the steps to reproduce it and the affected version.

## Supported versions

| Version | Supported |
|---|---|
| Latest release (none yet) | Yes |
| `main` before the first release | Fixes land here |

## Threat model

Plain ADS has no encryption and no authentication of a peer. Anyone who can reach the port of a device can use it, within what the device's routes allow. Keep it on a protected network.

Bytes from the network are untrusted input: decoders must return an error, never panic, and have a fuzz target.
