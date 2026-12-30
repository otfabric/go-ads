// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"slices"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"

	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/examples/internal/extest"
	"github.com/otfabric/go-ads/internal/simplc"
	"github.com/otfabric/go-ads/metrics"
)

// What a reader of the SDK gets, for a counter, a value of now and a histogram.
func TestProducer(t *testing.T) {
	latency := client.Latency{Count: 4, Sum: 7 * time.Second}
	latency.Buckets[0], latency.Buckets[2], latency.Buckets[12] = 2, 1, 1
	all := client.Stats{Requests: 5, Memory: 64, AnswerTime: latency}.Metrics()
	var some []metrics.Metric
	for _, m := range all {
		switch m.Name {
		case "ads.client.requests", "ads.client.memory", "ads.client.answer_time":
			some = append(some, m)
		}
	}
	since, plc := time.Unix(1_800_000_000, 0), attribute.NewSet(attribute.String("plc", "line 1"))
	reader := metric.NewManualReader(metric.WithProducer(producer{read: func() []metrics.Metric { return some }, since: since, attrs: plc}))
	provider := metric.NewMeterProvider(metric.WithReader(reader))
	defer func() { _ = provider.Shutdown(context.Background()) }()
	var got metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.ScopeMetrics) != 1 {
		t.Fatalf("%+v", got)
	}
	want := metricdata.ScopeMetrics{Scope: instrumentation.Scope{Name: "github.com/otfabric/go-ads"}, Metrics: []metricdata.Metrics{
		{Name: "ads.client.requests", Description: "Requests that were sent.", Unit: "{request}", Data: metricdata.Sum[float64]{
			Temporality: metricdata.CumulativeTemporality, IsMonotonic: true,
			DataPoints: []metricdata.DataPoint[float64]{{Attributes: plc, StartTime: since, Value: 5}},
		}},
		{Name: "ads.client.memory", Description: "Memory counted against the limit of the client.", Unit: "By", Data: metricdata.Gauge[float64]{
			DataPoints: []metricdata.DataPoint[float64]{{Attributes: plc, Value: 64}},
		}},
		{Name: "ads.client.answer_time", Description: "Time from a request to its answer, errors included.", Unit: "s", Data: metricdata.Histogram[float64]{
			Temporality: metricdata.CumulativeTemporality,
			DataPoints: []metricdata.HistogramDataPoint[float64]{{
				Attributes: plc, StartTime: since, Count: 4, Sum: 7,
				Bounds:       []float64{0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1, 2, 5},
				BucketCounts: []uint64{2, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1},
			}},
		}},
	}}
	metricdatatest.AssertEqual(t, want, got.ScopeMetrics[0], metricdatatest.IgnoreTimestamp())
	if p := got.ScopeMetrics[0].Metrics[0].Data.(metricdata.Sum[float64]).DataPoints[0]; !p.StartTime.Equal(since) || p.Time.IsZero() {
		t.Errorf("times %v and %v", p.StartTime, p.Time)
	}
}

// exporter keeps how many requests each export had.
type exporter struct {
	metric.Exporter // nil: only what follows is called
	requests        []float64
}

func (*exporter) Temporality(k metric.InstrumentKind) metricdata.Temporality {
	return metric.DefaultTemporalitySelector(k)
}

func (*exporter) Aggregation(k metric.InstrumentKind) metric.Aggregation {
	return metric.DefaultAggregationSelector(k)
}
func (*exporter) ForceFlush(context.Context) error { return nil }
func (*exporter) Shutdown(context.Context) error   { return nil }

func (e *exporter) Export(_ context.Context, r *metricdata.ResourceMetrics) error {
	for _, s := range r.ScopeMetrics {
		for _, m := range s.Metrics {
			if m.Name == "ads.client.requests" {
				e.requests = append(e.requests, m.Data.(metricdata.Sum[float64]).DataPoints[0].Value)
			}
		}
	}
	return nil
}

// The program exports at each interval and once more at its end. Time is that of the bubble.
func TestRun(t *testing.T) {
	extest.Bubble(t, func(t *testing.T, plc *simplc.PLC) {
		e := &exporter{}
		if err := run(t.Context(), e, plc.Target(), 2*time.Second, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		if n := len(e.requests); n != 3 || e.requests[0] == 0 || !slices.IsSorted(e.requests) {
			t.Errorf("exported %v, want three times", e.requests)
		}
	})
}
