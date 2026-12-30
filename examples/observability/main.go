// SPDX-License-Identifier: MIT

// Command observability shows what a client tells about itself: log records for
// log/slog on standard error, and its counters as a line of JSON on standard output
// every -every, for the time of -for. The counters are a snapshot without labels.
// Stats.Metrics has them for a metrics system: see examples/metrics.
//
// The library logs and reports nothing unless it is asked to. A record never has the
// value of a symbol. For the times of single requests see examples/recorder.
package main

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/examples/internal/cli"
	"github.com/otfabric/go-ads/internal/simplc"
)

func main() {
	every := flag.Duration("every", time.Second, "how often to work and to print the counters")
	d := flag.Duration("for", 3*time.Second, "how long to run")
	cli.Main(func(ctx context.Context, w io.Writer, t simplc.Target) error {
		return run(ctx, w, os.Stderr, t, *every, *d)
	})
}

func run(ctx context.Context, w, logs io.Writer, t simplc.Target, every, d time.Duration) error {
	out := cli.NewPrinter(w)
	// The client calls the logger on a goroutine of its own, through a queue: a
	// slow handler loses records, which the counter logDropped tells, and delays no
	// request. Of one kind of warning it gets one record each second at most.
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelInfo}))

	dial, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := t.Dial(dial, client.WithLogger(logger.With("plant", "line 1")))
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = c.Close() }()
	plc := c.Device(t.Device)

	end := time.NewTimer(d)
	defer end.Stop()
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
		case <-end.C:
			return finish(ctx, out, c)
		case <-ctx.Done():
			return errors.Join(ctx.Err(), finish(context.WithoutCancel(ctx), out, c))
		case <-c.Disconnected():
			// Err has the reason, and so has the log record "disconnected".
			return fmt.Errorf("connection lost: %w", c.Err())
		}

		// A snapshot of the counters, as a scrape of metrics would take it. A
		// request that has returned is in it.
		if err := counters(out, c.Stats()); err != nil {
			return err
		}

		// The work of the application: a value that the device has to give within
		// half of the interval.
		work, cancel := context.WithTimeout(ctx, every/2)
		b, err := plc.Read(work, simplc.GroupBatch, 0, 4)
		cancel()
		code, refused := errors.AsType[adscodec.ReturnCode](err)
		switch {
		case err == nil:
			out.Printf("batch %d\n", binary.LittleEndian.Uint32(b))
		case refused:
			out.Printf("batch: refused: %v\n", code)
		case errors.Is(err, client.ErrTimeout):
			// The answer can still come. The client drops it then, counts it as
			// unmatched and logs a warning.
			out.Printf("batch: no answer in %v\n", every/2)
		default:
			return fmt.Errorf("read the batch: %w", err)
		}
	}
}

// counters prints a snapshot. The fields have JSON names.
func counters(out *cli.Printer, s client.Stats) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	out.Printf("%s\n", b)
	return nil
}

// finish closes the client and waits until its logger was called for the last time:
// after that nothing is written to the log.
func finish(ctx context.Context, out *cli.Printer, c *client.Client) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := c.Close(); err != nil {
		return err
	}
	if err := c.Wait(ctx); err != nil {
		return err
	}
	// The counters stay readable after Close.
	if err := counters(out, c.Stats()); err != nil {
		return err
	}
	return out.Err()
}
