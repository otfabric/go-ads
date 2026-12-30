# Counters of go-ads in Prometheus and OpenTelemetry

Two programs that give the counters of a client to a metrics system. The library knows neither of them: `Stats` has a method `Metrics` that returns names, units, kinds and values ([package metrics](../../metrics/metrics.go)), and each program has the few lines that turn those into what its system wants. **Copy the file `collector.go` or `producer.go` and change it as you like.** The library has no such adapter to import.

These programs are a Go module of their own that is never released, so that a program with go-ads gets neither Prometheus nor OpenTelemetry in its `go.mod`.

```bash
cd examples/metrics
go run ./prometheus -listen 127.0.0.1:9112 -for 1m   # then open http://127.0.0.1:9112/metrics
go run ./opentelemetry -every 2s -for 5s             # prints what an exporter would send
```

Without `-address` both start a simulated PLC in the same process.

| | Prometheus | OpenTelemetry |
|---|---|---|
| Asked | at each scrape | by the reader, at its interval |
| Through | `prometheus.Collector` | `metric.Producer` of the SDK, as its API has no histogram that is read |
| `ads.client.requests` | `ads_client_requests_total` | `ads.client.requests` |
| `ads.client.memory` | `ads_client_memory_bytes` | `ads.client.memory`, unit `By` |
| `ads.client.answer_time` | `ads_client_answer_time_seconds` | `ads.client.answer_time`, unit `s` |
| Which PLC | the label `plc`, from `prometheus.WrapRegistererWith` | the attribute `plc` |

Both use a `client.Session`, whose counters go on over lost connections. Those of a `client.Client` begin again with each one, which both systems take for a restart of the program when nothing else tells the clients apart.

Some things to ask in Prometheus:

```text
rate(ads_client_requests_total[5m])
rate(ads_client_timeouts_total[5m]) + rate(ads_client_connection_lost_total[5m])
histogram_quantile(0.99, rate(ads_client_answer_time_seconds_bucket[5m]))
increase(ads_client_samples_lost_total[1h]) > 0
```

A metrics page tells who reads it how a plant communicates. The Prometheus program listens on the loopback address unless told otherwise, and has no login.
