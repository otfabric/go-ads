// SPDX-License-Identifier: MIT

// Package metrics says what the counters of this module are, in a form that a program can
// give to any metrics system: names, units, kinds and values, and no more.
//
// The Stats of a client, a session, a subscription of a session, a server, a router and a
// responder have a method Metrics, which returns them as [Metric] values. The program asks
// when its metrics system does:
//
//	for _, m := range c.Stats().Metrics() {
//		fmt.Println(m.Name, m.Value, m.Unit)
//	}
//
// Nothing here calls the application, runs in the background or keeps anything. A program
// that does not ask pays for nothing but the counters, which are there anyway. The programs
// in examples/metrics give the values to Prometheus and to OpenTelemetry.
//
// A name is "ads.", what was counted, and the name of the field: SamplesLost of a client is
// ads.client.samples_lost. The set of names is fixed and none comes from a peer. There are
// no labels: the program knows which plant and which device it means, and adds them.
package metrics

import "strconv"

// Kind says how a value behaves over time.
type Kind int

const (
	// Counter only grows. It begins at zero with the client, session, server or responder
	// that it is of.
	Counter Kind = iota + 1
	// Gauge is what is so now.
	Gauge
	// Histogram is a [Distribution] that only grows.
	Histogram
)

func (k Kind) String() string {
	switch k {
	case Counter:
		return "counter"
	case Gauge:
		return "gauge"
	case Histogram:
		return "histogram"
	}
	return "Kind(" + strconv.Itoa(int(k)) + ")"
}

// Metric is one value at one moment, with what it means.
type Metric struct {
	Name string // lower case, with dots and underscores: ads.client.samples_lost
	Help string // one sentence
	// Unit is in the notation of UCUM: "s", "By" for bytes, or what is counted in braces, as
	// "{request}".
	Unit         string
	Kind         Kind
	Value        float64      // of a [Counter] or a [Gauge]
	Distribution Distribution // of a [Histogram]
}

// Distribution is how many values there were of which size.
type Distribution struct {
	Count uint64
	Sum   float64 // of all values
	// Bounds are the upper bounds of the buckets but the last, each included, in the unit
	// of the metric.
	Bounds []float64
	// Buckets has how many values were up to each bound and more than the one before, and
	// at last how many were more than all: one more than there are Bounds. They add up to
	// Count, and are not cumulative.
	Buckets []uint64
}
