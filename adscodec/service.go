// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"fmt"
	"math"

	"github.com/otfabric/go-ads/ams"
)

// Services of a [ServiceMessage].
const (
	ServiceIdentify uint32 = 1 // who are you: no tags
	ServiceAddRoute uint32 = 6 // add a route to the device, with a user name and password in clear

	// ServiceAnswer is set in the service of an answer.
	ServiceAnswer uint32 = 1 << 31
)

// ServiceMessageLen is the length of a [ServiceMessage] without tags.
const ServiceMessageLen = 24

// serviceMagic starts every datagram.
const serviceMagic uint32 = 0x71146603

// TagID says what a [ServiceTag] holds.
type TagID uint16

// Tags of a [ServiceMessage]; a device may send others.
const (
	TagStatus      TagID = 1  // a [ReturnCode] in 4 bytes
	TagPassword    TagID = 2  // text
	TagVersion     TagID = 3  // of TwinCAT: major, minor, and the build in 2 bytes
	TagOSVersion   TagID = 4  // see [ParseOSVersion]
	TagHost        TagID = 5  // text: the name of the device, or the address of a route
	TagNetID       TagID = 7  // 6 bytes
	TagOptions     TagID = 9  // 4 bytes; 1 makes a route temporary
	TagRouteName   TagID = 12 // text
	TagUserName    TagID = 13 // text
	TagFingerprint TagID = 18 // text
)

// ServiceTag is a field of a [ServiceMessage].
type ServiceTag struct {
	ID   TagID
	Data []byte
}

// TextTag returns a tag with a text: ASCII without a zero byte, because no
// source gives the encoding. The error does not repeat the text, which may be
// a password.
func TextTag(id TagID, s string) (ServiceTag, error) {
	b, err := serviceText(s)
	if err != nil {
		return ServiceTag{}, fmt.Errorf("tag %d: %w", id, err)
	}
	return ServiceTag{id, b}, nil
}

// Text returns the data up to the first zero byte, as Latin-1.
func (t ServiceTag) Text() string { return untilZero(t.Data) }

func serviceText(s string) ([]byte, error) {
	for i := range len(s) {
		if s[i] == 0 || s[i] > 0x7E {
			return nil, fmt.Errorf("%w: byte %d of the text is not ASCII", ErrValue, i)
		}
	}
	return append([]byte(s), 0), nil
}

func untilZero(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return fromLatin1(b)
}

// ServiceMessage is a datagram of the system service on UDP port 48899.
type ServiceMessage struct {
	InvokeID uint32 // chosen by the requester, repeated in the answer
	Service  uint32
	Source   ams.Addr
	Tags     []ServiceTag
}

// Tag returns the first tag with an ID.
func (m ServiceMessage) Tag(id TagID) (ServiceTag, bool) {
	for _, t := range m.Tags {
		if t.ID == id {
			return t, true
		}
	}
	return ServiceTag{}, false
}

// Append appends the encoded message to b.
func (m ServiceMessage) Append(b []byte) ([]byte, error) {
	b = le.AppendUint32(b, serviceMagic)
	b = le.AppendUint32(b, m.InvokeID)
	b = le.AppendUint32(b, m.Service)
	b = append(b, m.Source.NetID[:]...)
	b = le.AppendUint16(b, m.Source.Port)
	b = le.AppendUint32(b, uint32(len(m.Tags)))
	for _, t := range m.Tags {
		if len(t.Data) > math.MaxUint16 {
			return nil, malformed("tag %d with %d bytes", t.ID, len(t.Data))
		}
		b = le.AppendUint16(b, uint16(t.ID))
		b = le.AppendUint16(b, uint16(len(t.Data)))
		b = append(b, t.Data...)
	}
	return b, nil
}

// ParseServiceMessage decodes a datagram.
func ParseServiceMessage(b []byte) (ServiceMessage, error) {
	if len(b) < ServiceMessageLen {
		return ServiceMessage{}, malformed("service message of %d bytes, want %d or more", len(b), ServiceMessageLen)
	}
	if m := le.Uint32(b); m != serviceMagic {
		return ServiceMessage{}, malformed("service message starts with %#x", m)
	}
	m := ServiceMessage{
		InvokeID: le.Uint32(b[4:]),
		Service:  le.Uint32(b[8:]),
		Source:   ams.Addr{NetID: ams.NetID(b[12:18]), Port: le.Uint16(b[18:])},
	}
	n := le.Uint32(b[20:])
	b = b[ServiceMessageLen:]
	if uint64(n)*4 > uint64(len(b)) {
		return ServiceMessage{}, malformed("%d tags in %d bytes", n, len(b))
	}
	if n > 0 {
		m.Tags = make([]ServiceTag, 0, n)
	}
	for i := range n {
		if len(b) < 4 {
			return ServiceMessage{}, malformed("tag %d has no header", i)
		}
		id, size := TagID(le.Uint16(b)), int(le.Uint16(b[2:]))
		if b = b[4:]; size > len(b) {
			return ServiceMessage{}, malformed("tag %d has %d of %d bytes", i, len(b), size)
		}
		m.Tags = append(m.Tags, ServiceTag{id, bytes.Clone(b[:size])})
		b = b[size:]
	}
	if len(b) > 0 {
		return ServiceMessage{}, malformed("%d bytes after the last tag", len(b))
	}
	return m, nil
}

