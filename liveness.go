// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"time"
)

const livePath = "/api/v1/updates/liveness"

var (
	versionFormat = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+([-+][0-9a-zA-Z.+_-]+)?$`)
	bootFormat    = regexp.MustCompile(`^[0-9a-f]{32}$`)
	excluded      = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
		netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	}
)

func publicIP(ip netip.Addr) bool {
	return ip.Is4() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedRange.Contains(ip) && !slices.ContainsFunc(excluded, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// Private devices often ship with a self-signed leaf. Permit these for this
// anonymous probe only. This checks availability, not ownership.
func privateVerifier(host string) func(tls.ConnectionState) error {
	return func(state tls.ConnectionState) error {
		leaf := state.PeerCertificates[0]
		if leaf.CheckSignature(leaf.SignatureAlgorithm, leaf.RawTBSCertificate, leaf.Signature) == nil {
			return nil
		}
		opts := x509.VerifyOptions{DNSName: host, Intermediates: x509.NewCertPool()}
		for _, c := range state.PeerCertificates[1:] {
			opts.Intermediates.AddCert(c)
		}
		_, err := leaf.Verify(opts)
		return err
	}
}

func liveness(ctx context.Context, authority, addr string, public bool) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+authority+livePath, nil)
	if err != nil {
		return "failed"
	}
	req.Header.Set("Cache-Control", "no-cache")
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if !public {
		cfg.InsecureSkipVerify = true // Only with the private-network verification callback.
		cfg.VerifyConnection = privateVerifier(req.URL.Hostname())
	}
	tr := &http.Transport{TLSClientConfig: cfg, DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 8192,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", addr)
		}}
	// RoundTrip never follows redirects, uses no cookie jar or proxy.
	res, err := tr.RoundTrip(req)
	if err != nil {
		return "failed"
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "failed"
	}
	var body struct {
		Version string `json:"version"`
		BootID  string `json:"bootId"`
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 1025))
	if err != nil || len(data) > 1024 || json.Unmarshal(data, &body) != nil || !versionFormat.MatchString(body.Version) || !bootFormat.MatchString(body.BootID) {
		return "failed"
	}
	return "online"
}

func (c *nameCache) probe(ctx context.Context, address string) string {
	u, err := url.Parse("https://" + address)
	if err != nil {
		return "blocked"
	}
	host := u.Hostname()
	public := false
	var ip netip.Addr
	if _, err = endpoint(address, "WAN"); err == nil {
		public = true
		ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip4", host+".")
		if err != nil || len(ips) == 0 {
			return "unresolved"
		}
		for _, a := range ips {
			if !publicIP(a.Unmap()) {
				return "blocked"
			}
		}
		ip = ips[0].Unmap()
	} else {
		ip, err = c.resolve(ctx, host)
		if err != nil {
			return "unresolved"
		}
		if !localIP(ip) && !(sharedRange.Contains(ip) && host == ip.String()) {
			return "blocked"
		}
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return liveness(ctx, address, net.JoinHostPort(ip.String(), port), public)
}

func checkDevice(d Device, last string, probe func(context.Context, string) string) string {
	addresses := []string{d.Address, d.VPN, d.Hostname, d.WAN}
	if !slices.Contains(addresses, last) {
		last = ""
	}
	seen := map[string]bool{"": true}
	for _, a := range append([]string{last}, addresses...) {
		if seen[a] {
			continue
		}
		seen[a] = true
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		status := probe(ctx, a)
		cancel()
		if status == "online" {
			return a
		}
	}
	return ""
}
