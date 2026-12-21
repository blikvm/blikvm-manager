// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/zeroconf/v2"
)

func candidate(e *zeroconf.ServiceEntry) (Device, bool) {
	if e == nil || e.Port != 443 || !identity.MatchString(e.Instance) {
		return Device{}, false
	}
	host := strings.ToLower(strings.TrimSuffix(e.HostName, "."))
	if !validDNS(host) {
		return Device{}, false
	}
	for _, ip := range e.AddrIPv4 {
		addr, ok := netip.AddrFromSlice(ip)
		if !ok || !localIP(addr.Unmap()) {
			continue
		}
		d := Device{Name: host, Address: addr.Unmap().String(), Hostname: host, DiscoveryID: e.Instance}
		for _, txt := range e.Text {
			k, v, _ := strings.Cut(txt, "=")
			switch k {
			case "name":
				d.Name = v
			case "model":
				d.Model = v
			}
		}
		return d, validate([]Device{d}) == nil
	}
	return Device{}, false
}
func discover(parent context.Context) ([]Device, error) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Second)
	defer cancel()
	entries := make(chan *zeroconf.ServiceEntry)
	done := make(chan error, 1)
	go func() {
		done <- zeroconf.Browse(ctx, "_blikvm._tcp", "local", entries, zeroconf.SelectIPTraffic(zeroconf.IPv4))
	}()
	devices := []Device{}
	seen := map[string]bool{}
	for {
		select {
		case err := <-done:
			if err != nil && ctx.Err() == nil {
				return nil, errors.New("Discovery unavailable")
			}
			return devices, nil
		case e, open := <-entries:
			if !open {
				entries = nil
				continue
			}
			if d, ok := candidate(e); ok && !seen[d.Address] && len(devices) < limit {
				seen[d.Address] = true
				devices = append(devices, d)
			}
		}
	}
}

// Keep .local names on the LAN and share a single browse among concurrent checks.
type nameCache struct {
	mu      sync.Mutex
	expires time.Time
	byName  map[string]string
}

func (c *nameCache) update(devices []Device) {
	c.byName = make(map[string]string)
	for _, d := range devices {
		if prev, exists := c.byName[d.Hostname]; exists && prev != d.Address {
			c.byName[d.Hostname] = ""
		} else {
			c.byName[d.Hostname] = d.Address
		}
	}
	c.expires = time.Now().Add(12 * time.Second)
}
func (c *nameCache) resolve(ctx context.Context, host string) (netip.Addr, error) {
	if !validDNS(host) {
		return netip.ParseAddr(host)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().After(c.expires) {
		browse, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		devices, err := discover(browse)
		if err != nil {
			return netip.Addr{}, err
		}
		c.update(devices)
	}
	return netip.ParseAddr(c.byName[host])
}

// Resolve once and dial only the checked address. No proxy, credentials or redirects.
func (c *nameCache) probe(ctx context.Context, address string) string {
	u, err := url.Parse("https://" + address)
	if err != nil {
		return "unknown"
	}
	ip, err := c.resolve(ctx, u.Hostname())
	if err != nil {
		return "unresolved"
	}

	if !localIP(ip) {
		return "blocked"
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	tr := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 8192,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", net.JoinHostPort(ip.String(), port))
		}}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, "GET", u.String()+"/healthz", nil)
	if err != nil {
		return "unknown"
	}
	resp, err := tr.RoundTrip(req)
	if err != nil {
		var cert *tls.CertificateVerificationError
		if errors.As(err, &cert) {
			return "untrusted"
		}
		return "failed"
	}
	defer resp.Body.Close()
	var h struct {
		OK     bool   `json:"ok"`
		Uptime *int64 `json:"uptimeSec"`
	}
	if resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 32768)).Decode(&h) == nil && h.OK && h.Uptime != nil {
		return "online"
	}
	return "reachable"
}
func (s *Observation) record(result string, now time.Time) {
	s.next = now.Add(10 * time.Second)
	s.checking = false
	if result == "failed" {
		s.Failures++
		s.Status = "retry"
		if s.Failures >= 3 {
			s.Status = "unreachable"
			s.next = now.Add(30 * time.Second)
		}
		return
	}
	s.Status = result
	s.Failures = 0
	if result == "online" {
		s.LastSeen = now.Unix()
	}
}

// A visible page supplies demand. Never enqueue a backlog of checks.
func (m *Manager) snapshot(refresh bool) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	states := map[string]Observation{}
	now := time.Now()
	due := []string{}
	for _, d := range m.dir.Devices {
		key := d.Address
		s := m.states[key]
		if s == nil {
			s = &Observation{Status: "unknown"}
			m.states[key] = s
		}
		if !s.checking {
			if refresh && now.Before(s.next) {
				s.next = now
			}
			if !now.Before(s.next) {
				due = append(due, key)
			}
		}
		states[key] = *s
	}
	sort.SliceStable(due, func(i, j int) bool { return m.states[due[i]].next.Before(m.states[due[j]].next) })
	for _, key := range due {
		s := m.states[key]
		select {
		case m.slots <- struct{}{}:
			s.checking = true
			go func() {
				defer func() { <-m.slots }()
				ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer cancel()
				result := m.names.probe(ctx, key)
				m.mu.Lock()
				defer m.mu.Unlock()
				s.record(result, time.Now())
			}()
		default:
			return map[string]any{"directory": m.dir, "states": states}
		}
	}
	return map[string]any{"directory": m.dir, "states": states}
}
