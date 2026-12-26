// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/otfabric/go-ads/adscodec"
)

// subscribeAll makes n subscriptions, with the handles 1 to n.
func subscribeAll(t *testing.T, c *Client, d *device, n int) []*Subscription {
	t.Helper()
	subs := make([]*Subscription, n)
	for i := range subs {
		go func() {
			h, _ := d.next()
			d.send(answerTo(h), append(number(0), number(uint32(i+1))...))
		}()
		s, err := c.Device(plcAddr).Subscribe(t.Context(), SubscribeRequest{Length: 1}, func(Sample) {})
		if err != nil {
			t.Fatal(err)
		}
		subs[i] = s
	}
	return subs
}

// shutdown calls Shutdown and returns when it waits for the device.
func shutdown(ctx context.Context, c *Client) <-chan error {
	done := make(chan error, 1)
	go func() { done <- c.Shutdown(ctx) }()
	synctest.Wait()
	return done
}

func TestShutdown(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		const n = 2*removals + 3
		subs := subscribeAll(t, c, d, n)
		done := shutdown(t.Context(), c)
		if _, err := c.Device(plcAddr).Subscribe(t.Context(), SubscribeRequest{Length: 1}, func(Sample) {}); !errors.Is(err, ErrClosed) || !errors.Is(err, ErrNotSent) {
			t.Error("a new subscription:", err)
		}
		removed := map[uint32]bool{}
		for range n {
			h, data := d.next()
			handle, err := adscodec.ParseHandle(data)
			if h.Command != adscodec.CmdDeleteNotification || err != nil || removed[handle] || c.Err() != nil {
				t.Fatal(h.Command, handle, err, c.Err())
			}
			removed[handle] = true
			d.send(answerTo(h), number(0))
		}
		if err := <-done; err != nil || !errors.Is(c.Err(), ErrClosed) {
			t.Error(err, c.Err())
		}
		for _, s := range subs {
			<-s.Done()
			if !errors.Is(s.Err(), ErrClosed) || s.Unsubscribe(t.Context()) != nil {
				t.Error(s.Err())
			}
		}
		if err := c.Shutdown(t.Context()); err != nil {
			t.Error("again:", err)
		}
	})
}

// A handler, and several goroutines, may call Shutdown.
func TestShutdownFromHandler(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		done := make(chan error, 1)
		running := make(chan struct{})
		subscribe(t, c, d, SubscribeRequest{}, func(Sample) {
			close(running)
			done <- c.Shutdown(context.Background())
		})
		var others sync.WaitGroup
		d.notify(1)
		<-running // the others could end the subscription before it has the sample
		for range 3 {
			others.Go(func() { _ = c.Shutdown(context.Background()) })
		}
		h, _ := d.next()
		d.send(answerTo(h), number(0))
		if err := <-done; err != nil {
			t.Error(err)
		}
		others.Wait()
	})
}

// Shutdown waits for a subscription that is being made and removes it, and for
// one that is being removed.
func TestShutdownWaits(t *testing.T) {
	run(t, nil, func(t *testing.T, c *Client, d *device) {
		s := subscribeAll(t, c, d, 1)[0]
		go func() { _ = s.Unsubscribe(context.Background()) }()
		remove, _ := d.next()
		go func() {
			_, _ = c.Device(plcAddr).Subscribe(context.Background(), SubscribeRequest{Length: 1}, func(Sample) {})
		}()
		add, _ := d.next()
		done := shutdown(t.Context(), c)
		d.send(answerTo(remove), number(0))
		d.send(answerTo(add), append(number(0), number(2)...))
		h, data := d.next()
		if handle, err := adscodec.ParseHandle(data); h.Command != adscodec.CmdDeleteNotification || handle != 2 || err != nil {
			t.Fatal(h.Command, handle, err)
		}
		select {
		case err := <-done:
			t.Fatal("too early:", err)
		default:
		}
		d.send(answerTo(h), number(0))
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestShutdownErrors(t *testing.T) {
	for name, test := range map[string]struct {
		want error
		do   func(t *testing.T, c *Client, d *device) error
	}{
		"refused": {adscodec.CodeInvalidNotifyHandle, func(t *testing.T, c *Client, d *device) error {
			subscribeAll(t, c, d, 2)
			done := shutdown(t.Context(), c)
			for _, code := range []adscodec.ReturnCode{adscodec.CodeInvalidNotifyHandle, 0} {
				h, _ := d.next()
				d.send(answerTo(h), number(uint32(code)))
			}
			return <-done
		}},
		"no answer": {context.DeadlineExceeded, func(t *testing.T, c *Client, d *device) error {
			subscribeAll(t, c, d, 1)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			done := shutdown(ctx, c)
			d.next()
			return <-done
		}},
		"while one is being made": {context.DeadlineExceeded, func(t *testing.T, c *Client, d *device) error {
			go func() {
				_, _ = c.Device(plcAddr).Subscribe(context.Background(), SubscribeRequest{Length: 1}, func(Sample) {})
			}()
			d.next()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			return <-shutdown(ctx, c)
		}},
		"closed while one is being made": {nil, func(t *testing.T, c *Client, d *device) error {
			go func() {
				_, _ = c.Device(plcAddr).Subscribe(context.Background(), SubscribeRequest{Length: 1}, func(Sample) {})
			}()
			d.next()
			done := shutdown(t.Context(), c)
			_ = c.Close()
			return <-done
		}},
		"lost": {ErrConnectionLost, func(t *testing.T, c *Client, d *device) error {
			subscribeAll(t, c, d, 1)
			_ = d.Close()
			<-c.Disconnected()
			return c.Shutdown(t.Context())
		}},
	} {
		t.Run(name, func(t *testing.T) {
			run(t, nil, func(t *testing.T, c *Client, d *device) {
				if err := test.do(t, c, d); !errors.Is(err, test.want) || (err == nil) != (test.want == nil) {
					t.Errorf("%v, want %v", err, test.want)
				}
				if c.Err() == nil {
					t.Error("the connection is open")
				}
			})
		})
	}
}
