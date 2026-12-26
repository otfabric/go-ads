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
//	motor, err := plc.OpenTyped(ctx, types, "Main.motor")
//	if err != nil {
//		return err
//	}
//	defer motor.Close(ctx)
//	v, err := motor.Read(ctx) // map[string]any
//
// The [TypedHandle] checks for each read and before each write that the PLC
// program is still the one the types are from. When it changed, the error matches [ErrStaleTypes]:
// read the types and open the symbol again. That is best effort and no
// transaction, see [TypedHandle.Write]. [Device.ReadValue] and
// [Device.WriteValue] do the same for one access, and [Handle] gives the bytes
// without any check.
//
// # Method calls
//
// [Device.CallMethod] and [Device.OpenMethod] call a method of a function block.
// This is experimental. A call runs code in the PLC and is never repeated:
// [MethodHandle.Call] says what each error means.
//
// # One connection for each router
//
// An AMS router keeps one connection for each IP address. A second client, or
// another ADS program on the same machine, can break the first one. Share a
// Client between goroutines and devices.
//
// A Client ends with its connection. [DialSession] gives a [Session], which connects
// again and brings its subscriptions back, for programs that run unattended.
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
