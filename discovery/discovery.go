// SPDX-License-Identifier: MIT

package discovery

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
)

// DefaultPort is the UDP port of the system service.
const DefaultPort = "48899"

// Errors of this package; test for them with errors.Is.
var (
	// ErrPasswordInClear reports an [AddRoute] without
	// [InsecureSendPasswordInClear].
	ErrPasswordInClear = errors.New("ads: a route request sends the password in clear")
	// ErrNotSent reports that nothing was sent.
	ErrNotSent = errors.New("ads: request not sent")
	// ErrOutcomeUnknown reports a request that was sent and got no valid
	// answer: the device may have carried it out.
	ErrOutcomeUnknown = errors.New("ads: outcome unknown")
	// ErrTimeout reports that no answer came in time. It comes with
	// context.DeadlineExceeded.
	ErrTimeout = errors.New("ads: timeout")
	// ErrInvalidAnswer reports an answer that cannot be decoded.
	ErrInvalidAnswer = errors.New("ads: invalid answer")
	// ErrLimit reports more devices than [WithMaxDevices] allows.
	ErrLimit = errors.New("ads: limit reached")
	// ErrClosed reports use of a [Responder] after Close.
	ErrClosed = errors.New("ads: responder closed")
)

type config struct {
	timeout time.Duration
	local   netip.Addr
	devices int
	inClear bool
}

// Option configures [Identify], [Search] and [AddRoute].
type Option func(*config)

// WithTimeout sets how long to wait for answers, when the context has no
// earlier deadline; 3 s by default. A [Search] always waits that long.
func WithTimeout(d time.Duration) Option { return func(c *config) { c.timeout = d } }

// WithLocalAddress sets the IPv4 address to send from, on a machine that has
// several.
func WithLocalAddress(a netip.Addr) Option { return func(c *config) { c.local = a } }

// WithMaxDevices sets how many devices a [Search] collects before it ends with
// [ErrLimit]; 1024 by default.
func WithMaxDevices(n int) Option { return func(c *config) { c.devices = n } }

// InsecureSendPasswordInClear lets [AddRoute] send the user name and password.
// They are not encrypted: everyone on the path to the device can read them.
func InsecureSendPasswordInClear() Option { return func(c *config) { c.inClear = true } }

func configure(opts []Option) (config, error) {
	c := config{timeout: 3 * time.Second, devices: 1024, local: netip.IPv4Unspecified()}
	for _, o := range opts {
		o(&c)
	}
	c.local = c.local.Unmap()
	if c.timeout <= 0 || c.devices <= 0 || !c.local.Is4() {
		return c, fmt.Errorf("%w: a timeout or limit is not positive, or the local address is not IPv4", ErrNotSent)
	}
	return c, nil
}

// Device is what a device says about itself.
type Device struct {
	Remote      netip.AddrPort // where the answer came from
	Addr        ams.Addr       // the NetID, and the AMS port of the system service
	Name        string         // of the computer
	Version     Version        // of TwinCAT; zero when the answer has none
	OS          adscodec.OSVersion
	Fingerprint string                // as the device sends it
	Tags        []adscodec.ServiceTag // the whole answer
}

// Version is a TwinCAT version, such as 3.1.4024.
type Version struct {
	Major, Minor uint8
	Build        uint16
}

// String returns the version with dots.
func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Build) }

func device(from netip.AddrPort, m adscodec.ServiceMessage) (Device, error) {
	d := Device{Remote: from, Addr: m.Source, Tags: m.Tags}
	if m.Source.NetID == (ams.NetID{}) {
		return d, errors.New("the answer has no NetID")
	}
	if t, ok := m.Tag(adscodec.TagHost); ok {
		d.Name = t.Text()
	}
	if t, ok := m.Tag(adscodec.TagFingerprint); ok {
		d.Fingerprint = t.Text()
	}
	if t, ok := m.Tag(adscodec.TagVersion); ok {
		if len(t.Data) < 4 {
			return d, fmt.Errorf("version of %d bytes", len(t.Data))
		}
		d.Version = Version{t.Data[0], t.Data[1], binary.LittleEndian.Uint16(t.Data[2:])}
	}
	if t, ok := m.Tag(adscodec.TagOSVersion); ok {
		var err error
		if d.OS, err = adscodec.ParseOSVersion(t.Data); err != nil {
			return d, err
		}
	}
	return d, nil
}

