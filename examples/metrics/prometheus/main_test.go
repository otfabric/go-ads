// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/examples/internal/extest"
	"github.com/otfabric/go-ads/server"
)

// What a scrape has, for a counter, a value of now and a histogram.
func TestCollector(t *testing.T) {
	s := client.Stats{Requests: 5, Memory: 64, AnswerTime: client.Latency{Count: 4, Sum: 7 * time.Second}}
	s.AnswerTime.Buckets[0], s.AnswerTime.Buckets[2], s.AnswerTime.Buckets[12] = 2, 1, 1
	const want = `
# HELP ads_client_answer_time_seconds Time from a request to its answer, errors included.
# TYPE ads_client_answer_time_seconds histogram
ads_client_answer_time_seconds_bucket{le="0.001"} 2
ads_client_answer_time_seconds_bucket{le="0.002"} 2
ads_client_answer_time_seconds_bucket{le="0.005"} 3
ads_client_answer_time_seconds_bucket{le="0.01"} 3
ads_client_answer_time_seconds_bucket{le="0.02"} 3
ads_client_answer_time_seconds_bucket{le="0.05"} 3
ads_client_answer_time_seconds_bucket{le="0.1"} 3
ads_client_answer_time_seconds_bucket{le="0.2"} 3
ads_client_answer_time_seconds_bucket{le="0.5"} 3
ads_client_answer_time_seconds_bucket{le="1"} 3
ads_client_answer_time_seconds_bucket{le="2"} 3
ads_client_answer_time_seconds_bucket{le="5"} 3
ads_client_answer_time_seconds_bucket{le="+Inf"} 4
ads_client_answer_time_seconds_sum 7
ads_client_answer_time_seconds_count 4
# HELP ads_client_memory_bytes Memory counted against the limit of the client.
# TYPE ads_client_memory_bytes gauge
ads_client_memory_bytes 64
# HELP ads_client_requests_total Requests that were sent.
# TYPE ads_client_requests_total counter
ads_client_requests_total 5
`
	if err := testutil.CollectAndCompare(collector(s.Metrics), strings.NewReader(want),
		"ads_client_answer_time_seconds", "ads_client_memory_bytes", "ads_client_requests_total"); err != nil {
		t.Error(err)
	}
}

// Everything that has counters fits into one registry, by the rules of Prometheus.
func TestRules(t *testing.T) {
	r := prometheus.NewPedanticRegistry()
	r.MustRegister(collector(client.SessionStats{}.Metrics), collector(client.SessionSubscriptionStats{}.Metrics), collector(server.Stats{}.Metrics))
	if _, err := r.Gather(); err != nil {
		t.Error(err)
	}
	problems, err := testutil.GatherAndLint(r)
	if err != nil {
		t.Error(err)
	}
	for _, p := range problems {
		t.Errorf("%s: %s", p.Metric, p.Text)
	}
}

// The program answers scrapes, several at once, while it works.
func TestRun(t *testing.T) {
	plc := extest.PLC(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- run(ctx, &out, l, plc.Target(), time.Millisecond, time.Hour) }()

	web := &http.Client{Transport: &http.Transport{}}
	defer web.CloseIdleConnections()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 5 {
				r, err := web.Get("http://" + l.Addr().String() + "/metrics")
				if err != nil {
					t.Error(err)
					return
				}
				b, err := io.ReadAll(r.Body)
				_ = r.Body.Close()
				// More scrapes than are allowed at once get 503.
				if err != nil || r.StatusCode != http.StatusOK && r.StatusCode != http.StatusServiceUnavailable {
					t.Errorf("%s, %v", r.Status, err)
				}
				if r.StatusCode == http.StatusOK && !strings.Contains(string(b), `ads_session_connections_total{plc="line 1"} 1`) {
					t.Errorf("no session in:\n%s", b)
				}
			}
		})
	}
	wg.Wait()
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	extest.Equal(t, out.String(), "http://"+l.Addr().String()+"/metrics\n")
}
