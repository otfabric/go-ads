# Roadmap

go-ads is to be the reference for ADS in the open: everything that any other implementation can do, in client and server, with evidence, and easier to use than any of them.

Planned, not promised. The first part says what is released, the second what is worked on now, and the third what comes after it. [GAP-ANALYSIS.md](GAP-ANALYSIS.md) has the content of each gap (G, T), and [OPPORTUNITIES.md](OPPORTUNITIES.md) why some work comes early that closes no gap (O).

## Every release

A release is ready when all of this holds. The lists below only add to it.

1. `make check` and the interoperability suite pass on amd64 and arm64, without a skipped test.
2. Every changed line that can run is covered, and the thresholds are not lowered.
3. Each new wire format has its source in [STANDARDS.md](STANDARDS.md), a decoder with a fuzz target and limits, and a client and a server side.
4. Each new feature was tested with an independent implementation in every direction that one offers. Where none has it, the documentation says so.
5. The matrix of ads-interop is up to date, and "Lacks" in its [comparison](https://github.com/otfabric/ads-interop/blob/main/docs/FUNCTIONALITY.md#against-all-references-together) is shorter by what the release closed.
6. No refusal turned into a guess, no repetition that the caller did not ask for.

adsctl follows each release of the library with the commands for it. ads-interop comes before, when a release needs a new operation or fixture.

## Released

What each release since the third edition of the gap analysis delivered. [RELEASE.md](../RELEASE.md) has the notes, also of the releases before v0.16.0, and [upgrading.md](upgrading.md) what to change in your code. The evidence for each feature is in [FEATURE-STATUS.md](FEATURE-STATUS.md). None of it was tested with a TwinCAT device.

| Release | Date | Status | What it delivered |
|---|---|---|---|
| v0.16.0 | 2026-12-27 | Released | Texts and states: `STRING` in UTF-8 and names in the code page of the device (G25), the state of a device by notification (G26), a text for each return code (G41), tests T7 and T8. T9 followed with ads-interop v0.9.0 |
| v0.17.0, v0.17.1 | 2026-12-27 | Released | Values as Go types (G43, O1), many names in one call, members, ranges and decoded subscriptions (G44), search by pattern (G39), handle with size and type (G32). [ADR 0011](adr/0011-values-as-go-types.md) |
| v0.18.0 | 2026-12-27 | Released | Routes and connections: a program on a local router (G17, G27), a login with Secure ADS (G13), restarts noticed (G28, O6), connect by address (G31, O3), host details (G30). [ADR 0012](adr/0012-routes-and-connections.md). No independent server accepts a login, so the client side of G13 has own tests only |
| v0.19.0, v0.19.1 | 2026-12-27 | Released | Symbols, types, calls, sums and notifications: G7, G22, G33 to G38, G40, G54, T5. What section 3 of the gap analysis names stays open |
| v0.20.0 | 2026-12-28 | Released | Services of the system, client and server: G45 to G51, G15, T10. [ADR 0013](adr/0013-services-of-the-system.md) |
| v0.21.0 | 2026-12-28 | Released | What the server lacked (G53): symbols from a `.tmc` file or the table of another device, routes over ADS, subscriptions to addresses of the application. `Device.SumWriteAll` |
| v0.22.0, v0.22.1 | 2026-12-28 | Released | Snapshots of persistent variables (W1, O15): package `snapshot`. [ADR 0014](adr/0014-snapshots.md) |
| v0.23.0 | 2026-12-28 | Released | The union: a router that forwards to other machines ([ADR 0015](adr/0015-forwarding.md), O12), pointers, references and a `VARIANT` in a structure, and `server.WithPeer` for the module `adsmqtt` v0.1.0 (G14, O10, [ADR 0016](adr/0016-ads-over-mqtt.md)). The audit of the union has no record: see [section 8](GAP-ANALYSIS.md#8-the-audit-of-the-union) of the gap analysis |
| v0.24.0 | 2026-12-28 | Released | Archives of the boot project (W2, O16): package `bootproject`, [ADR 0017](adr/0017-boot-project-archives.md). The task context of a symbol, `Server.ServeSystemState`, routes over MQTT switched, and aioads in the interoperability tests |
| v0.25.0 | 2026-12-28 | Released | Axes of the NC (G24, [ADR 0018](adr/0018-nc-axes.md)), `Server.ServeJSON`, and frames as short as a connection needs, for the module `adsserial` v0.1.0 (G16) |
| v0.26.0 | 2026-12-28 | Released | A recording explained (W4, O17, P1): package `capture`, [ADR 0019](adr/0019-analysis-of-captures.md) |
| v0.27.0 | 2026-12-28 | Released | The traffic of a running client (W5, O18, P1): `capture.Recorder` and `client.WithRecorder`, [ADR 0020](adr/0020-live-tracing.md) |
| v0.30.0 | 2026-12-30 | Released | A device from a project and Go code for it (O2, O4 in part, P2): packages `twin` and `tmcgen`, faults on demand, three guides. [ADR 0021](adr/0021-digital-twins-and-generated-code.md) |
| v0.31.0 | 2026-12-30 | Released | The counters for any metrics system (O9, P4): package `metrics`, with examples for Prometheus and OpenTelemetry. [ADR 0022](adr/0022-metrics.md) |

With v0.23.0 to v0.25.0 go-ads has the union of the references as far as public evidence allows. The [generated comparison](https://github.com/otfabric/ads-interop/blob/main/docs/FUNCTIONALITY.md#against-all-references-together) of ads-interop has the current numbers. **No gap that can be implemented is open.** Those that wait for protocol evidence, and those left out on purpose, remain in the gap inventory of the [gap analysis](GAP-ANALYSIS.md). They are not unfinished release commitments, and are no condition for a release.

## The hardening round

Done with v0.28.0 and v0.29.0: documentation, static analysis, a security review, end-to-end tests, examples, the engineering policy, limits, a soak test, and a container with our own stack in ads-interop. What it built runs in CI and at night from now on.

## Next

The maintainer set this order on 2026-12-28, and changed it on 2026-12-30:

| | | Status |
|---|---|---|
| P1 | Analysis of recordings, and live tracing: W4 and W5 | Done in v0.26.0 and v0.27.0 |
| P2 | Digital twins, simulation from a project (O4), and Go code from the same `.tmc` file (O2) | Delivered on 2026-12-30: v0.30.0, and adsctl v0.24.0 with `serve --scenario`, `generate go` and the public container. Seven other clients are tested against it |
| P4 | Metrics (O9) | Done in v0.31.0: the counters for any metrics system, with examples for Prometheus and OpenTelemetry. [ADR 0022](adr/0022-metrics.md) |
| P5 | Guides, and examples from real systems: O8 | Three [guides](guides/test-without-a-plc.md) in v0.30.0, beside P2. Open: more of them |

P3, benchmarks against the other implementations (O13), was dropped by the maintainer. The numbers keep their gaps, so that older documents stay right.

**go-ads gives its counters to any metrics system, and has no exporter.** What a program does with the numbers, and with which system, is the choice of that program. There is no module for OpenTelemetry or another such system, and none is planned.

Open beside these, in no fixed order: O7, a recording replayed as a server. O5, groups of values. Neither exists in the code.

| | |
|---|---|
| Done when | Generated code compiles and is the same each time, for every `.tmc` file in the tests. Every client in ads-interop reads and subscribes to symbols of a server that was made from a `.tmc` file. A recording gives the same result in each of 100 replays. Each guide is code that CI runs |

### The workflows of engineering tools

[Section 6](GAP-ANALYSIS.md#6-workflows-of-engineering-tools) of the gap analysis has their content. In the library:

| | | Status |
|---|---|---|
| W1 | Persistent variables: save, inspect, compare, validate and restore | Done in v0.22.0 |
| W2 | Boot project: back up, inspect, compare, validate and restore | Done in v0.24.0 |
| W3 | What adsctl still lacked of adstool | The library has the services since v0.20.0. The rest is work in adsctl |
| W4 | A recording explained | Done in v0.26.0 |
| W5 | A trace of one's own traffic | Done in v0.27.0 |
| W6 | Sequences of commands | Open. Any Go program or shell script does it today |

W7, the traffic inside a router, stays open until something public says how a router hands it out.

### v1.0.0: the API as it stays

| Condition | Measured by |
|---|---|
| go-ads has the union of the references | The audit that was planned for v0.23.0, done and recorded: the sources of all references read again in their newest version, with the date and the versions |
| The API is the one to keep | Every exported name was read once, and what is there twice is gone. At least one release before in which nothing had to change |
| It is confirmed by others | Every feature that at least one reference has in the other role is tested with one |
| It holds for long | A run of eight hours with 100 connections, forced losses and 10,000 subscriptions ends with the goroutines, memory and handles that it had after the first ten minutes |
| What is known about each feature is said | The four answers below, in [FEATURE-STATUS.md](FEATURE-STATUS.md) |

**Method calls, files and Secure ADS get a stable API with it**, like everything else that is mature. That no TwinCAT device was used is a fact beside the API, and says nothing against its use. Four questions, which have nothing to do with each other:

| Question | Answered by |
|---|---|
| Will the API stay? | The version: from v1.0.0 on, yes |
| Is the implementation mature? | Tests, limits, fuzzing, the outcomes of failures |
| Does it work with the software of others? | ads-interop, for each feature and direction |
| Was it seen with a device? | Recordings and reports. Reports of users answer it over time |

Until v1.0.0 any API of this module may still change in a minor version. No part of it has a mark of its own for that since v0.28.0: what each was tested with stands in [FEATURE-STATUS.md](FEATURE-STATUS.md), also for the services of the system.

## References to add

tcads-rs and kevinherron/beckhoff-secure-ads, each with an adapter in ads-interop and its results in the matrix. aioads and Beckhoff's pair for MQTT, which were named here before, are in: they run in the tests of this repository since v0.24.0 and `adsmqtt` v0.1.0.

## After v1.0.0

Persistent data (G24), when its request is known. A gateway to MQTT and OPC UA, and plugins for Telegraf or Redpanda Connect (O11).

## Evidence

What a release needs can be repeated by anyone, in CI on amd64 and arm64:

- interoperability with implementations written by others: Beckhoff's .NET packages and AdsLib, and the open clients and servers of [ads-interop](https://github.com/otfabric/ads-interop)
- [traffic](../testdata/captures/README.md) and tables that others recorded from TwinCAT 2 and TwinCAT 3 devices, replayed against the client and the server
- tests in virtual time, which give the same result every time
- injected faults: cut and silent connections, refused, late and malformed answers, changes of the program

go-ads against go-ads proves little on its own, because both sides can share a mistake.

**No TwinCAT device was used**, and no release waits for one. A recording shows what a device once did, and is no test with one. The documentation says for each feature what was verified and with what. [Recordings and reports](../CONTRIBUTING.md#recordings-and-reports) of devices are welcome, and become tests that stay.

## Out of scope

Engineering of TwinCAT projects, changes to licences, changes inside a boot project, and EtherCAT as a transport. A boot project is backed up and restored as it is (W2). **Transactions** that the PLC program applies ([ADR 0007](adr/0007-plc-side-transactions.md)) stay internal, with version 0 of the contract. No release is planned for them.
