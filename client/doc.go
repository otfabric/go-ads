// SPDX-License-Identifier: MIT

// Package client is an ADS client.
//
// A [Client] is one connection to one AMS router, and a [Device] is one AMS
// address behind that router. Any number of goroutines may use them.
//
//	c, err := client.Dial(ctx, "192.0.2.1", client.WithLocalAddr(local))
//	if err != nil {
//		return err
//	}
//	defer c.Close()
//	plc := c.Device(ams.Addr{NetID: netID, Port: 851})
//	v, err := plc.ReadValue(ctx, "Main.counter")
//
// [Device.ReadValue] converts elementary types and strings. Structures, arrays
// and enumerations need the type table of the device:
//
//	types, err := plc.Types(ctx)
//	if err != nil {
//		return err
//	}
//	v, err := plc.ReadTyped(ctx, types, "Main.motor") // map[string]any
//
// # One connection for each router
//
// An AMS router keeps one connection for each IP address. A second client, or
// another ADS program on the same machine, can break the first one. Share a
// Client between goroutines and devices.
//
// The device answers only when it has a route to the AMS NetID of the client;
// without one, requests time out or the connection is closed.
//
// # Outcomes
//
// The client never repeats a request. An error that matches [ErrNotSent]
// means that nothing was sent. One that matches [ErrOutcomeUnknown] means that
// the device may have done what was asked: a timeout does not prove that a
// write failed. An [adscodec.ReturnCode] is the device's own answer.
//
// # Security
//
// ADS has no encryption and no authentication. Use it on a protected network.
package client
