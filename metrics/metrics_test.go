// SPDX-License-Identifier: MIT

package metrics_test

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/discovery"
	"github.com/otfabric/go-ads/internal/simplc"
	"github.com/otfabric/go-ads/metrics"
	"github.com/otfabric/go-ads/server"
)

// source is what every Stats of this module is.
type source interface{ Metrics() []metrics.Metric }

var upper = regexp.MustCompile("[A-Z]")

// fill sets every number of the struct v to another value, and returns what each metric has
// to be: its name from that of the field in JSON, and its kind from the type, as a count is
// a uint64 and what is so now a signed number.
func fill(t *testing.T, prefix string, v reflect.Value, want map[string]metrics.Metric) {
	t.Helper()
	for i := range v.NumField() {
		f, name := v.Field(i), v.Type().Field(i).Tag.Get("json")
		m := metrics.Metric{Kind: metrics.Counter, Value: float64(len(want) + 1)}
		m.Name = prefix + upper.ReplaceAllStringFunc(name, func(s string) string { return "_" + strings.ToLower(s) })
		switch {
		case f.Type() == reflect.TypeFor[client.Stats]():
			fill(t, "ads.client.", f, want)
			continue
		case f.Type() == reflect.TypeFor[client.Latency]():
			l := client.Latency{Count: 91, Sum: 1500 * time.Millisecond}
			for i := range l.Buckets {
				l.Buckets[i] = uint64(i + 1)
			}
			f.Set(reflect.ValueOf(l))
			m.Kind, m.Value = metrics.Histogram, 0
			m.Distribution = metrics.Distribution{
				Count: 91, Sum: 1.5,
				Bounds:  []float64{0.001, 0.002, 0.005, 0.01, 0.02, 0.05, 0.1, 0.2, 0.5, 1, 2, 5},
				Buckets: l.Buckets[:],
			}
		case f.CanUint():
			f.SetUint(uint64(len(want) + 1))
		case f.CanInt():
			f.SetInt(int64(len(want) + 1))
			m.Kind = metrics.Gauge
		default:
			t.Fatalf("%s has the type %v, which this test does not know", name, f.Type())
		}
		want[m.Name] = m
	}
}

// Every field of every Stats is a metric, with the value of that field: a counter that is
// added to one of them and forgotten here fails.
func TestEveryCounterIsAMetric(t *testing.T) {
	name := regexp.MustCompile(`^ads\.[a-z]+\.[a-z]+(_[a-z]+)*$`)
	unit := regexp.MustCompile(`^(s|By|\{[a-z]+\})$`)
	for prefix, s := range map[string]source{
		"ads.client.":       &client.Stats{},
		"ads.session.":      &client.SessionStats{},
		"ads.subscription.": &client.SessionSubscriptionStats{},
		"ads.server.":       &server.Stats{},
		"ads.responder.":    &discovery.ResponderStats{},
	} {
		t.Run(prefix, func(t *testing.T) {
			want := map[string]metrics.Metric{}
			fill(t, prefix, reflect.ValueOf(s).Elem(), want)
			for _, m := range s.Metrics() {
				w, ok := want[m.Name]
				if !ok {
					t.Errorf("%s is there twice, or is no field", m.Name)
					continue
				}
				delete(want, m.Name)
				if !name.MatchString(m.Name) || !unit.MatchString(m.Unit) || !strings.HasSuffix(m.Help, ".") {
					t.Errorf("%s: unit %q, help %q", m.Name, m.Unit, m.Help)
				}
				m.Help, m.Unit = "", ""
				if !reflect.DeepEqual(m, w) {
					t.Errorf("%+v, want %+v", m, w)
				}
			}
			for n := range want {
				t.Errorf("%s is missing", n)
			}
		})
	}
}

// Who changes what it got changes nothing for the next one.
func TestMetricsAreOfTheCaller(t *testing.T) {
	var s client.Stats
	for range 2 {
		for _, m := range s.Metrics() {
			if m.Kind != metrics.Histogram {
				continue
			}
			if m.Distribution.Bounds[0] != 0.001 || m.Distribution.Buckets[0] != 0 {
				t.Fatalf("%+v", m.Distribution)
			}
			m.Distribution.Bounds[0], m.Distribution.Buckets[0] = 7, 7
		}
	}
}

// Many readers at once, while a client works: no counter ever goes back, a histogram always
// adds up, and at the end everybody sees the same.
func TestMetricsWhileWorking(t *testing.T) {
	plc, err := simplc.StartInMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = plc.Close() }()
	target := plc.Target()
	sess, err := client.DialSession(t.Context(), target.Address, client.Reconnect{}, target.Options()...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	c, err := sess.Client()
	if err != nil {
		t.Fatal(err)
	}

	ctx, stop := context.WithCancel(t.Context())
	var readers, workers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			last := map[string]float64{}
			for ctx.Err() == nil {
				for _, m := range sess.Stats().Metrics() {
					v := m.Value
					if m.Kind == metrics.Histogram {
						var sum uint64
						for _, n := range m.Distribution.Buckets {
							sum += n
						}
						if v = float64(m.Distribution.Count); sum != m.Distribution.Count {
							t.Errorf("%s: %d in the buckets of %d", m.Name, sum, m.Distribution.Count)
						}
					}
					if m.Kind != metrics.Gauge && v < last[m.Name] {
						t.Errorf("%s went from %v to %v", m.Name, last[m.Name], v)
					}
					last[m.Name] = v
				}
			}
		})
	}
	const each = 100
	for range 4 {
		workers.Go(func() {
			for range each {
				if _, err := c.Device(target.Device).State(t.Context()); err != nil {
					t.Error(err)
				}
			}
		})
	}
	workers.Wait()
	stop()
	readers.Wait()

	for _, m := range sess.Stats().Metrics() {
		if m.Name == "ads.client.requests" && m.Value != 4*each || m.Name == "ads.client.answer_time" && m.Distribution.Count != 4*each {
			t.Errorf("%s: %v, %d", m.Name, m.Value, m.Distribution.Count)
		}
	}
}

// Asking costs a slice for the metrics, and two for the histogram.
func TestMetricsAllocations(t *testing.T) {
	var s client.Stats
	if n := testing.AllocsPerRun(100, func() { _ = s.Metrics() }); n > 3 {
		t.Errorf("%v allocations", n)
	}
}

func TestKind(t *testing.T) {
	if s := fmt.Sprint(metrics.Counter, metrics.Gauge, metrics.Histogram, metrics.Kind(9)); s != "counter gauge histogram Kind(9)" {
		t.Error(s)
	}
}

func Example() {
	stats := client.Stats{Requests: 12, Pending: 1} // of Client.Stats
	for _, m := range stats.Metrics() {
		if m.Kind != metrics.Histogram && m.Value > 0 {
			fmt.Println(m.Name, m.Kind, m.Value, m.Unit)
		}
	}
	// Output:
	// ads.client.requests counter 12 {request}
	// ads.client.pending gauge 1 {request}
}
