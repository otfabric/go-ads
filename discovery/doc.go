// SPDX-License-Identifier: MIT

// Package discovery talks to the system service of TwinCAT devices on UDP port
// 48899: it finds devices and adds routes to them. A [Responder] is the other
// side.
//
//	d, err := discovery.Identify(ctx, "192.0.2.1")
//
// Beckhoff publishes no description of these datagrams, only code that uses
// them; docs/STANDARDS.md names the sources.
//
// # Security
//
// The datagrams have no encryption, and nothing proves who sent an answer:
// treat a [Device] as a claim. A route request carries a user name and
// password that everyone on the path can read, so [AddRoute] sends nothing
// without [InsecureSendPasswordInClear]. Where that is not acceptable, add the
// route on the device itself.
//
// # Outcomes
//
// Every call sends each datagram once. UDP may lose it or its answer: call
// [Identify] or [Search] again. After [AddRoute] ended with
// [ErrOutcomeUnknown], the device may have the route.
package discovery
