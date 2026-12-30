# ADR 0022: Counters for a metrics system

- Status: Accepted (maintainer, 2026-12-30). The maintainer gave the scope: the counters that are there, one vendor-neutral API, optional and light, examples for Prometheus and OpenTelemetry, and no exporter, background collector or dependency
- Date: 2026-12-30

## Context

Since v0.1.0 a program can read counters with `Stats`, and since v0.28.0 also how long answers took. To have them in a metrics system, each program had to write a line for each of up to 31 fields, choose a name, and find out which only grow. A field that a later version adds would be missing, and nothing would say so.

The plan of the roadmap was a hook: an interface that the application implements and the library calls. Other libraries of OT Fabric have one.

## Decision

1. **The program asks, and the library calls nothing.** `Stats` has a method `Metrics`, which returns the counters as a list of `metrics.Metric`. Prometheus and the reader of OpenTelemetry ask when they want values, so this is what both need. A hook would call the application for each request. It would need a queue, a policy for what does not fit, and protection against a panic, only to count again what is counted already.
2. **It is one snapshot of the counters that exist.** Nothing is measured twice, there is no goroutine, and nothing is kept. A program that does not ask pays nothing. One that does pays for `Stats`, and for a list.
3. **A metric has a name, a sentence, a unit, a kind and a value.** The kinds are those that every such system has: a counter, a value of now, and a histogram. The units are in UCUM, as OpenTelemetry has them. The buckets are not cumulative, as in `client.Latency`. `examples/metrics` shows that a few lines make either system out of this.
4. **The name follows from the field**: `ads.`, what was counted, and the JSON name in snake case. A test goes through every field of every `Stats`, and fails when one has no metric, or another value or kind. So a new counter cannot be forgotten.
5. **There are no labels.** Which plant and which device it is, the program knows. An address, a symbol or an error code as a label would let a peer decide how many time series there are.
6. **A session gives the names of its connections too.** Its total is `ads.client.*`, so a chart is the same for a `Client` and a `Session`. Those of a session go on over a lost connection.
7. **No adapter is part of the library, and none is planned.** The two examples are programs to copy. They are in a module of their own that is never released, since code that is not compiled goes wrong, and since the dependencies may not reach a program with go-ads. CI builds and tests them.

## Not in it

- `twin.TaskStats`: a simulation is no plant.
- `adsmqtt.Stats` and `adsserial.Stats`. Those modules use a released go-ads, and get the method when they have a reason for a release of their own.
- A counter for each error code, device or symbol: see point 5. `capture` has that for the last traffic.
- Times of single requests, as for traces. `capture.Recorder` has the last ones.

## Tests

- Point 4, and that the list belongs to the caller.
- Four readers while a session works: no counter goes back, each histogram adds up, and at the end the numbers are exact.
- The number of allocations.
- The registry of Prometheus in its strict mode, with its linter; the text of a scrape; and what a reader of the OpenTelemetry SDK gets.
