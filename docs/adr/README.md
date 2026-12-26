# Architecture decision records

One file per decision that is hard to reverse, numbered in order. The maintainer accepts a record; code that depends on one waits for that. An accepted record is not edited, except for its status: a later record replaces it.

| ADR | Decision | Status |
|---|---|---|
| [0001](0001-packages-and-transport.md) | Packages, one transport interface, no dependencies in the core module | Accepted |
| [0002](0002-connections-and-retries.md) | One connection for each router, and no implicit retry | Accepted |
| [0003](0003-security-defaults.md) | Secure defaults for a protocol without security | Accepted |
| [0004](0004-bounded-input-and-callbacks.md) | Limits on input, strict decoding, and callbacks outside protocol workers | Accepted |
| [0005](0005-secure-ads-tls.md) | Secure ADS: modern TLS first, support claimed only with evidence | Accepted |
| [0006](0006-remote-method-calls.md) | Remote method calls: opened with the types, never repeated, and what each error says about the method | Accepted |
| [0007](0007-plc-side-transactions.md) | Transactions that the PLC program applies, with an outcome for each and no fallback to a sum write | Accepted |
| [0008](0008-router-and-reconnection.md) | Several devices behind one address, and a session that reconnects and reports every gap | Accepted |
