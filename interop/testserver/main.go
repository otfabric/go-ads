// SPDX-License-Identifier: MIT

// Command testserver serves a fixture with package server, for the
// interoperability tests: every symbol whose name has "scratch" or "watched"
// in it is writable, and so are those of the fixture "types". It takes the state
// that a WriteControl asks for. A method answers the calls that the fixture lists, and any
// other with 0x706. There is a second device
// on the next port, behind the same [server.Router]. With -udp it also identifies itself and answers route
// requests: it accepts the user Administrator with the password 1.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"net/netip"
	"os"
	"slices"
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
	var opts, device []server.Option // of the router, and of the device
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
		device = append(device, server.WithCompatibility(server.DotNetAddNotification))
		return nil
	})
	declared := flag.Bool("declarations", false, "add symbols whose value depends on more than their type")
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
	router, err := server.NewRouter(append(opts, server.WithEvents(func(e server.Event) { fmt.Printf("%+v\n", e) }))...)
	if err != nil {
		return err
	}
	s, err := server.New(addr, append(device, server.WithInfo(adscodec.DeviceInfo{Name: f.DeviceName, Major: v.Major, Minor: v.Minor, Build: v.Build}))...)
	if err != nil {
		return err
	}
	if err := errors.Join(router.Add(s), addSecond(router, addr, device)); err != nil {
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
	if *declared {
		if err := addDeclarations(s); err != nil {
			return err
		}
	}
	if *udp != "" {
		r, err := discovery.NewResponder(discovery.Info{NetID: addr.NetID, Name: f.DeviceName, Version: discovery.Version{Major: v.Major, Minor: v.Minor, Build: v.Build}}, addRoute)
		if err != nil {
			return err
		}
		go func() { fmt.Fprintln(os.Stderr, "testserver:", r.ListenAndServe(*udp)) }()
	}
	return router.ListenAndServe(*listen)
}

// addSecond adds a device with the same NetID on the next port. It has another
// state and one symbol of its own.
func addSecond(r *server.Router, first ams.Addr, opts []server.Option) error {
	s, err := server.New(ams.Addr{NetID: first.NetID, Port: first.Port + 1}, append(slices.Clone(opts), server.WithInfo(adscodec.DeviceInfo{Name: "Second", Major: 1, Minor: 2, Build: 3}))...)
	if err != nil {
		return err
	}
	s.SetState(adscodec.DeviceState{ADS: adscodec.StateStop, Device: 9})
	return errors.Join(r.Add(s), s.AddSymbol(server.Symbol{Name: "Second.value", Type: "INT", Writable: true, Data: []byte{0xD2, 0x04}}))
}

// addDeclarations adds strings with an encoding, and a structure that extends
// another one: once with all members in its entry, and once with its own only.
func addDeclarations(s *server.Server) error {
	utf8 := []adscodec.Attribute{{Name: "TcEncoding", Value: "UTF-8"}}
	number := func(name string, offset uint32) adscodec.DataType {
		return adscodec.DataType{Name: name, Type: "INT", DataType: 2, Offset: offset, Size: 2}
	}
	structure := func(name, base string, size uint32, members ...adscodec.DataType) adscodec.DataType {
		return adscodec.DataType{Name: name, Type: base, DataType: 65, Size: size, Members: members}
	}
	text := adscodec.DataType{Name: "text", Type: "STRING(7)", DataType: 30, Size: 8, Attributes: utf8}
	plain := adscodec.DataType{Name: "plain", Type: "STRING(7)", DataType: 30, Offset: 8, Size: 8}
	list := adscodec.DataType{Name: "ARRAY [0..1] OF STRING(7)", Type: "STRING(7)", DataType: 30, Size: 16, Dimensions: []adscodec.Dimension{{Lower: 0, Length: 2}}}
	if err := s.AddTypes(adscodec.DataType{Name: "INT", DataType: 2, Size: 2}, adscodec.DataType{Name: "STRING(7)", DataType: 30, Size: 8},
		list,
		adscodec.DataType{Name: "T_Text", Type: "STRING(7)", DataType: 30, Size: 8, Attributes: utf8},
		structure("ST_Texts", "", 16, text, plain), structure("ST_Holder", "", 16, adscodec.DataType{Name: "list", Type: list.Name, DataType: 30, Size: 16, Attributes: utf8}), structure("ST_Base", "", 2, number("a", 0)),
		structure("ST_Own", "ST_Base", 4, number("b", 2)), structure("ST_All", "ST_Base", 4, number("a", 0), number("b", 2))); err != nil {
		return err
	}
	euro, e := []byte("\u20ac\x00\x00\x00\x00\x00"), []byte("\xe9\x00\x00\x00\x00\x00\x00\x00")
	for _, sym := range []server.Symbol{
		{Name: "Declared.text", Type: "STRING(7)", Attributes: utf8, Data: euro}, {Name: "Declared.plain", Type: "STRING(7)", Data: e},
		{Name: "Declared.texts", Type: "ST_Texts", Data: append(append([]byte{}, euro...), e...)},
		{Name: "Declared.list", Type: "ARRAY [0..1] OF STRING(7)", Attributes: utf8, Data: append(append([]byte{}, euro...), euro...)},
		{Name: "Declared.alias", Type: "T_Text", Data: euro},
		{Name: "Declared.holder", Type: "ST_Holder", Data: append(append([]byte{}, euro...), euro...)},
		{Name: "Declared.own", Type: "ST_Own", Data: []byte{1, 0, 2, 0}}, {Name: "Declared.all", Type: "ST_All", Data: []byte{1, 0, 2, 0}},
	} {
		if err := s.AddSymbol(sym); err != nil {
			return err
		}
	}
	return nil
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
