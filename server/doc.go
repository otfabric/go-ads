// SPDX-License-Identifier: MIT

// Package server is an ADS device: it answers the ADS commands for a table of
// symbols and for index groups of the application.
//
//	s, err := server.New(ams.Addr{NetID: netID, Port: 851},
//		server.WithRoute(clientNetID, netip.MustParseAddr("192.0.2.20")))
//	if err != nil {
//		return err
//	}
//	err = s.AddSymbol(server.Symbol{Name: "Main.counter", Type: "INT", Writable: true})
//	if err != nil {
//		return err
//	}
//	defer s.Close()
//	return s.ListenAndServe("192.0.2.10:48898")
//
// A [Router] has several of them behind one address, as TwinCAT has. They share its
// routes and limits:
//
//	r, err := server.NewRouter(server.WithRoute(clientNetID, clientIP))
//	if err != nil {
//		return err
//	}
//	err = errors.Join(r.Add(plc), r.Add(motion))
//
// # Security
//
// ADS has no encryption and no authentication. The server is closed by
// default: it listens on loopback, refuses clients without a route, refuses to
// write symbols that are not Writable, and refuses WriteControl. A route is a
// filter on addresses that a client claims, not a proof of who it is.
//
// # Application code
//
// A [Handler] or a [MethodHandler] runs on a goroutine of its own. At most Limits.Handlers run at
// once; more requests get [adscodec.CodeBusy]. A handler that takes longer
// than the handler timeout has its request answered with
// [adscodec.CodeDeviceTimeout] and its context cancelled, but goes on, and
// counts against the limit until it returns. What it did is not undone. A
// panic is answered with [adscodec.CodeDeviceError]. Handlers may call every
// method of the server except Wait.
package server
