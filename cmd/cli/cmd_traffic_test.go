package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func decodeTraffic(t *testing.T, raw string) trafficStatus {
	t.Helper()

	var status trafficStatus

	if err := json.Unmarshal([]byte(raw), &status); err != nil {
		t.Fatal(err)
	}

	return status
}

func TestRenderTrafficStatus(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name, raw string
		want      []string
	}{
		{"off", `{"settings":{"enabled":false}}`, []string{"off", "vd traffic enable"}},
		{
			"on",
			`{"settings":{"enabled":true,"ip_mode":"full","ip_hours":24,"request_days":7},"health":{"last_request_at":"2026-12-26T11:59:50Z"},"disk_bytes":2048,"country_db":"2026-12"}`,
			[]string{"last request 10s ago", "7 days", "2.0KB", "24 hours", "2026-12"},
		},
		{
			"problems",
			`{"settings":{"enabled":true,"ip_mode":"off"},"health":{"paused":"less than 1 GB free"},"router":null,"router_error":"caddy is down"}`,
			[]string{"no request", "not stored", "no database", "less than 1 GB free", "caddy is down"},
		},
	}

	for _, c := range cases {
		var out bytes.Buffer

		renderTrafficStatus(&out, decodeTraffic(t, c.raw), now)

		for _, want := range c.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: no %q in\n%s", c.name, want, &out)
			}
		}
	}
}

func TestRenderWAFStatus(t *testing.T) {
	cases := map[string][]string{
		`{"waf":{"version":3,"mode":"block","rules":2}}`:                   {"blocking, 2 rules"},
		`{"waf":{"version":3,"mode":"record","rules":1}}`:                  {"recording only, 1 rule\n"},
		`{"waf":{"version":3,"mode":"block","rules":2,"turned_off":true}}`: {"off on this host", "vd waf on"},
		`{"waf":{"version":3,"mode":"off","rules":2}}`:                     {"off on the console"},
		`{"waf":{"mode":"off"}}`:                                           {"no rules yet"},
		`{"waf":{"version":3,"mode":"block","rules":1},"router":{"inactive_rules":[{"id":"cn","reason":"no country database"}]}}`: {"rule cn is inactive: no country database"},
	}

	for raw, wants := range cases {
		var out bytes.Buffer

		renderWAFStatus(&out, decodeTraffic(t, raw), time.Now())

		for _, want := range wants {
			if !strings.Contains(out.String(), want) {
				t.Errorf("no %q in %s", want, &out)
			}
		}
	}
}
