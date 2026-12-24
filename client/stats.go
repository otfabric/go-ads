// SPDX-License-Identifier: MIT

package client

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"
)

// Stats counts what a client did and dropped since [Dial].
type Stats struct {
	Requests      uint64 `json:"requests"`      // sent
	Answers       uint64 `json:"answers"`       // delivered to a request, errors included
	Notifications uint64 `json:"notifications"` // frames received
	SamplesLost   uint64 `json:"samplesLost"`   // by full notification queues or the memory limit
	Malformed     uint64 `json:"malformed"`     // frames that were dropped or ended the connection
	Unmatched     uint64 `json:"unmatched"`     // late answers, and samples and frames nobody waits for
	Compatibility uint64 `json:"compatibility"` // frames accepted because of [WithCompatibility]
	LogDropped    uint64 `json:"logDropped"`    // log records lost because the logger was slow
	Pending       int    `json:"pending"`       // requests waiting now
	Subscriptions int    `json:"subscriptions"` // now
	Handles       int    `json:"handles"`       // open symbol handles now
	Memory        int64  `json:"memory"`        // bytes counted against [Limits].Memory now
}

type counters struct {
	requests, answers, notifications, lost, malformed, unmatched, compatibility atomic.Uint64
}

// Stats returns the counters. They stay readable after Close.
func (c *Client) Stats() Stats {
	s := Stats{
		Requests: c.stats.requests.Load(), Answers: c.stats.answers.Load(), Notifications: c.stats.notifications.Load(),
		SamplesLost: c.stats.lost.Load(), Malformed: c.stats.malformed.Load(), Unmatched: c.stats.unmatched.Load(),
		Compatibility: c.stats.compatibility.Load(), LogDropped: c.log.Dropped(), Memory: c.memory.Load(),
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s.Pending, s.Subscriptions, s.Handles = len(c.pending), len(c.subs), c.handles
	return s
}

// record is a log record made of values the client owns.
type record struct {
	level         slog.Level
	msg, reason   string
	router, local string
	suppressed    uint64
}

func (r record) write(l *slog.Logger) {
	attrs := []slog.Attr{slog.String("router", r.router), slog.String("local", r.local)}
	if r.reason != "" {
		attrs = append(attrs, slog.String("reason", r.reason))
	}
	if r.suppressed > 0 {
		attrs = append(attrs, slog.Uint64("suppressed", r.suppressed))
	}
	l.LogAttrs(context.Background(), r.level, "ads client: "+r.msg, attrs...)
}

func (c *Client) logEvent(level slog.Level, msg, reason string) {
	if c.log != nil {
		c.log.Put(record{level: level, msg: msg, reason: reason, router: c.remote, local: c.local.String()})
	}
}

// count counts a dropped frame or sample, and logs it at a limited rate.
func (c *Client) count(n *atomic.Uint64, kind string, err error) {
	n.Add(1)
	if c.log == nil {
		return
	}
	c.logMu.Lock()
	ok, suppressed := c.limit.Allow(kind, time.Now())
	c.logMu.Unlock()
	if ok {
		c.log.Put(record{slog.LevelWarn, "dropped: " + kind, err.Error(), c.remote, c.local.String(), suppressed})
	}
}

func (c *Client) logRelease(err error) {
	c.logEvent(slog.LevelWarn, "not released on the device", err.Error())
}
