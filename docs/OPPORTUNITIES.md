# Opportunities

What makes go-ads worth choosing, beyond having everything the others have ([GAP-ANALYSIS.md](GAP-ANALYSIS.md)). A small part of this work brings most of the value.

## What users of the others run into

From the issues, readmes and code of the implementations that were read:

- **Getting connected.** Route, NetID, user and password, NAT, containers. The first hour of nearly everyone.
- **Staying connected.** A restart of the PLC ends subscriptions without an error, and leftover ones go on in the device.
- **Many values at once.** The sums are there, and the user has to build and split them.
- **Values.** Layouts written by hand (pyads, AdsLib), text (RuneRoven), or `any` (most in Go). None of the five other Go libraries maps to structs. go-ads does since v0.17.0.
- **Testing without a PLC.** SoftBeckhoff, a virtual PLC, has over 100 stars and was last changed in 2022.

Few ask for more ADS services. This is why the types and the connection come before the services. The services come all the same: the goal is the union.

## Ranking

From 1 to 5, where 5 is best: for effort and upkeep it means little of it. Judgement, not measurement. The last column has the state at v0.27.0; "open" means that nothing of it is in the code. The order of what is open is in the [roadmap](ROADMAP.md#next).

| # | Opportunity | Value for users | Ahead of others | Adoption | Effort | Upkeep | Sum | Status |
|---|---|:-:|:-:|:-:|:-:|:-:|:-:|---|
| O1 | **Go types**: `client.Read[Motor](ctx, plc, "MAIN.motor")`, structs with tags, checked against the device | 5 | 5 | 5 | 2 | 4 | **21** | Released in v0.17.0 |
| O3 | **Connect with an address**, and `adsctl doctor`, which tries each step and says what is wrong and who can repair it | 5 | 4 | 5 | 3 | 4 | **21** | Released in v0.18.0: package `connect`. `adsctl doctor` is work in adsctl |
| O2 | **Go code from a `.tmc` file**: structs, enumerations and names, checked by the compiler. No generator for Go, Rust or TypeScript was found | 5 | 5 | 4 | 3 | 4 | **21** | Done in v0.30.0, package `tmcgen` |
| O8 | **Guides** for those who come from pyads, AdsLib and .NET, and a cookbook, all as code that CI runs | 4 | 3 | 5 | 4 | 4 | **20** | Open (P5) |
| O4 | **A simulator from a `.tmc` file**, as a container for the CI of others | 4 | 5 | 4 | 3 | 3 | **19** | Done: package `twin` in v0.30.0, and the container of adsctl v0.24.0 |
| O15 | **Snapshots of persistent variables** (W1): save, compare, check and restore, for commissioning, a new controller, recipes and audits | 5 | 4 | 5 | 3 | 4 | **21** | Released in v0.22.0 |
| O16 | **Backup of the boot project** (W2), with checksums, a comparison and a restore that says what it did | 5 | 4 | 4 | 3 | 3 | **19** | Released in v0.24.0 |
| O17 | **A recording explained** (W4): `adsctl capture`, on the code of O7 | 4 | 4 | 4 | 3 | 4 | **19** | Released in v0.26.0 |
| O18 | **Trace of one's own traffic** (W5) | 4 | 3 | 3 | 3 | 3 | **16** | Released in v0.27.0 |
| O5 | **Groups of values**: a list of names with a rate each, from which sums and subscriptions are planned, within the limits of the device | 5 | 4 | 4 | 2 | 3 | **18** | Open |
| O6 | **Long runs**: restart, silence and leftovers noticed, one place that tells the health of a connection | 5 | 3 | 4 | 3 | 3 | **18** | Released in v0.18.0 |
| O7 | **Record and replay**: a pcap becomes a server that gives the same answers each time | 3 | 5 | 3 | 3 | 4 | **18** | Open. The reader of recordings is there since v0.26.0, a server that replays is not |
| O13 | **Published benchmarks** against AdsLib, ads-rs and pyads, with the code | 3 | 3 | 4 | 4 | 3 | **17** | Dropped by the maintainer, 2026-12-30 |
| O14 | **OT Fabric**: go-otfp recognises ADS devices with it, the values go to the other stacks of OT Fabric | 3 | 4 | 3 | 4 | 3 | **17** | Any time |
| O9 | **The counters for a metrics system**. What exports them is the choice of the program: no module for OpenTelemetry or another system | 3 | 3 | 3 | 4 | 3 | **16** | Done, in the next release: package `metrics` |
| O11 | **Gateway and plugins**: Telegraf (written in Go, no ADS plugin was found), Redpanda Connect, OPC UA | 4 | 3 | 4 | 2 | 2 | **15** | After v1.0.0 |
| O12 | **One connection for many programs**: a router that forwards to devices. Three separate tools exist for this | 3 | 4 | 3 | 2 | 3 | **15** | Released in v0.23.0: `Router.Forward` |
| O10 | **ADS over MQTT** (G14) | 3 | 5 | 3 | 1 | 2 | **14** | Released: `adsmqtt` v0.1.0, on go-ads v0.23.0 |

## The first five

O1, O2 and O3 change what the first day with go-ads is like, and nobody in Go has them. O4 makes it useful to those who write for ADS in any language. O5 is what gateways and historians need, and most of the traffic of a plant.

O15 and O16 are for those who maintain machines and write no Go. They are released, and make adsctl a tool of its own: on any system, without the engineering of TwinCAT. [Section 6](GAP-ANALYSIS.md#6-workflows-of-engineering-tools) of the gap analysis has the tools that were compared.

**The union came first.** O1 is G43, O3 is G31 and O6 is G28, so these closed gaps. The others waited until the union was there, which it is since v0.23.0 to v0.25.0. The maintainer then set the order of the [roadmap](ROADMAP.md#next).

O8 has a high sum because it is cheap. A guide for an API that still changes is work done twice, so the large ones waited for the union and are P5 now.

## Already there, and to be kept

No dependencies and no cgo, so one binary for every platform. A server as complete as the client. A typed write that is refused after a change of the program. Outcomes that tell a refused write from an unknown one. Limits for every size that a peer can send. These cost effort with each feature, and are the reason to trust the rest.

## Not worth it now

- A graphical tool: TwinCAT has one, and adsctl covers the rest.
- A layer that hides that the device is ADS. OT Fabric has a library for each protocol on purpose.
- An assistant interface over MCP: over 30 projects exist, and any of them can call adsctl.
