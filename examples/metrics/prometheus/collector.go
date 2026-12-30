// SPDX-License-Identifier: MIT

package main

import (
	"strings"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/otfabric/go-ads/metrics"
)

// collector gives metrics of go-ads to Prometheus. It is called at each scrape, from
// several goroutines at once if there are several scrapes, and keeps nothing.
type collector func() []metrics.Metric

// Describe tells which metrics there are: the set is always the same.
func (c collector) Describe(ch chan<- *prometheus.Desc) {
	for _, m := range c() {
		ch <- desc(m)
	}
}

func (c collector) Collect(ch chan<- prometheus.Metric) {
	for _, m := range c() {
		switch m.Kind {
		case metrics.Counter:
			ch <- prometheus.MustNewConstMetric(desc(m), prometheus.CounterValue, m.Value)
		case metrics.Gauge:
			ch <- prometheus.MustNewConstMetric(desc(m), prometheus.GaugeValue, m.Value)
		case metrics.Histogram:
			// Prometheus wants how many values were up to each bound, smaller ones
			// included.
			d, upTo, buckets := m.Distribution, uint64(0), map[float64]uint64{}
			for i, bound := range d.Bounds {
				upTo += d.Buckets[i]
				buckets[bound] = upTo
			}
			ch <- prometheus.MustNewConstHistogram(desc(m), d.Count, d.Sum, buckets)
		}
	}
}

// desc has the name as Prometheus wants it: ads_client_answer_time_seconds.
func desc(m metrics.Metric) *prometheus.Desc {
	name := strings.ReplaceAll(m.Name, ".", "_")
	switch m.Unit {
	case "s":
		name += "_seconds"
	case "By":
		name += "_bytes"
	}
	if m.Kind == metrics.Counter {
		name += "_total"
	}
	return prometheus.NewDesc(name, m.Help, nil, nil)
}
