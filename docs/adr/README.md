# Architecture decision records

One file per decision that is hard to reverse, numbered in order. The maintainer accepts a record; code that depends on one waits for that. An accepted record is not edited, except for its status: a later record replaces it.

| ADR | Decision | Status |
|---|---|---|
| [0001](0001-packages-and-transport.md) | Packages, one transport interface, no dependencies in the core module | Accepted, in part replaced by 0008 (no package `router`) and 0016, point 19 (no transport interface) |
| [0002](0002-connections-and-retries.md) | One connection for each router, and no implicit retry | Accepted |
| [0003](0003-security-defaults.md) | Secure defaults for a protocol without security | Accepted |
| [0004](0004-bounded-input-and-callbacks.md) | Limits on input, strict decoding, and callbacks outside protocol workers | Accepted. The metrics hook became `Stats` |
| [0005](0005-secure-ads-tls.md) | Secure ADS: modern TLS first, support claimed only with evidence | Accepted, in part replaced by 0010 |
| [0006](0006-remote-method-calls.md) | Remote method calls: opened with the types, never repeated, and what each error says about the method | Accepted. The names of decision 1 follow 0011 |
| [0007](0007-plc-side-transactions.md) | Transactions that the PLC program applies, with an outcome for each and no fallback to a sum write | Accepted |
| [0008](0008-router-and-reconnection.md) | Several devices behind one address, and a session that reconnects and reports every gap | Accepted, in part replaced by 0012 (point 9). 0015 decides what point 8 left open |
| [0009](0009-files-and-system-service.md) | Remote files: a new file is compared before it replaces the old one, and every failure says what is known about the target | Accepted, in part replaced by 0013 |
| [0010](0010-secure-ads-transport.md) | Secure ADS: what follows the TLS handshake, which TwinCAT settings can work, and who is trusted | Accepted, in part replaced by 0012 (point 13) |
| [0011](0011-values-as-go-types.md) | Values as Go types: compared with the type table before anything is sent, never laid over memory, and only types that hold every value. Several variables at once, with an error for each | Accepted |
| [0012](0012-routes-and-connections.md) | Registration with a local router, a login that adds a route, connecting by address, and noticing a restart. Several clients on one connection own nothing of each other, and a restart ends all that came from before | Accepted |
| [0013](0013-services-of-the-system.md) | Services of the system: registry, load, licences, log, I/O and EtherCAT, each at its port, and rules for those that change a state or can stop a machine | Accepted. Point 19 is `client.LoadOf` |
| [0014](0014-snapshots.md) | Snapshots of persistent variables: a file with values, bytes and types, and a restore that checks everything first, writes only what differs and says what happened to each | Accepted |
| [0015](0015-forwarding.md) | A router that forwards to other machines: with its own address, over one hop, only by a rule that names target, port and client, and without repeating or inventing an answer | Accepted |
| [0016](0016-ads-over-mqtt.md) | ADS over MQTT in a module of its own: topics as the manual says, both kinds of answer accepted, nothing queued or delivered later | Accepted |
| [0017](0017-boot-project-archives.md) | Archives of the boot project: a ZIP with checksums, and a restore that checks everything first, deletes nothing, makes no directory and never restarts TwinCAT | Accepted |
| [0018](0018-nc-axes.md) | Axes of the NC: their state and flags, reset and stop. No function moves one | Accepted |
| [0019](0019-analysis-of-captures.md) | What a recording of ADS traffic says: exchanges with names, times and errors, what is missing in it, and no logins | Accepted |
| [0020](0020-live-tracing.md) | The traffic of a running client: a recorder in memory that gives the same report, and a file for Wireshark, without a callback | Accepted, 2026-12-28 |
| [0021](0021-digital-twins-and-generated-code.md) | A device from a TwinCAT project: with its start values, values that change, and faults on demand, the same in each run. Go code from the same file, which the device still checks. A container for the CI of others | Accepted |
| [0022](0022-metrics.md) | The counters for a metrics system: a list that the program asks for, with names, units and kinds. No hook, no labels, no adapter | Accepted |
| [0023](0023-api-freeze.md) | The feature set and the API are frozen since v0.31.0. What v1.0.0 promises, and the conditions for it | Accepted |
| [0024](0024-values-of-another-device.md) | A server whose values belong to another device: it is asked before the memory takes a write, and can say that a value cannot be read now | Proposed |
