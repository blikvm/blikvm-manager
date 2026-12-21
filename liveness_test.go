// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLiveness(t *testing.T) {
	const valid = `{"version":"3.1.4-dev.2026122104","bootId":"0123456789abcdef0123456789abcdef"}`
	for _, tc := range []struct {
		code       int
		body, want string
	}{
		{200, valid, "online"}, {200, "<html>login</html>", "failed"}, {302, valid, "failed"}, {401, valid, "failed"}, {500, valid, "failed"},
		{200, valid + strings.Repeat(" ", 1025), "failed"}, {200, valid + "{}", "failed"}, {200, strings.Replace(valid, "bootId", "id", 1), "failed"}, {200, strings.Replace(valid, "3.1.4", "bad", 1), "failed"},
	} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" || r.URL.RequestURI() != livePath || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
				t.Error("unexpected request")
			}
			w.Header().Set("Location", "/login")
			w.WriteHeader(tc.code)
			w.Write([]byte(tc.body))
		}))
		addr := srv.Listener.Addr().String()
		if got := liveness(t.Context(), "test.local", addr, false); got != tc.want {
			t.Errorf("code %d got %s want %s", tc.code, got, tc.want)
		}
		if tc.want == "online" && liveness(t.Context(), "test.example.org", addr, true) == "online" {
			t.Error("accepted untrusted public cert")
		}
		srv.Close()
	}
}
func TestPublicIP(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.0.0.12", "169.254.169.254", "0.0.0.1", "100.64.0.1", "192.0.2.12", "::1", "224.0.0.1", "198.18.1.1", "240.0.0.1"} {
		if publicIP(netip.MustParseAddr(s)) {
			t.Error(s)
		}
	}
	if !publicIP(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("public route")
	}
}
func TestFallback(t *testing.T) {
	d := Device{Address: "192.168.1.2", Hostname: "kvm.local", VPN: "100.64.0.1", WAN: "kvm.example.org"}
	var calls []string
	probe := func(ctx context.Context, a string) string {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 2*time.Second {
			t.Fatal("no timeout")
		}
		calls = append(calls, a)
		if a == d.WAN {
			return "online"
		}
		return "failed"
	}
	if checkDevice(d, "", probe) != d.WAN || !slices.Equal(calls, []string{d.Address, d.VPN, d.Hostname, d.WAN}) {
		t.Fatal(calls)
	}
	calls = nil
	if checkDevice(d, d.WAN, probe) != d.WAN || len(calls) != 1 {
		t.Fatal(calls)
	}
	calls = nil
	d.WAN = ""
	if checkDevice(d, "old.example.org", probe) != "" || len(calls) != 3 {
		t.Fatal(calls)
	}
}
