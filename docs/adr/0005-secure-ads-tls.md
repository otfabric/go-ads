# ADR 0005: Secure ADS: modern TLS first, support claimed only with evidence

- Status: Accepted (maintainer, 2026-12-24)
- Date: 2026-12-24, amended the same day after review

## Context

Secure ADS is ADS in TLS on TCP port 8016. Beckhoff describes three ways to authenticate: self-signed certificates, certificates of a shared CA, and a pre-shared key ([manual](https://download.beckhoff.com/download/document/automation/twincat3/Secure_ADS_EN.pdf)).

- Beckhoff's documentation describes TLS 1.2, and its .NET sample for TwinCAT lists only `TLS_DHE_RSA_*` cipher suites with CBC.
- `crypto/tls` of Go 1.27 has no DHE cipher suites and no pre-shared keys that an application supplies.
- AdsLib also offers TLS 1.3, which Go has. Which TwinCAT versions accept it is not known here.

So a correct TLS transport in Go may fail to connect to the devices it is meant for. Nothing about Secure ADS has been tested yet, by us or in ads-interop.

## Decision

1. What is supported:

   | Capability | Decision |
   |---|---|
   | TLS 1.3 with certificates | Default |
   | TLS 1.2 with the ECDHE and AEAD cipher suites of `crypto/tls` | An explicitly named option, added when a runtime is shown to accept it |
   | DHE or CBC cipher suites | Deferred until a need is shown, then a security review |
   | Pre-shared keys | Deferred |
   | Another TLS implementation | Only as a nested module, with a record of its own |

2. The peer's certificate is always verified. The application passes a `*tls.Config`; the library works on a copy and refuses one that skips verification without a verification of its own.
3. For self-signed certificates the application gives the SHA-256 fingerprints it trusts, obtained through a trusted channel. The library has no "trust on first use".
4. Verification runs in `VerifyConnection`, which Go also calls for resumed connections. `VerifyPeerCertificate` is not enough, because Go skips it then.
5. Authentication fits the mode. Where a mode has both sides present a certificate, a client without one is a configuration error, and a server requires and verifies the client's.
6. The library never falls back from Secure ADS to plain ADS.

**Before support is claimed**

7. Until all of this is recorded, the documentation calls it an experimental TLS transport, not Secure ADS support:
   - a run against a real TwinCAT runtime, with its exact version
   - the TLS version and cipher suite that were negotiated
   - authentication by certificate in the supported mode
   - rejected certificates and failed connections
   - proof that a failure sends nothing in plain ADS

This does not hold up the rest of the library.

## Consequences

- Secure ADS may not work with some or all TwinCAT versions. LIMITATIONS.md says which ones were tried, and with what result.
- The core module keeps to the TLS implementation of the standard library.

## Alternatives

- **A TLS library with DHE and pre-shared keys now**, for example cB-Sigma/tlsx. It covers more of the manual, but adds a dependency for security code before we know that it is needed.
- **TLS 1.3 only.** The first draft. It leaves no way to a runtime that has TLS 1.2 with modern cipher suites.
- **cgo with OpenSSL.** AGENTS.md rule 4 forbids cgo.
