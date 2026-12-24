# Architecture decision records

One file per decision that is hard to reverse, numbered in order. The maintainer accepts a record; code that depends on one waits for that. An accepted record is not edited, except for its status: a later record replaces it.

| ADR | Decision | Status |
|---|---|---|
| [0001](0001-packages-and-transport.md) | Packages, one transport interface, no dependencies in the core module | Proposed |
| [0002](0002-connections-and-retries.md) | One connection for each device, and no implicit retry | Proposed |
| [0003](0003-security-defaults.md) | Secure defaults for a protocol without security | Proposed |
| [0004](0004-bounded-input-and-callbacks.md) | Limits on input, and callbacks outside protocol workers | Proposed |
| [0005](0005-secure-ads-tls.md) | Secure ADS with TLS 1.3 first, other modes on evidence | Proposed |
