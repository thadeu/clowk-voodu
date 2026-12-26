package traffic

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"go.voodu.clowk.in/internal/metrics"
)

// OtherHost is every host that no ingress has. A scanner that sends random
// names fills one row, not the whole table.
const OtherHost = "other"

// Countries finds the ISO code of an address, or "".
type Countries interface {
	Country(ip netip.Addr) string
}

// enricher turns a log line into a Record.
type enricher struct {
	hosts     metrics.HostResolver
	countries Countries
	salts     *Salts
}

// record returns false for a request that the settings leave out.
func (e *enricher) record(raw []byte, settings Settings) (Record, bool, error) {
	line, ok := parseLine(raw)
	if !ok {
		return Record{}, false, nil
	}

	path := cleanPath(line.Request.URI)
	address := parseAddr(line.Request.ClientIP)

	if ignored(settings, line.Request.URI, path, address) {
		return Record{}, false, nil
	}

	if settings.GroupPaths {
		path = groupPath(path)
	}

	at := line.time()
	found := parseAgent(line.UA)

	record := Record{
		Ts:      at,
		Method:  line.Request.Method,
		Path:    path,
		Status:  line.Status,
		Bytes:   line.Size,
		Ms:      float64(int64(line.Duration*1e6+0.5)) / 1e3,
		Browser: found.Browser,
		OS:      found.OS,
		Device:  found.Device,
		WAFSeen: line.WAFSeen,
	}

	record.Host, record.Scope, record.Name = e.host(line.Request.Host)
	record.WAF, record.WAFRule, _ = strings.Cut(line.WAF, ":")

	id, err := e.salts.sum(at, strconv.FormatFloat(line.Ts, 'f', -1, 64), string(raw))
	if err != nil {
		return Record{}, false, err
	}

	record.ID = id

	if !address.IsValid() {
		return record, true, nil
	}

	record.IP = address.String()
	record.Country = e.countries.Country(address)
	record.Visitor, err = e.salts.sum(at, record.IP, line.UA)

	return record, true, err
}

// host resolves the request to its ingress: the exact name first, then a
// wildcard that covers it.
func (e *enricher) host(raw string) (host, scope, name string) {
	host = strings.ToLower(raw)

	if bare, port, ok := strings.Cut(host, ":"); ok && !strings.Contains(port, ":") {
		host = bare
	}

	if scope, name, ok := e.hosts.Lookup(host); ok {
		return host, scope, name
	}

	for _, binding := range e.hosts.All() {
		if covers(binding.Host, host) {
			return host, binding.Scope, binding.Name
		}
	}

	return OtherHost, "", ""
}

// covers matches a wildcard host as Caddy does: each * is one label.
func covers(pattern, host string) bool {
	if !strings.Contains(pattern, "*") {
		return false
	}

	want, got := strings.Split(pattern, "."), strings.Split(host, ".")

	if len(want) != len(got) {
		return false
	}

	for i := range want {
		if want[i] != "*" && want[i] != got[i] {
			return false
		}
	}

	return true
}

func ignored(settings Settings, uri, path string, address netip.Addr) bool {
	if settings.IgnoreHealthChecks && isHealthCheck(path) {
		return true
	}

	if settings.IgnoreAssets && metrics.IsAssetRequest(uri) {
		return true
	}

	return address.IsValid() && slices.ContainsFunc(settings.IgnoreIPs, func(entry string) bool {
		prefix, err := parsePrefix(entry)

		return err == nil && prefix.Contains(address)
	})
}

func parseAddr(raw string) netip.Addr {
	address, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}
	}

	return address.Unmap().WithZone("")
}
