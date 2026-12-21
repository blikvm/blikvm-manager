// SPDX-License-Identifier: GPL-3.0-only
package main

import "testing"

func TestAccessModes(t *testing.T) {
	path := t.TempDir() + "/db"
	m, err := openManager(path)
	if err != nil {
		t.Fatal(err)
	}
	devices := []Device{
		{Name: "Alias", Address: "192.168.1.2", VPN: "100.64.0.3:8443", WAN: "https://KVM.example.org:443/", Hostname: "Node.local:444"},
		{Hostname: "aux.local:8443"},
		{VPN: "10.10.10.10"},
		{WAN: "example.org:8888"},
	}
	if err = m.save(Directory{Devices: devices}); err != nil {
		t.Fatal(err)
	}
	m.db.Close()
	m, err = openManager(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.db.Close()
	ds := m.dir.Devices
	if ds[0].WAN != "kvm.example.org" || ds[0].VPN != "100.64.0.3:8443" || ds[0].Hostname != "node.local:444" || ds[0].Name != "Alias" {
		t.Fatal(ds)
	}
	for i, want := range []string{"192.168.1.2", "aux.local:8443", "10.10.10.10", ""} {
		if ds[i].probeAddress() != want {
			t.Fatal(i)
		}
	}
	key := ds[2].preferenceKey()
	ds[2].Name = "New alias"
	if key != ds[2].preferenceKey() || len(key) != 32 {
		t.Fatal("unstable key")
	}
	m.dir.Devices = ds[3:]
	m.snapshot(true)
	if len(m.states) != 0 {
		t.Fatal("link-only entries scheduled")
	}
}
func TestInvalidAccessModes(t *testing.T) {
	for _, d := range []Device{{}, {WAN: "https://user@a.com"}, {WAN: "https://x.org/path"}, {WAN: "127.0.0.1"}, {WAN: "test.local"}, {WAN: "x.com:0"}, {WAN: "x.com:65536"}, {WAN: "javascript:alert(1)"}, {VPN: "100.128.1.2"}, {VPN: "8.8.8.8"}, {Hostname: "example.org"}, {Address: "100.64.0.1"}} {
		if validate([]Device{d}) == nil {
			t.Errorf("accepted %+v", d)
		}
	}
}
