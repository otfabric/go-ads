// SPDX-License-Identifier: MIT

package adscodec

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/ams"
)

// Datagrams of the PLC4X project (commit bc5a009,
// protocols/ads/src/test/resources/protocols/ads/AdsDiscoverySerializerTest.xml),
// recorded from TwinCAT 3.1.4024.
var (
	identifyAnswer = "03661471 00000000 01000080 c0a817140101 1027 04000000" +
		"0500 0700 424b5f49504300" +
		"0400 1401 14010000 06000000 01000000 b11d0000 02000000 530065007200760069006300650020005000610063006b0020003100" + strings.Repeat("00", 276-20-28) +
		"0300 0400 0301b80f" +
		"1200 4100 3365383565393165353864346663613166643663636133323332336338613561326665306334323132343532343833303662373638353034323665353532623100"
	addRouteRequest = "03661471 00000000 06000000 0a0a0a0a0101 1027 05000000" +
		"0c00 0c00 31302e31302e31302e313000 0700 0600 0a0a0a0a0101 0d00 0900 757365726e616d6500 0200 0900 70617373776f726400 0500 0c00 31302e31302e31302e313000"
	addRouteAnswer = "03661471 00000000 06000080 c0a802dd0101 1027 01000000 0100 0400 04070000"
)

func TestServiceMessage(t *testing.T) {
	for name, s := range map[string]string{"identify": identifyAnswer, "add route": addRouteRequest, "status": addRouteAnswer} {
		b := unhex(t, s)
		m, err := ParseServiceMessage(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if again, err := m.Append(nil); err != nil || !bytes.Equal(again, b) {
			t.Errorf("%s: %x, %v", name, again, err)
		}
	}
	m, _ := ParseServiceMessage(unhex(t, identifyAnswer))
	if m.Service != ServiceIdentify|ServiceAnswer || m.Source.String() != "192.168.23.20.1.1:10000" || len(m.Tags) != 4 {
		t.Errorf("%+v", m)
	}
	host, _ := m.Tag(TagHost)
	system, _ := m.Tag(TagOSVersion)
	if host.Text() != "BK_IPC" {
		t.Error(host.Text())
	}
	if v, err := ParseOSVersion(system.Data); err != nil || v != (OSVersion{6, 1, 7601, 2}) {
		t.Error(v, err)
	}
	if _, ok := m.Tag(TagStatus); ok {
		t.Error("a status that is not there")
	}
	m, _ = ParseServiceMessage(unhex(t, addRouteRequest))
	for id, want := range map[TagID]string{TagRouteName: "10.10.10.10", TagUserName: "username", TagPassword: "password", TagHost: "10.10.10.10"} {
		got, _ := m.Tag(id)
		if again, err := TextTag(id, want); err != nil || got.Text() != want || !reflect.DeepEqual(again, got) {
			t.Error(id, got, again, err)
		}
	}
}

func TestServiceMessageMalformed(t *testing.T) {
	head := "03661471 00000000 01000000 000000000000 0000 "
	for name, s := range map[string]string{
		"empty": "", "short": head, "magic": "03661472" + strings.Repeat("00", 20), "absurd count": head + "ffffffff",
		"no tag": head + "01000000", "half a tag": head + "01000000 0100", "tag too long": head + "01000000 0100 0500 00000000",
		"second header missing": head + "02000000 0100 0400 00000000", "trailing": head + "00000000 00",
	} {
		if m, err := ParseServiceMessage(unhex(t, s)); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %+v, %v", name, m, err)
		}
	}
	if _, err := (ServiceMessage{Tags: []ServiceTag{{Data: make([]byte, 1<<16)}}}).Append(nil); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
	if _, err := ParseOSVersion(make([]byte, 19)); !errors.Is(err, ErrMalformed) {
		t.Error(err)
	}
	for _, s := range []string{"secret\x00", "secr\u00e9t"} {
		if _, err := TextTag(TagPassword, s); !errors.Is(err, ErrValue) || strings.Contains(err.Error(), "secr") {
			t.Error(err)
		}
	}
}

func TestRouteEntry(t *testing.T) {
	// From the tests of janwillner/TwincatMCP (commit a720889), which read it
	// from the system service of TwinCAT 3.1.4026.
	b := unhex(t, "0affff010101 0100 01000000 60ea0000 00000000 000000000000000000000000 0d000000 0e000000 00000000"+
		"31302e3235352e3235352e3100 4d43505f50524f42455f544d5000")
	want := RouteEntry{Name: "MCP_PROBE_TMP", NetID: ams.NetID{10, 255, 255, 1, 1, 1}, Address: "10.255.255.1",
		Transport: RouteTransportTCP, Flags: RouteFlagTemporary, Timeout: 60000}
	r, err := ParseRouteEntry(b)
	if err != nil || r != want {
		t.Errorf("%+v, %v", r, err)
	}
	if again, err := r.Append(nil); err != nil || !bytes.Equal(again, b) {
		t.Errorf("%x, %v", again, err)
	}
	if r, err := ParseRouteEntry(append(bytes.Clone(b), 1, 2, 3, 4, 5, 6)); err != nil || r != want {
		t.Errorf("with more NetIDs: %+v, %v", r, err)
	}
	if n, err := AppendRouteName(nil, want.Name); err != nil || !bytes.Equal(n, b[len(b)-14:]) {
		t.Errorf("%x, %v", n, err)
	}
	for _, r := range []RouteEntry{{Name: "\u00e9"}, {Address: "\x00"}} {
		if _, err := r.Append(nil); !errors.Is(err, ErrValue) {
			t.Error(err)
		}
	}
	if _, err := AppendRouteName(nil, "a\x00b"); !errors.Is(err, ErrValue) {
		t.Error(err)
	}
	absurd := bytes.Clone(b)
	copy(absurd[32:], "\xff\xff\xff\xff\xff\xff\xff\xff")
	for _, b := range [][]byte{nil, b[:43], b[:len(b)-1], absurd} {
		if r, err := ParseRouteEntry(b); !errors.Is(err, ErrMalformed) {
			t.Errorf("%x: %+v, %v", b, r, err)
		}
	}
}

func FuzzParseService(f *testing.F) {
	for _, s := range []string{identifyAnswer, addRouteRequest, addRouteAnswer} {
		f.Add(unhex(f, s))
	}
	r, _ := RouteEntry{Name: "a", Address: "b"}.Append(nil)
	f.Add(r)
	f.Fuzz(func(t *testing.T, b []byte) {
		if m, err := ParseServiceMessage(b); err == nil {
			if again, err := m.Append(nil); err != nil || !bytes.Equal(again, b) {
				t.Errorf("%x became %x, %v", b, again, err)
			}
			for _, tag := range m.Tags {
				_ = tag.Text()
				_, _ = ParseOSVersion(tag.Data)
			}
		} else if !errors.Is(err, ErrMalformed) {
			t.Error(err)
		}
		if r, err := ParseRouteEntry(b); err == nil {
			if again, err := r.Append(nil); err == nil {
				if r2, err := ParseRouteEntry(again); err != nil || r2 != r {
					t.Errorf("%+v became %+v, %v", r, r2, err)
				}
			}
		} else if !errors.Is(err, ErrMalformed) {
			t.Error(err)
		}
	})
}
