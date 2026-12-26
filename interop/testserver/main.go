// SPDX-License-Identifier: MIT

// Command testserver serves a fixture with package server, for the
// interoperability tests: every symbol whose name has "scratch" or "watched"
// in it is writable, and so are those of the fixture "types". It takes the state
// that a WriteControl asks for. A method answers the calls that the fixture lists, and any
// other with 0x706. With -udp it also identifies itself and answers route
// requests: it accepts the user Administrator with the password 1.
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/discovery"
	"github.com/otfabric/go-ads/interop"
	"github.com/otfabric/go-ads/server"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "testserver:", err)
		os.Exit(1)
	}
}

func run() error {
	fixture := flag.String("fixture", "", "fixture file")
	listen := flag.String("listen", "", "TCP address")
	var opts []server.Option
	flag.Func("route", "NETID=IP of a client, repeatable", func(s string) error {
		id, ip, _ := strings.Cut(s, "=")
		netID, err := ams.ParseNetID(id)
		if err != nil {
			return err
		}
		addr, err := netip.ParseAddr(ip)
		opts = append(opts, server.WithRoute(netID, addr))
		return err
	})
	flag.BoolFunc("dotnet", "accept what the .NET client sends", func(string) error {
		opts = append(opts, server.WithCompatibility(server.DotNetAddNotification))
		return nil
	})
	udp := flag.String("udp", "", "UDP address")
	flag.Parse()
	b, err := os.ReadFile(*fixture)
	if err != nil {
		return err
	}
	f, err := interop.ParseFixture(b)
	if err != nil {
		return err
	}
	addr, err := f.Addr()
	if err != nil {
		return err
	}
	v := f.DeviceVersion
	opts = append(opts, server.WithInfo(adscodec.DeviceInfo{Name: f.DeviceName, Major: v.Major, Minor: v.Minor, Build: v.Build}),
		server.WithEvents(func(e server.Event) { fmt.Printf("%+v\n", e) }))
	s, err := server.New(addr, opts...)
	if err != nil {
		return err
	}
	s.SetState(adscodec.DeviceState{ADS: adscodec.State(f.ADSState), Device: f.DeviceState})
	if err := s.AddTypes(f.DataTypes...); err != nil {
		return err
	}
	for _, sym := range f.Symbols {
		data, err := f.Data(sym)
		if err != nil {
			return err
		}
		name := strings.ToLower(sym.Name)
		if err := s.AddSymbol(server.Symbol{Name: sym.Name, Type: sym.Type, Data: data, Writable: strings.Contains(name, "scratch") || strings.Contains(name, "watched") || strings.HasPrefix(name, "types.")}); err != nil {
			return err
		}
	}
	s.HandleControl(func(_ context.Context, r server.Request) ([]byte, error) {
		s.SetState(adscodec.DeviceState{ADS: r.ADSState, Device: r.DeviceState})
		return nil, nil
	})
	if err := addMethods(s, f); err != nil {
		return err
	}
	if *udp != "" {
		r, err := discovery.NewResponder(discovery.Info{NetID: addr.NetID, Name: f.DeviceName, Version: discovery.Version{Major: v.Major, Minor: v.Minor, Build: v.Build}}, addRoute)
		if err != nil {
			return err
		}
		go func() { fmt.Fprintln(os.Stderr, "testserver:", r.ListenAndServe(*udp)) }()
	}
	return s.ListenAndServe(*listen)
}

func addMethods(s *server.Server, f interop.Fixture) error {
	for _, sym := range f.Symbols {
		for _, t := range f.Types {
			if t.Name != sym.Type {
				continue
			}
			for _, m := range t.Methods {
				if err := s.HandleMethod(sym.Name, m.Name, func(_ context.Context, c server.Call) (server.Result, error) {
					for _, known := range m.Calls {
						if bytes.Equal(known.Input, c.Request.Data) {
							return server.Result{Return: known.ReturnValue, Outputs: known.Outputs}, nil
						}
					}
					return server.Result{}, adscodec.CodeInvalidData
				}); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func addRoute(_ context.Context, r discovery.RouteRequest) error {
	fmt.Println(r)
	if r.UserName != "Administrator" || r.Password != "1" {
		return adscodec.CodeInvalidAccess
	}
	return nil
}
