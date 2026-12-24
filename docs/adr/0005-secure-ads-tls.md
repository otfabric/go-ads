# ADR 0005: Secure ADS with TLS 1.3 first, other modes on evidence

- Status: Proposed
- Date: 2026-12-24

## Context

Secure ADS is ADS in TLS on TCP port 8016. Beckhoff describes three ways to authenticate: self-signed certificates, certificates of a shared CA, and a pre-shared key ([manual](https://download.beckhoff.com/download/document/automation/twincat3/Secure_ADS_EN.pdf)).

- Beckhoff's sample code lists only `TLS_DHE_RSA_*` cipher suites with CBC for TwinCAT.
- `crypto/tls` of Go 1.27 has no DHE cipher suites and no pre-shared keys that an application supplies.
- AdsLib also offers TLS 1.3, which Go has. Which TwinCAT versions accept it is not known here.

Nothing about Secure ADS has been tested yet, by us or in ads-interop.

## Decision

1. The first version supports certificates over TLS 1.3 with `crypto/tls`, in this module. It is released only after a run against a TwinCAT runtime, or it is marked unverified in LIMITATIONS.md.
2. The application passes a `*tls.Config`. The library works on a copy, sets TLS 1.3 as the minimum, and refuses a configuration that skips verification without a verification function of its own. For self-signed certificates there is a helper that compares the fingerprint of the peer's certificate.
3. DHE cipher suites and pre-shared keys need another TLS implementation. They get a nested module, and a record of their own, only when a runtime that matters is shown to need them. That record weighs the maintenance and security history of the implementation.
4. The library never falls back from Secure ADS to plain ADS.

## Consequences

- Secure ADS may not work with older TwinCAT versions. LIMITATIONS.md says which ones were tried.
- The core module keeps to the TLS implementation of the standard library.

## Alternatives

- **A TLS library with DHE and pre-shared keys now**, for example cB-Sigma/tlsx. It covers more of the manual, but adds a dependency for security code before we know that it is needed.
- **cgo with OpenSSL.** Rule 4 forbids cgo.
