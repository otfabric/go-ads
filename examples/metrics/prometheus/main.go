// SPDX-License-Identifier: MIT

// Command prometheus serves the counters of a session on /metrics, for the time of -for,
// and reads a value of the device every -every meanwhile. The part to copy is
// collector.go.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/examples/internal/cli"
	"github.com/otfabric/go-ads/internal/simplc"
	"github.com/otfabric/go-ads/metrics"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:9112", "where to serve /metrics")
	every := flag.Duration("every", time.Second, "how often to read the value")
	d := flag.Duration("for", time.Minute, "how long to run")
	cli.Main(func(ctx context.Context, w io.Writer, t simplc.Target) error {
		l, err := net.Listen("tcp", *listen)
		if err != nil {
			return err
		}
		return run(ctx, w, l, t, *every, *d)
	})
}

func run(ctx context.Context, w io.Writer, l net.Listener, t simplc.Target, every, d time.Duration) error {
	defer func() { _ = l.Close() }()
	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sess, err := client.DialSession(dial, t.Address, client.Reconnect{}, t.Options()...)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = sess.Close() }()

	// One registry for the program, and one collector for each PLC, with its label.
	registry := prometheus.NewRegistry()
	line1 := prometheus.WrapRegistererWith(prometheus.Labels{"plc": "line 1"}, registry)
	if err := line1.Register(collector(func() []metrics.Metric { return sess.Stats().Metrics() })); err != nil {
		return fmt.Errorf("register: %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{MaxRequestsInFlight: 4}))
	web := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	served := make(chan error, 1)
	go func() { served <- web.Serve(l) }()
	defer func() { _ = web.Close() }()
	if _, err := fmt.Fprintf(w, "http://%s/metrics\n", l.Addr()); err != nil {
		return err
	}

	end := time.NewTimer(d)
	defer end.Stop()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		// The work of the program. What fails is in the counters.
		if c, err := sess.Client(); err == nil {
			_, _ = client.Read[int16](ctx, c.Device(t.Device), "Main.level")
		}
		select {
		case <-tick.C:
		case <-end.C:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		case err := <-served:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return fmt.Errorf("serve: %w", err)
		}
	}
}
