// Package traffic records who visits the hosts of this box.
//
// Caddy writes one line per request to a short buffer (traffic.log, see
// voodu-caddy). The Collector tails it, turns each line into a Record and
// appends it to NDJSON files under paths.TrafficDir:
//
//	recent/2026-12-26T15.ndjson        the last hours, WITH the address
//	requests/2026-12-25T15.ndjson.gz   the last days, WITHOUT it
//	salts/2026-12-26                   the day's secret for visitor hashes
//	geo/country-2026-12.mmdb           the country database, shared with Caddy
//
// The console pulls the records with Dump and answers every question from
// its own database, as it does with metrics and activity. The files here
// exist for a second read.
//
// An address is personal data, so its lifetime is a property of the files:
// the hour's file is rewritten without addresses when it expires, and no
// other file ever has one.
package traffic

import (
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"slices"
	"time"
)

// DefaultCaddyLog is the host side of the log that voodu-caddy writes.
const DefaultCaddyLog = "/opt/voodu/caddy/logs/traffic.log"

// Record is one request, and one NDJSON line.
type Record struct {
	// ID is the same for the same log line, so a second read replaces the
	// first one instead of counting twice.
	ID string    `json:"id"`
	Ts time.Time `json:"ts"`

	// Host is "other" when no ingress has it. Scope and Name are the
	// ingress.
	Host  string `json:"host"`
	Scope string `json:"scope,omitempty"`
	Name  string `json:"name,omitempty"`

	Method string `json:"method"`

	// Path has no query string, and its ids are grouped (/users/:id).
	Path   string  `json:"path"`
	Status int     `json:"status"`
	Bytes  uint64  `json:"bytes"`
	Ms     float64 `json:"ms"`

	Country string `json:"country,omitempty"`
	Browser string `json:"browser,omitempty"`
	OS      string `json:"os,omitempty"`

	// Device is desktop, mobile, tablet, bot or other.
	Device string `json:"device"`

	// Visitor counts people without their address. See salts.go.
	Visitor string `json:"visitor,omitempty"`
	IP      string `json:"ip,omitempty"`

	// WAF is allow, block, record or slow_down, and WAFRule the rule that
	// decided. WAFSeen lists the rules that only record, ",id,id".
	WAF     string `json:"waf,omitempty"`
	WAFRule string `json:"waf_rule,omitempty"`
	WAFSeen string `json:"waf_seen,omitempty"`
}

// Logger is the minimal subset of *log.Logger used here. nil silences.
type Logger interface {
	Printf(format string, args ...any)
}

// What to do with addresses. The same values as voodu-caddy.
const (
	IPFull  = "full"
	IPShort = "short"
	IPOff   = "off"
)

// Settings are the choices of the Configurations screen for one server.
type Settings struct {
	// Version comes from the console. The server never goes back to an
	// older one.
	Version int64 `json:"version"`

	Enabled bool   `json:"enabled"`
	IPMode  string `json:"ip_mode"`
	IPHours int    `json:"ip_hours"`

	GroupPaths         bool     `json:"group_paths"`
	IgnoreAssets       bool     `json:"ignore_assets"`
	IgnoreHealthChecks bool     `json:"ignore_health_checks"`
	IgnoreIPs          []string `json:"ignore_ips"`

	RequestDays int `json:"request_days"`
	DiskLimitMB int `json:"disk_limit_mb"`

	TrustCloudflare bool     `json:"trust_cloudflare"`
	TrustedProxies  []string `json:"trusted_proxies"`
	HTTPSRedirect   bool     `json:"https_redirect"`
}

// DefaultSettings is a server that nobody configured: it collects nothing.
func DefaultSettings() Settings {
	return Settings{
		IPMode:             IPFull,
		IPHours:            24,
		GroupPaths:         true,
		IgnoreHealthChecks: true,
		RequestDays:        7,
		DiskLimitMB:        1024,
		TrustCloudflare:    true,
	}
}

// ParseSettings reads JSON over the defaults, so a console older than an
// option leaves it at its default.
func ParseSettings(raw []byte) (Settings, error) {
	s := DefaultSettings()

	if len(raw) == 0 {
		return s, nil
	}

	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("traffic settings: %w", err)
	}

	return s, s.Validate()
}

// Validate refuses a value outside what the screen offers.
func (s Settings) Validate() error {
	switch {
	case !slices.Contains([]string{IPFull, IPShort, IPOff}, s.IPMode):
		return fmt.Errorf("ip_mode %q is not full, short or off", s.IPMode)
	case s.IPHours < 1 || s.IPHours > 7*24:
		return fmt.Errorf("ip_hours must be from 1 to 168, got %d", s.IPHours)
	case s.RequestDays < 1 || s.RequestDays > 14:
		return fmt.Errorf("request_days must be from 1 to 14, got %d", s.RequestDays)
	case s.DiskLimitMB < 50:
		return fmt.Errorf("disk_limit_mb must be at least 50, got %d", s.DiskLimitMB)
	}

	for _, list := range [][]string{s.IgnoreIPs, s.TrustedProxies} {
		for _, address := range list {
			if _, err := parsePrefix(address); err != nil {
				return fmt.Errorf("%q is not an IP address or a range", address)
			}
		}
	}

	return nil
}

// parsePrefix reads an address or a CIDR range.
func parsePrefix(value string) (netip.Prefix, error) {
	if addr, err := netip.ParseAddr(value); err == nil {
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}

	return netip.ParsePrefix(value)
}

// caddyLine is what voodu-caddy writes for one request.
type caddyLine struct {
	Ts       float64 `json:"ts"`
	Status   int     `json:"status"`
	Size     uint64  `json:"size"`
	Duration float64 `json:"duration"`
	UA       string  `json:"ua"`
	WAF      string  `json:"waf"`
	WAFSeen  string  `json:"waf_seen"`

	Request struct {
		ClientIP string `json:"client_ip"`
		Method   string `json:"method"`
		Host     string `json:"host"`
		URI      string `json:"uri"`
	} `json:"request"`
}

// parseLine decodes one log line. ok is false for a line that is not a
// request.
func parseLine(raw []byte) (caddyLine, bool) {
	var line caddyLine

	if err := json.Unmarshal(raw, &line); err != nil {
		return line, false
	}

	return line, line.Ts > 0 && line.Request.Host != ""
}

func (l caddyLine) time() time.Time {
	seconds, fraction := math.Modf(l.Ts)

	return time.Unix(int64(seconds), int64(fraction*1e9)).UTC().Truncate(time.Millisecond)
}
