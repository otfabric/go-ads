// SPDX-License-Identifier: MIT

package server

import "github.com/otfabric/go-ads/metrics"

// Metrics returns the counters of a server or a router for a metrics system, as ads.server.*: see
// package metrics.
func (s Stats) Metrics() []metrics.Metric {
	return []metrics.Metric{
		{Name: "ads.server.accepted", Unit: "{connection}", Kind: metrics.Counter, Value: float64(s.Accepted), Help: "Connections that were accepted."},
		{Name: "ads.server.refused", Unit: "{connection}", Kind: metrics.Counter, Value: float64(s.Refused), Help: "Connections that were refused."},
		{Name: "ads.server.requests", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.Requests), Help: "Requests answered or being answered."},
		{Name: "ads.server.malformed", Unit: "{frame}", Kind: metrics.Counter, Value: float64(s.Malformed), Help: "Frames that were refused, dropped or ended a connection."},
		{Name: "ads.server.notifications", Unit: "{frame}", Kind: metrics.Counter, Value: float64(s.Notifications), Help: "Notification frames that were sent."},
		{Name: "ads.server.delayed", Unit: "{sample}", Kind: metrics.Counter, Value: float64(s.Delayed), Help: "Samples put off because the client was slow or memory was short."},
		{Name: "ads.server.unrouted", Unit: "{frame}", Kind: metrics.Counter, Value: float64(s.Unrouted), Help: "Frames of local programs and forwarded devices that were dropped."},
		{Name: "ads.server.compatibility", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.Compatibility), Help: "Requests accepted because of the compatibility options."},
		{Name: "ads.server.handlers_busy", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.HandlersBusy), Help: "Requests refused because every handler slot was taken."},
		{Name: "ads.server.handlers_late", Unit: "{handler}", Kind: metrics.Counter, Value: float64(s.HandlersLate), Help: "Handlers that returned after their request had ended."},
		{Name: "ads.server.unauthorized", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.Unauthorized), Help: "Requests refused by the authorizer, or because it failed."},
		{Name: "ads.server.authorizer_failed", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.AuthorizerFailed), Help: "Requests refused because the authorizer failed."},
		{Name: "ads.server.authorizer_busy", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.AuthorizerBusy), Help: "Requests refused because they got no place for their decision."},
		{Name: "ads.server.authorizer_waited", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.AuthorizerWaited), Help: "Times that a request waited for a place for its decision."},
		{Name: "ads.server.panics", Unit: "{panic}", Kind: metrics.Counter, Value: float64(s.Panics), Help: "Functions of the application, connections and listeners that panicked."},
		{Name: "ads.server.faults", Unit: "{fault}", Kind: metrics.Counter, Value: float64(s.Faults), Help: "Panics of the server itself in what all connections share."},
		{Name: "ads.server.limits_reached", Unit: "{refusal}", Kind: metrics.Counter, Value: float64(s.LimitsReached), Help: "Refusals because of a limit, but for connections."},
		{Name: "ads.server.first_frame_late", Unit: "{connection}", Kind: metrics.Counter, Value: float64(s.FirstFrameLate), Help: "Connections ended as their first frame came too late."},
		{Name: "ads.server.routes_forgotten", Unit: "{route}", Kind: metrics.Counter, Value: float64(s.RoutesForgotten), Help: "Routes of logins that made room for a newer one."},
		{Name: "ads.server.refused_unlisted", Unit: "{connection}", Kind: metrics.Counter, Value: float64(s.RefusedUnlisted), Help: "Refused connections without an event of their own."},
		{Name: "ads.server.requests_unlisted", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.RequestsUnlisted), Help: "Refused requests without an event of their own."},
		{Name: "ads.server.source_events_unlisted", Unit: "{event}", Kind: metrics.Counter, Value: float64(s.SourceEventsUnlisted), Help: "Events that were not reported, as their source had its share of the queue."},
		{Name: "ads.server.events_dropped", Unit: "{event}", Kind: metrics.Counter, Value: float64(s.EventsDropped), Help: "Events of changes lost because the event function was slow."},
		{Name: "ads.server.refused_events_dropped", Unit: "{event}", Kind: metrics.Counter, Value: float64(s.RefusedEventsDropped), Help: "Events of refused connections lost because the event function was slow."},
		{Name: "ads.server.request_events_dropped", Unit: "{event}", Kind: metrics.Counter, Value: float64(s.RequestEventsDropped), Help: "Events of refused requests and limits lost because the event function was slow."},
		{Name: "ads.server.security_events_dropped", Unit: "{event}", Kind: metrics.Counter, Value: float64(s.SecurityEventsDropped), Help: "All other events lost because the event function was slow."},
		{Name: "ads.server.log_dropped", Unit: "{record}", Kind: metrics.Counter, Value: float64(s.LogDropped), Help: "Log records lost because the logger was slow."},
		{Name: "ads.server.connections", Unit: "{connection}", Kind: metrics.Gauge, Value: float64(s.Connections), Help: "Connections that are open."},
		{Name: "ads.server.handlers", Unit: "{handler}", Kind: metrics.Gauge, Value: float64(s.Handlers), Help: "Handlers that run, late ones included."},
		{Name: "ads.server.authorizers", Unit: "{decision}", Kind: metrics.Gauge, Value: float64(s.Authorizers), Help: "Decisions of the authorizer that run, late ones included."},
		{Name: "ads.server.memory", Unit: "By", Kind: metrics.Gauge, Value: float64(s.Memory), Help: "Memory counted against the limit of the server."},
	}
}