// Identify asks the device at address, a host with an optional UDP port, who
// it is. It needs no route.
func Identify(ctx context.Context, address string, opts ...Option) (Device, error) {
	fail := func(err error) (Device, error) { return Device{}, fmt.Errorf("identify %s: %w", address, err) }
	c, err := configure(opts)
	if err != nil {
		return fail(err)
	}
	to, err := resolve(ctx, address)
	if err != nil {
		return fail(err)
	}
	m, err := c.exchange(ctx, to, adscodec.ServiceMessage{Service: adscodec.ServiceIdentify})
	if err != nil {
		return fail(err)
	}
	d, err := device(to, m)
	if err != nil {
		return fail(invalid(err))
	}
	return d, nil
}

// Search asks every address, usually broadcast addresses of [Broadcasts], and
// returns the devices that answer until the timeout or the deadline of ctx. A
// device with several addresses can be there more than once. Datagrams that
// are not valid answers are ignored.
//
// When ctx is cancelled or the limit is reached, it returns the devices found
// so far with an error.
func Search(ctx context.Context, addresses []string, opts ...Option) ([]Device, error) {
	fail := func(err error) error { return fmt.Errorf("search devices: %w", err) }
	c, err := configure(opts)
	if err != nil {
		return nil, fail(err)
	}
	if len(addresses) == 0 {
		return nil, fail(fmt.Errorf("%w: no addresses", ErrNotSent))
	}
	to := make([]netip.AddrPort, len(addresses))
	for i, a := range addresses {
		if to[i], err = resolve(ctx, a); err != nil {
			return nil, fail(err)
		}
	}
	id, data, err := encode(adscodec.ServiceMessage{Service: adscodec.ServiceIdentify})
	if err != nil {
		return nil, fail(err)
	}
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(c.local, 0)))
	if err != nil {
		return nil, fail(fmt.Errorf("%w: %w", ErrNotSent, err))
	}
	defer func() { _ = conn.Close() }()
	defer c.limit(ctx, conn)()
	sent := 0
	var failed error
	for _, a := range to {
		if _, err := conn.WriteToUDPAddrPort(data, a); err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		sent++
	}
	if sent == 0 {
		return nil, fail(fmt.Errorf("%w: %w", ErrNotSent, failed))
	}
	type key struct {
		id   ams.NetID
		from netip.Addr
	}
	seen, buf := map[key]bool{}, make([]byte, maxDatagram)
	var found []Device
	for {
		n, from, err := conn.ReadFromUDPAddrPort(buf)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return found, fail(ctx.Err())
			}
			if failed != nil { // some addresses were not asked
				return found, fail(failed)
			}
			return found, nil
		}
		if err != nil {
			// Windows reports here that an address has no such port. The pause
			// keeps an error that stays from using up a CPU.
			time.Sleep(time.Millisecond)
			continue
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		m, ok, err := answer(buf[:n], id, adscodec.ServiceIdentify)
		if !ok || err != nil {
			continue
		}
		d, err := device(from, m)
		if err != nil || seen[key{d.Addr.NetID, from.Addr()}] {
			continue
		}
		if len(found) == c.devices {
			return found, fail(fmt.Errorf("%w: more than %d devices", ErrLimit, c.devices))
		}
		seen[key{d.Addr.NetID, from.Addr()}] = true
		found = append(found, d)
	}
}

// Broadcasts returns the broadcast address of every IPv4 network this machine
// is connected to, loopback and point-to-point links excepted.
func Broadcasts() ([]string, error) {
	nets, err := networks()
	if err != nil {
		return nil, err
	}
	var list []string
	for _, p := range nets {
		if b, ok := broadcast(p); ok && !p.Addr().IsLoopback() {
			list = append(list, b.String())
		}
	}
	return list, nil
}

func networks() ([]netip.Prefix, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var nets []netip.Prefix
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() {
				nets = append(nets, p)
			}
		}
	}
	return nets, nil
}

// broadcast returns the last address of a network that has one to spare.
func broadcast(p netip.Prefix) (netip.Addr, bool) {
	if !p.Addr().Is4() || p.Bits() > 30 {
		return netip.Addr{}, false
	}
	a := p.Addr().As4()
	n := binary.BigEndian.Uint32(a[:]) | uint32(1<<(32-p.Bits())-1)
	return netip.AddrFrom4([4]byte(binary.BigEndian.AppendUint32(nil, n))), true
}

