// SPDX-License-Identifier: MIT

// Command opentelemetry gives the counters of a session to the OpenTelemetry SDK, which
// prints them every -every, for the time of -for. Another exporter, such as the one for
// OTLP, takes the place of the one that prints. The part to copy is producer.go.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/stdout/stdoutmetric"
	"go.opentelemetry.io/otel/sdk/metric"

	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/examples/internal/cli"
	"github.com/otfabric/go-ads/internal/simplc"
	"github.com/otfabric/go-ads/metrics"
)

func main() {
	every := flag.Duration("every", 2*time.Second, "how often to export")
	d := flag.Duration("for", 5*time.Second, "how long to run")
	cli.Main(func(ctx context.Context, w io.Writer, t simplc.Target) error {
		exporter, err := stdoutmetric.New(stdoutmetric.WithWriter(w), stdoutmetric.WithPrettyPrint())
		if err != nil {
			return err
		}
		return run(ctx, exporter, t, *every, *d)
	})
}

func run(ctx context.Context, exporter metric.Exporter, t simplc.Target, every, d time.Duration) (err error) {
	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	since := time.Now()
	sess, err := client.DialSession(dial, t.Address, client.Reconnect{}, t.Options()...)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = sess.Close() }()

	// One producer for each PLC, with its attribute. The goroutine that asks at each
	// interval is that of the reader, and none of go-ads.
	line1 := producer{
		read:  func() []metrics.Metric { return sess.Stats().Metrics() },
		since: since,
		attrs: attribute.NewSet(attribute.String("plc", "line 1")),
	}
	provider := metric.NewMeterProvider(metric.WithReader(
		metric.NewPeriodicReader(exporter, metric.WithInterval(every), metric.WithProducer(line1))))
	// It exports once more, so that nothing since the last interval is lost.
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		err = errors.Join(err, provider.Shutdown(ctx))
	}()

	end := time.NewTimer(d)
	defer end.Stop()
	tick := time.NewTicker(time.Second)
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
		}
	}
}
