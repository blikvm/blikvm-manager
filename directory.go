// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

const limit = 100

type Device struct {
	Name        string `json:"name"`
	Address     string `json:"address"`
	VPN         string `json:"vpn,omitempty"`
	WAN         string `json:"wan,omitempty"`
	Model       string `json:"model,omitempty"`
	Group       string `json:"group,omitempty"`
	Note        string `json:"note,omitempty"`
	DiscoveryID string `json:"discoveryId,omitempty"`
	Hostname    string `json:"hostname,omitempty"`
}
type Directory struct {
	Revision int64    `json:"revision"`
	Devices  []Device `json:"devices"`
}
type Observation struct {
	Status      string `json:"status"`
	LastSeen    int64  `json:"lastSeen,omitempty"`
	Failures    int    `json:"failures"`
	next        time.Time
	lastAddress string
	checking    bool
}
type Manager struct {
	mu     sync.Mutex
	db     *sql.DB
	dir    Directory
	states map[string]*Observation
	slots  chan struct{}
	scan   chan struct{}
	names  nameCache
}

var label = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
var identity = regexp.MustCompile("^[a-f0-9]{16}$")

func localIP(ip netip.Addr) bool { return ip.IsPrivate() && ip.Is4() && ip.As4()[3] != 255 }

var sharedRange = netip.MustParsePrefix("100.64.0.0/10")

func vpnIP(ip netip.Addr) bool { return localIP(ip) || sharedRange.Contains(ip) }
func validDNS(name string) bool {
	if len(name) > 253 || !strings.HasSuffix(name, ".local") {
		return false
	}
	for _, s := range strings.Split(name, ".") {
		if !label.MatchString(s) {
			return false
		}
	}
	return true
}
func canonical(raw string) (string, error) {
	return endpoint(raw, "LAN")
}
func endpoint(raw, kind string) (string, error) {
	invalid := errors.New("Invalid " + kind + " HTTPS address or port")
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimPrefix(s, "https://")
	if strings.ContainsAny(s, "[]?#@%\\") {
		return "", invalid
	}
	u, err := url.Parse("https://" + s)
	if err != nil || (u.Path != "" && u.Path != "/") || u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return "", invalid
	}
	host := u.Hostname()
	ip, err := netip.ParseAddr(host)
	valid := false
	switch kind {
	case "LAN":
		valid = localIP(ip) || validDNS(host)
	case "mDNS":
		valid = validDNS(host)
	case "VPN":
		valid = vpnIP(ip)
	case "WAN":
		parts := strings.Split(host, ".")
		last := parts[len(parts)-1]
		valid = len(host) <= 253 && len(parts) > 1 && last != "local" && last != "localhost" && len(last) >= 2 && strings.Trim(last, "abcdefghijklmnopqrstuvwxyz") == ""
		for _, part := range parts {
			valid = valid && label.MatchString(part)
		}
	}
	if !valid {
		return "", invalid
	}
	if u.Port() != "" {
		n, err := strconv.Atoi(u.Port())
		if err != nil || n < 1 || n > 65535 {
			return "", invalid
		}
		if n != 443 {
			return net.JoinHostPort(host, strconv.Itoa(n)), nil
		}
	}
	return host, nil
}
func (d Device) probeAddress() string {
	if d.Address != "" {
		return d.Address
	}
	if d.Hostname != "" {
		return d.Hostname
	}
	if d.VPN != "" {
		return d.VPN
	}
	return d.WAN
}

// Browser preferences only need an opaque identifier, independent of the alias.
func (d Device) preferenceKey() string {
	id := d.DiscoveryID
	if id == "" {
		id = d.probeAddress()
	}

	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:16])
}
func validate(devices []Device) error {
	if devices == nil || len(devices) > limit {
		return errors.New("Invalid directory or more than 100 entries")
	}
	seen := map[string]bool{}
	for i := range devices {
		d := &devices[i]
		for _, field := range []struct {
			kind  string
			value *string
		}{{"LAN", &d.Address}, {"mDNS", &d.Hostname}, {"VPN", &d.VPN}, {"WAN", &d.WAN}} {
			if strings.TrimSpace(*field.value) == "" {
				*field.value = ""
				continue
			}
			v, err := endpoint(*field.value, field.kind)
			if err != nil {
				return err
			}
			*field.value = v
		}
		addr := d.probeAddress()

		if addr == "" {
			return errors.New("Provide at least one address")
		}
		d.Name = strings.TrimSpace(d.Name)
		if d.Name == "" {
			d.Name = addr
		}
		if len(d.Name) > 128 || len(d.Model) > 64 || len(d.Note) > 512 || len(d.Group) > 128 ||
			strings.IndexFunc(d.Name+d.Model+d.Note+d.Group, unicode.IsControl) >= 0 ||
			d.DiscoveryID != "" && !identity.MatchString(d.DiscoveryID) {
			return errors.New("Invalid device details")
		}
		if seen[addr] || d.DiscoveryID != "" && seen[d.DiscoveryID] {
			return errors.New("Duplicate address or discovery ID")
		}
		seen[addr] = true
		seen[d.DiscoveryID] = true
	}
	return nil
}
func openManager(path string) (*Manager, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	m := &Manager{db: db, states: make(map[string]*Observation), slots: make(chan struct{}, 5), scan: make(chan struct{}, 1)}
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS directory (id INTEGER PRIMARY KEY CHECK(id=1), revision INTEGER NOT NULL, devices TEXT NOT NULL);
 INSERT OR IGNORE INTO directory VALUES(1,0,'[]')`)
	var raw string
	if err == nil {
		err = db.QueryRow("SELECT revision,devices FROM directory WHERE id=1").Scan(&m.dir.Revision, &raw)
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &m.dir.Devices)
	}
	if err == nil {
		err = validate(m.dir.Devices)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return m, nil
}
func (m *Manager) save(d Directory) error {
	if err := validate(d.Devices); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if d.Revision != m.dir.Revision {
		return errors.New("Directory changed. Reload before saving")
	}
	raw, err := json.Marshal(d.Devices)
	if err != nil {
		return err
	}
	res, err := m.db.Exec("UPDATE directory SET devices=?,revision=revision+1 WHERE id=1 AND revision=?", string(raw), d.Revision)
	if err != nil {
		return errors.New("Could not save directory")
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errors.New("Stale revision")
	}
	d.Revision++
	m.dir = d
	keep := make(map[string]*Observation)
	for _, dev := range d.Devices {
		if s := m.states[dev.probeAddress()]; s != nil {
			keep[dev.probeAddress()] = s
		}
	}
	m.states = keep
	return nil
}