// maxDatagram is more than UDP over IPv4 can carry.
const maxDatagram = 1 << 16

func invalid(err error) error {
	return fmt.Errorf("%w: %w: %w", ErrOutcomeUnknown, ErrInvalidAnswer, err)
}

func resolve(ctx context.Context, address string) (netip.AddrPort, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		host, port = address, DefaultPort
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return netip.AddrPort{}, fmt.Errorf("%w: %q is not a UDP port", ErrNotSent, port)
	}
	if host == "" {
		return netip.AddrPort{}, fmt.Errorf("%w: no host", ErrNotSent)
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
	if err != nil {
		return netip.AddrPort{}, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	return netip.AddrPortFrom(ips[0].Unmap(), uint16(n)), nil
}

// encode gives the request a random invoke ID, so that nobody can answer it
// who has not seen it.
func encode(m adscodec.ServiceMessage) (uint32, []byte, error) {
	var b [4]byte
	_, _ = rand.Read(b[:]) // never fails
	m.InvokeID = binary.LittleEndian.Uint32(b[:])
	m.Source.Port = adscodec.PortSystemService
	data, err := m.Append(nil)
	if err == nil && len(data) > maxRequest {
		err = fmt.Errorf("%w: request of %d bytes", adscodec.ErrValue, len(data))
	}
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	return m.InvokeID, data, nil
}

// maxRequest fits one Ethernet frame.
const maxRequest = 1400

// answer decodes b. It returns false for a datagram that does not answer the
// request.
func answer(b []byte, id, service uint32) (adscodec.ServiceMessage, bool, error) {
	if len(b) < 12 || binary.LittleEndian.Uint32(b[4:]) != id || binary.LittleEndian.Uint32(b[8:]) != service|adscodec.ServiceAnswer {
		return adscodec.ServiceMessage{}, false, nil
	}
	if service == adscodec.ServiceAddRoute && len(b) > 20 && bytes.Equal(b[20:], refusal) {
		return adscodec.ServiceMessage{}, true, fmt.Errorf("%w: devices were seen to answer a wrong password like this", adscodec.ErrMalformed)
	}
	m, err := adscodec.ParseServiceMessage(b)
	return m, true, err
}

// refusal is what follows the source address in the answer of a device to a
// wrong password, as pyads and a recording of PLC4X have it. The status tag in
// it claims 1024 bytes and has 4. It stays an invalid answer (ADR 0004), but
// the error says what it probably means.
var refusal = []byte{1, 0, 0, 0, 1, 0, 0, 4, 7, 0, 0, 0}

// limit ends reads of conn at the timeout or the end of ctx. The function it
// returns must be called before conn is closed.
func (c config) limit(ctx context.Context, conn net.Conn) func() {
	deadline := time.Now().Add(c.timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetReadDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.SetReadDeadline(time.Unix(1, 0)) })
	return func() { stop() }
}

// exchange sends one request and waits for its answer. The socket is
// connected, so datagrams from other addresses do not arrive.
func (c config) exchange(ctx context.Context, to netip.AddrPort, m adscodec.ServiceMessage) (adscodec.ServiceMessage, error) {
	none := adscodec.ServiceMessage{}
	id, data, err := encode(m)
	if err != nil {
		return none, err
	}
	if err := ctx.Err(); err != nil {
		return none, fmt.Errorf("%w: %w", ErrNotSent, contextError(err))
	}
	conn, err := net.DialUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(c.local, 0)), net.UDPAddrFromAddrPort(to))
	if err != nil {
		return none, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	defer func() { _ = conn.Close() }()
	defer c.limit(ctx, conn)()
	if _, err := conn.Write(data); err != nil {
		return none, fmt.Errorf("%w: %w", ErrNotSent, err)
	}
	buf := make([]byte, maxDatagram)
	for {
		n, err := conn.Read(buf)
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				if err = ctx.Err(); err == nil {
					err = context.DeadlineExceeded
				}
				err = contextError(err)
			}
			return none, fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
		}
		if m, ok, err := answer(buf[:n], id, m.Service); ok {
			if err != nil {
				return none, invalid(err)
			}
			return m, nil
		}
	}
}

func contextError(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", ErrTimeout, err)
	}
	return err
}
