// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/otfabric/go-ads/metrics"
)

// producer gives metrics of go-ads to a reader of the OpenTelemetry SDK, with
// metric.WithProducer. The reader calls it when it exports, and it keeps nothing. The
// instruments of the API would do for counters, but it has no histogram that is read: one
// needs each single value.
type producer struct {
	read  func() []metrics.Metric
	since time.Time     // when the counters began at zero
	attrs attribute.Set // which PLC it is
}

func (p producer) Produce(context.Context) ([]metricdata.ScopeMetrics, error) {
	now := time.Now()
	scope := metricdata.ScopeMetrics{Scope: instrumentation.Scope{Name: "github.com/otfabric/go-ads"}}
	for _, m := range p.read() {
		var data metricdata.Aggregation
		switch m.Kind {
		case metrics.Counter:
			data = metricdata.Sum[float64]{
				Temporality: metricdata.CumulativeTemporality, IsMonotonic: true,
				DataPoints: []metricdata.DataPoint[float64]{{Attributes: p.attrs, StartTime: p.since, Time: now, Value: m.Value}},
			}
		case metrics.Gauge:
			data = metricdata.Gauge[float64]{DataPoints: []metricdata.DataPoint[float64]{{Attributes: p.attrs, Time: now, Value: m.Value}}}
		case metrics.Histogram:
			d := m.Distribution
			data = metricdata.Histogram[float64]{
				Temporality: metricdata.CumulativeTemporality,
				DataPoints: []metricdata.HistogramDataPoint[float64]{{
					Attributes: p.attrs, StartTime: p.since, Time: now,
					Count: d.Count, Sum: d.Sum, Bounds: d.Bounds, BucketCounts: d.Buckets,
				}},
			}
		default:
			continue
		}
		scope.Metrics = append(scope.Metrics, metricdata.Metrics{Name: m.Name, Description: m.Help, Unit: m.Unit, Data: data})
	}
	return []metricdata.ScopeMetrics{scope}, nil
}
