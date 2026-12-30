// SPDX-License-Identifier: MIT

package client

import (
	"slices"

	"github.com/otfabric/go-ads/metrics"
)

// Metrics returns the counters for a metrics system, as ads.client.*: see package metrics.
// The answer time is in seconds.
func (s Stats) Metrics() []metrics.Metric {
	return []metrics.Metric{
		{Name: "ads.client.requests", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.Requests), Help: "Requests that were sent."},
		{Name: "ads.client.answers", Unit: "{answer}", Kind: metrics.Counter, Value: float64(s.Answers), Help: "Answers that were given to a request, errors included."},
		{Name: "ads.client.notifications", Unit: "{frame}", Kind: metrics.Counter, Value: float64(s.Notifications), Help: "Notification frames that were received."},
		{Name: "ads.client.samples_lost", Unit: "{sample}", Kind: metrics.Counter, Value: float64(s.SamplesLost), Help: "Samples dropped by full notification queues or the memory limit."},
		{Name: "ads.client.malformed", Unit: "{frame}", Kind: metrics.Counter, Value: float64(s.Malformed), Help: "Frames that were dropped or ended the connection."},
		{Name: "ads.client.unmatched", Unit: "{frame}", Kind: metrics.Counter, Value: float64(s.Unmatched), Help: "Late answers, and samples and frames that nobody waits for."},
		{Name: "ads.client.compatibility", Unit: "{frame}", Kind: metrics.Counter, Value: float64(s.Compatibility), Help: "Frames accepted because of the compatibility options."},
		{Name: "ads.client.log_dropped", Unit: "{record}", Kind: metrics.Counter, Value: float64(s.LogDropped), Help: "Log records lost because the logger was slow."},
		{Name: "ads.client.pruned", Unit: "{subscription}", Kind: metrics.Counter, Value: float64(s.Pruned), Help: "Subscriptions of earlier connections that were deleted at the device."},
		{Name: "ads.client.prune_failed", Unit: "{subscription}", Kind: metrics.Counter, Value: float64(s.PruneFailed), Help: "Subscriptions of earlier connections that could not be deleted at the device."},
		{Name: "ads.client.device_errors", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.DeviceErrors), Help: "Requests answered with an ADS error code."},
		{Name: "ads.client.timeouts", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.Timeouts), Help: "Requests ended by the request timeout or a deadline."},
		{Name: "ads.client.cancelled", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.Cancelled), Help: "Requests ended because their context was cancelled."},
		{Name: "ads.client.connection_lost", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.ConnectionLost), Help: "Requests ended with the connection, or that found none."},
		{Name: "ads.client.not_sent", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.NotSent), Help: "Requests refused in the client: a limit, or what the request asks for."},
		{Name: "ads.client.invalid", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.Invalid), Help: "Requests whose answer could not be used."},
		{Name: "ads.client.pending", Unit: "{request}", Kind: metrics.Gauge, Value: float64(s.Pending), Help: "Requests that wait for an answer."},
		{Name: "ads.client.subscriptions", Unit: "{subscription}", Kind: metrics.Gauge, Value: float64(s.Subscriptions), Help: "Subscriptions of the connection."},
		{Name: "ads.client.handles", Unit: "{handle}", Kind: metrics.Gauge, Value: float64(s.Handles), Help: "Open symbol handles."},
		{Name: "ads.client.memory", Unit: "By", Kind: metrics.Gauge, Value: float64(s.Memory), Help: "Memory counted against the limit of the client."},
		{Name: "ads.client.answer_time", Unit: "s", Kind: metrics.Histogram, Distribution: s.AnswerTime.distribution(), Help: "Time from a request to its answer, errors included."},
	}
}

func (l Latency) distribution() metrics.Distribution {
	d := metrics.Distribution{Count: l.Count, Sum: l.Sum.Seconds(), Bounds: make([]float64, len(latencyBounds)), Buckets: slices.Clone(l.Buckets[:])}
	for i, b := range latencyBounds {
		d.Bounds[i] = b.Seconds()
	}
	return d
}

// Metrics returns the counters of the session as ads.session.*, and those of Total, over
// all its connections, as ads.client.*: the names that a [Client] has.
func (s SessionStats) Metrics() []metrics.Metric {
	return append([]metrics.Metric{
		{Name: "ads.session.connections", Unit: "{connection}", Kind: metrics.Counter, Value: float64(s.Connections), Help: "Connections that were made, the first included."},
		{Name: "ads.session.failed_attempts", Unit: "{attempt}", Kind: metrics.Counter, Value: float64(s.FailedAttempts), Help: "Attempts to connect again that failed."},
		{Name: "ads.session.subscriptions", Unit: "{subscription}", Kind: metrics.Gauge, Value: float64(s.Subscriptions), Help: "Subscriptions that the session keeps."},
		{Name: "ads.session.unfinished", Unit: "{connection}", Kind: metrics.Gauge, Value: float64(s.Unfinished), Help: "Earlier connections that have not ended, as a handler of theirs still runs."},
	}, s.Total.Metrics()...)
}

// Metrics returns the counters of the subscription for a metrics system, as
// ads.subscription.*. None says which subscription it is: that is a label for the program.
func (s SessionSubscriptionStats) Metrics() []metrics.Metric {
	return []metrics.Metric{
		{Name: "ads.subscription.subscribed", Unit: "{subscription}", Kind: metrics.Counter, Value: float64(s.Subscribed), Help: "Times that the subscription was made at the device."},
		{Name: "ads.subscription.samples", Unit: "{sample}", Kind: metrics.Counter, Value: float64(s.Samples), Help: "Samples given to the handler."},
		{Name: "ads.subscription.gaps", Unit: "{gap}", Kind: metrics.Counter, Value: float64(s.Gaps), Help: "Gaps given to the handler."},
		{Name: "ads.subscription.unknown", Unit: "{attempt}", Kind: metrics.Counter, Value: float64(s.Unknown), Help: "Times that a router said, when it was made again, that the device did not answer."},
		{Name: "ads.subscription.unanswered", Unit: "{attempt}", Kind: metrics.Counter, Value: float64(s.Unanswered), Help: "Times that a request to make it again had no answer in time."},
		{Name: "ads.subscription.lost", Unit: "{sample}", Kind: metrics.Counter, Value: float64(s.Lost), Help: "Samples dropped by the full queue or the memory limit."},
	}
}