// OSVersion is the version of the operating system in an answer to
// [ServiceIdentify].
type OSVersion struct {
	Major, Minor, Build uint32
	Platform            uint32 // 2 for Windows; ads-rs has seen 0 with TwinCAT/BSD, 1 with TC/RTOS and 3 with Windows CE
}

// ParseOSVersion decodes the numbers at the start of [TagOSVersion]. The text
// behind them has a different form on each platform.
func ParseOSVersion(b []byte) (OSVersion, error) {
	if len(b) < 20 {
		return OSVersion{}, malformed("system version of %d bytes, want 20 or more", len(b))
	}
	return OSVersion{le.Uint32(b[4:]), le.Uint32(b[8:]), le.Uint32(b[12:]), le.Uint32(b[16:])}, nil
}

// Index groups of the route table, on the system service (AMS port
// [PortSystemService]).
const (
	GroupAddRoute    uint32 = 801 // Write: a [RouteEntry]
	GroupRemoveRoute uint32 = 802 // Write: the name of the route, with a zero byte
	GroupListRoutes  uint32 = 803 // Read: the entry with the number in the index offset
)

// PortSystemService is the AMS port of the system service.
const PortSystemService uint16 = 10000

// RouteTransportTCP is the only [RouteEntry].Transport Beckhoff supports.
const RouteTransportTCP uint16 = 1

// RouteFlagTemporary marks a route that is gone after a restart of TwinCAT.
const RouteFlagTemporary uint32 = 1

const routeEntryLen = 44

// RouteEntry is an entry of the route table of a device.
type RouteEntry struct {
	Name      string
	NetID     ams.NetID
	Address   string // IP address or host name
	Transport uint16
	Flags     uint32
	Timeout   uint32 // the unit is not published; one device was seen to have 60000
}

// Append appends the encoded entry to b. Name and Address must be ASCII.
func (r RouteEntry) Append(b []byte) ([]byte, error) {
	address, err := serviceText(r.Address)
	if err != nil {
		return nil, fmt.Errorf("route address: %w", err)
	}
	name, err := serviceText(r.Name)
	if err != nil {
		return nil, fmt.Errorf("route name: %w", err)
	}
	na, err := size32(address)
	if err != nil {
		return nil, err
	}
	nn, err := size32(name)
	if err != nil {
		return nil, err
	}
	b = append(b, r.NetID[:]...)
	b = le.AppendUint16(b, r.Transport)
	b = le.AppendUint32(b, r.Flags)
	b = le.AppendUint32(b, r.Timeout)
	b = append(b, make([]byte, 16)...) // the largest fragment, and 3 reserved fields
	b = le.AppendUint32(b, na)
	b = le.AppendUint32(b, nn)
	b = le.AppendUint32(b, 0) // the length of more NetIDs
	return append(append(b, address...), name...), nil
}

// ParseRouteEntry decodes an entry. It ignores what follows the name: an entry
// can have more NetIDs there.
func ParseRouteEntry(b []byte) (RouteEntry, error) {
	if len(b) < routeEntryLen {
		return RouteEntry{}, malformed("route of %d bytes, want %d or more", len(b), routeEntryLen)
	}
	na, nn := uint64(le.Uint32(b[32:])), uint64(le.Uint32(b[36:]))
	text := b[routeEntryLen:]
	if na+nn > uint64(len(text)) {
		return RouteEntry{}, malformed("route with %d and %d bytes of text in %d", na, nn, len(text))
	}
	return RouteEntry{
		Name: untilZero(text[na : na+nn]), Address: untilZero(text[:na]), NetID: ams.NetID(b[:6]),
		Transport: le.Uint16(b[6:]), Flags: le.Uint32(b[8:]), Timeout: le.Uint32(b[12:]),
	}, nil
}

// AppendRouteName appends the data of a [GroupRemoveRoute] request to b.
func AppendRouteName(b []byte, name string) ([]byte, error) {
	t, err := serviceText(name)
	if err != nil {
		return nil, fmt.Errorf("route name: %w", err)
	}
	return append(b, t...), nil
}
