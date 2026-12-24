// SPDX-License-Identifier: MIT

// Command testserver serves a fixture with package server, for the
// interoperability tests: every symbol whose name has "scratch" or "watched"
// in it is writable.
package main

import (
	"flag"
	"fmt"
	"net/netip"
	"os"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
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
	for _, sym := range f.Symbols {
		data, err := sym.Data()
		if err != nil {
			return err
		}
		name := strings.ToLower(sym.Name)
		if err := s.AddSymbol(server.Symbol{Name: sym.Name, Type: sym.Type, Data: data, Writable: strings.Contains(name, "scratch") || strings.Contains(name, "watched")}); err != nil {
			return err
		}
	}
	return s.ListenAndServe(*listen)
}
