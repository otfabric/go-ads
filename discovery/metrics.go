// SPDX-License-Identifier: MIT

package discovery

import "github.com/otfabric/go-ads/metrics"

// Metrics returns the counters for a metrics system, as ads.responder.*: see
// package metrics.
func (s ResponderStats) Metrics() []metrics.Metric {
	return []metrics.Metric{
		{Name: "ads.responder.requests", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.Requests), Help: "Datagrams that were valid requests."},
		{Name: "ads.responder.ignored", Unit: "{datagram}", Kind: metrics.Counter, Value: float64(s.Ignored), Help: "Datagrams that were no valid request."},
		{Name: "ads.responder.answers", Unit: "{answer}", Kind: metrics.Counter, Value: float64(s.Answers), Help: "Answers that were sent."},
		{Name: "ads.responder.route_requests", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.RouteRequests), Help: "Requests to add a route."},
		{Name: "ads.responder.routes_refused", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.RoutesRefused), Help: "Requests to add a route that were refused."},
		{Name: "ads.responder.handler_busy", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.HandlerBusy), Help: "Route requests refused because an earlier handler still ran."},
		{Name: "ads.responder.handler_late", Unit: "{request}", Kind: metrics.Counter, Value: float64(s.HandlerLate), Help: "Route requests refused because the handler did not return in time."},
		{Name: "ads.responder.panics", Unit: "{panic}", Kind: metrics.Counter, Value: float64(s.Panics), Help: "Panics of the route handler."},
		{Name: "ads.responder.log_dropped", Unit: "{record}", Kind: metrics.Counter, Value: float64(s.LogDropped), Help: "Log records lost because the logger was slow."},
	}
}
