// SPDX-License-Identifier: MIT

package discovery

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// Route is a route that a device should add, and the user of the device who
// may do that. All texts are ASCII. Formatting, logging or JSON never show the
// password.
type Route struct {
	Name      string    // of the route; the default is Address
	NetID     ams.NetID // of the client
	Address   string    // IP address or host name of the client, as the device should know it
	UserName  string
	Password  string `json:"-"`
	Temporary bool   // gone after a restart of TwinCAT
}

// String describes the route without the password.
func (r Route) String() string {
	return fmt.Sprintf("route %q to %s at %q, user %q, temporary %t", r.Name, r.NetID, r.Address, r.UserName, r.Temporary)
}

// GoString describes the route without the password.
func (r Route) GoString() string { return r.String() }

// LogValue describes the route without the password.
func (r Route) LogValue() slog.Value { return slog.StringValue(r.String()) }

// AddRoute asks the device at address, a host with an optional UDP port, to
// add a route. An [adscodec.ReturnCode] is the answer of a device that refuses:
// 0x704 for a wrong password. Some devices answer a wrong password with an
// invalid message instead, which gives [ErrInvalidAnswer] and an error text
// that says so.
//
// The user name and password are sent in clear, an empty password too. Without
// [InsecureSendPasswordInClear] AddRoute therefore sends nothing and returns
// [ErrPasswordInClear]. It never sends to a broadcast or multicast address,
// nor to a second address of a host name. TwinCAT 3 was seen to store the
// address the datagram came from instead of Route.Address.
func AddRoute(ctx context.Context, address string, r Route, opts ...Option) error {
	fail := func(err error) error { return fmt.Errorf("add route to %s: %w", address, err) }
	c, err := configure(opts)
	if err != nil {
		return fail(err)
	}
	if !c.inClear {
		return fail(fmt.Errorf("%w: %w", ErrNotSent, ErrPasswordInClear))
	}
	if r.Name == "" {
		r.Name = r.Address
	}
	tags, err := r.tags()
	if err != nil {
		return fail(fmt.Errorf("%w: %w", ErrNotSent, err))
	}
	to, err := resolve(ctx, address)
	if err != nil {
		return fail(err)
	}
	nets, err := networks()
	if err != nil {
		return fail(fmt.Errorf("%w: %w", ErrNotSent, err))
	}
	if !single(to.Addr(), nets) {
		return fail(fmt.Errorf("%w: %s is not the address of one device", ErrNotSent, to.Addr()))
	}
	m, err := c.exchange(ctx, to, adscodec.ServiceMessage{Service: adscodec.ServiceAddRoute, Source: ams.Addr{NetID: r.NetID}, Tags: tags})
	if err != nil {
		return fail(err)
	}
	t, ok := m.Tag(adscodec.TagStatus)
	if !ok || len(t.Data) != 4 {
		return fail(invalid(errors.New("no status")))
	}
	if err := adscodec.ReturnCode(binary.LittleEndian.Uint32(t.Data)).Err(); err != nil {
		return fail(err)
	}
	return nil
}

// single tells whether a is no broadcast, multicast or unspecified address, as
// far as this machine can know.
func single(a netip.Addr, nets []netip.Prefix) bool {
	if a.IsMulticast() || a.IsUnspecified() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return false
	}
	for _, p := range nets {
		if b, ok := broadcast(p); ok && (a == b || a == p.Masked().Addr()) {
			return false
		}
	}
	return true
}

func (r Route) tags() ([]adscodec.ServiceTag, error) {
	if r.Address == "" || r.UserName == "" || r.NetID == (ams.NetID{}) {
		return nil, fmt.Errorf("%w: a route needs an address, a user name and a NetID", adscodec.ErrValue)
	}
	tags := []adscodec.ServiceTag{{ID: adscodec.TagNetID, Data: r.NetID[:]}}
	for _, f := range []struct {
		id   adscodec.TagID
		text string
	}{
		{adscodec.TagRouteName, r.Name}, {adscodec.TagUserName, r.UserName}, {adscodec.TagPassword, r.Password}, {adscodec.TagHost, r.Address},
	} {
		t, err := adscodec.TextTag(f.id, f.text)
		if err != nil {
			return nil, err
		}
		tags = append(tags, t)
	}
	if r.Temporary {
		tags = append(tags, adscodec.ServiceTag{ID: adscodec.TagOptions, Data: []byte{1, 0, 0, 0}})
	}
	return tags, nil
}

// routeFrom is the reverse of tags.
func routeFrom(m adscodec.ServiceMessage) (Route, error) {
	var r Route
	for _, f := range []struct {
		id   adscodec.TagID
		text *string
	}{
		{adscodec.TagRouteName, &r.Name}, {adscodec.TagUserName, &r.UserName}, {adscodec.TagPassword, &r.Password}, {adscodec.TagHost, &r.Address},
	} {
		t, ok := m.Tag(f.id)
		if !ok {
			return r, fmt.Errorf("no tag %d", f.id)
		}
		*f.text = t.Text()
	}
	t, _ := m.Tag(adscodec.TagNetID)
	if len(t.Data) != len(r.NetID) {
		return r, fmt.Errorf("NetID of %d bytes", len(t.Data))
	}
	r.NetID = ams.NetID(t.Data)
	if t, ok := m.Tag(adscodec.TagOptions); ok {
		if len(t.Data) != 4 {
			return r, fmt.Errorf("options of %d bytes", len(t.Data))
		}
		r.Temporary = t.Data[0]&1 != 0
	}
	return r, nil
}
