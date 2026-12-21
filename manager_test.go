// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/libp2p/zeroconf/v2"
)

func TestEndpoint(t *testing.T) {
	for input, want := range map[string]string{"HTTPS://KVM.local:443/": "kvm.local", "192.168.1.3:8443": "192.168.1.3:8443", "10.1.0.2": "10.1.0.2"} {
		if got, err := canonical(input); err != nil || got != want {
			t.Fatalf("%q => %q, %v", input, got, err)
		}
	}
	for _, s := range []string{"", "https://example.com", "http://kvm.local", "https://foo@kvm.local", "127.0.0.1", "169.254.1.1", "::1", "kvm.local:0", "kvm.local:65536", "10.1.1.2/path", "10.1.1.2#x", "[10.1.1.2]@example.org", "1.2.3.4", "-bad.local"} {
		if _, err := canonical(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}
func TestDirectoryRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.sqlite")
	m, err := openManager(path)
	if err != nil {
		t.Fatal(err)
	}
	original := Directory{Devices: []Device{{Address: "KVM.local:443", Name: "Node", Group: "Test"}}}
	if err = m.save(original); err != nil {
		t.Fatal(err)
	}
	if m.save(original) == nil {
		t.Fatal("stale revision")
	}
	if m.save(Directory{Revision: 1, Devices: []Device{{Address: "kvm.local"}, {Address: "KVM.local:443"}}}) == nil {
		t.Fatal("accepted duplicate")
	}
	if m.save(Directory{Revision: 1, Devices: []Device{{Address: "kvm.local"}, {Address: "invalid"}}}) == nil {
		t.Fatal("invalid import")
	}
	m.db.Close()
	m, err = openManager(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.db.Close()
	if len(m.dir.Devices) != 1 || m.dir.Devices[0].Group != "Test" || m.dir.Revision != 1 || len(m.states) != 0 {
		t.Fatal(m.dir)
	}
	if err = m.save(Directory{Revision: 1, Devices: []Device{}}); err != nil {
		t.Fatal(err)
	}
}
func TestObservation(t *testing.T) {
	var s Observation
	now := time.Unix(123, 0)
	s.record("online", now)
	for _, want := range []string{"online", "online", "offline"} {
		now = now.Add(10 * time.Second)
		s.record("failed", now)
		if s.Status != want || s.LastSeen != 123 {
			t.Fatal(s)
		}
	}
	if s.next.Sub(now) != 30*time.Second {
		t.Fatal(s)
	}
	s.record("unresolved", now)
	if s.Status != "offline" || s.Failures != 4 || s.LastSeen != 123 {
		t.Fatal(s)
	}
	s.record("online", now)
	if s.Status != "online" || s.LastSeen != now.Unix() {
		t.Fatal(s)
	}
}
func TestDiscovery(t *testing.T) {
	e := &zeroconf.ServiceEntry{HostName: "node.local.", Port: 443, AddrIPv4: []net.IP{net.ParseIP("192.168.0.12")}, Text: []string{"model=V4", "name=Node"}}
	if _, ok := candidate(e); ok {
		t.Fatal("missing identity")
	}
	e.Instance = "0123456789abcdef"
	d, ok := candidate(e)
	if !ok || d.Name != "Node" || d.Model != "V4" || d.Hostname != "node.local" {
		t.Fatal(d)
	}
	e.Port = 22
	if _, ok := candidate(e); ok {
		t.Fatal("unexpected port")
	}
}
func TestRPC(t *testing.T) {
	m, err := openManager(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer m.db.Close()
	for input, code := range map[string]int{`{"action":"list"}`: 200, `{"action":"ui"}`: 200, `{"action":"refresh"}`: 200, `{"action":"delete"}`: 400, `{"action":"list","password":"no"}`: 400, `{"action":"save","directory":{"revision":0,"devices":[]}}`: 200, `{}{}`: 400} {
		w := httptest.NewRecorder()
		m.rpc(w, httptest.NewRequest("POST", "/rpc", strings.NewReader(input)))
		if w.Code != code || code == 200 && !json.Valid(w.Body.Bytes()) {
			t.Error(input, w.Code)
		}
	}
}
func TestNameCache(t *testing.T) {
	var c nameCache
	d := Device{Hostname: "node.local", Address: "192.168.1.10"}
	c.update([]Device{d})
	ip, err := c.resolve(t.Context(), d.Hostname)
	if err != nil || ip.String() != d.Address {
		t.Fatal(ip, err)
	}
	c.update([]Device{d, {Hostname: d.Hostname, Address: "192.168.1.11"}})
	if _, err := c.resolve(t.Context(), d.Hostname); err == nil {
		t.Fatal("ambiguous name")
	}
	if c.probe(t.Context(), "127.0.0.1") != "blocked" {
		t.Fatal("non-LAN probe")
	}
}

func TestReachabilityWithoutHTTP(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("probe must not send HTTP") }))
	addr := srv.Listener.Addr().String()
	defer srv.Close()
	if got := tlsReachability(t.Context(), "test.local", addr); got != "online" {
		t.Fatal(got)
	}
	srv.Close()
	if got := tlsReachability(t.Context(), "test.local", addr); got != "failed" {
		t.Fatal(got)
	}
	var s Observation
	s.record("failed", time.Now())
	if s.Status != "offline" || s.LastSeen != 0 {
		t.Fatal(s)
	}
}
