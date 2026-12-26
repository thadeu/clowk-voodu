package controller

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.voodu.clowk.in/internal/activity"
	"go.voodu.clowk.in/internal/plugins"
	"go.voodu.clowk.in/pkg/plugin"
)

// fakeRouter is the caddy plugin: it keeps the documents that it accepts.
type fakeRouter struct {
	mu     sync.Mutex
	refuse string
	calls  []routerCall
}

type routerCall struct {
	command  string
	document map[string]any
}

func (f *fakeRouter) Invoke(_ context.Context, name, command string, _ []string, env map[string]string) (*plugins.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if name != "caddy" {
		return nil, errors.New("plugin not found")
	}

	call := routerCall{command: command}

	for _, path := range env {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}

		if err := json.Unmarshal(raw, &call.document); err != nil {
			return nil, err
		}
	}

	f.calls = append(f.calls, call)

	if f.refuse != "" {
		return &plugins.Result{ExitCode: 1, Envelope: &plugin.Envelope{Status: "error", Error: f.refuse}}, nil
	}

	return &plugins.Result{Envelope: &plugin.Envelope{Status: "ok", Data: map[string]any{"waf_mode": "block"}}}, nil
}

func (f *fakeRouter) fail(reason string) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.refuse = reason
}

func (f *fakeRouter) last(command string) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()

	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].command == command {
			return f.calls[i].document
		}
	}

	return nil
}

func (f *fakeRouter) count(command string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	n := 0

	for _, call := range f.calls {
		if call.command == command {
			n++
		}
	}

	return n
}

// trafficBox is a controller with a fake router, seen from both planes.
type trafficBox struct {
	t      *testing.T
	api    *API
	router *fakeRouter
	store  *memStore
	token  string
	now    time.Time
}

func newTrafficBox(t *testing.T) *trafficBox {
	t.Helper()

	b := &trafficBox{
		t: t, router: &fakeRouter{}, store: newMemStore(),
		now: time.Date(2026, 12, 26, 12, 30, 0, 0, time.UTC),
	}

	b.api = &API{Store: b.store, Traffic: b.traffic(t.TempDir())}

	writer, err := activity.NewWriter(t.TempDir(), log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = writer.Close() })

	b.api.Activity = writer
	b.token = b.mint(ScopeTraffic)

	return b
}

func (b *trafficBox) traffic(dir string) *Traffic {
	tr := NewTraffic(b.store, b.router, dir, nil)
	tr.Now = func() time.Time { return b.now }
	tr.Collector.Now = tr.Now
	tr.Collector.LogPath = filepath.Join(dir, "log", "traffic.log")
	tr.Collector.FreeBytes = func(string) (uint64, error) { return 10 << 30, nil }

	return tr
}

func (b *trafficBox) mint(scope Scope, resourceScopes ...string) string {
	b.t.Helper()

	plain, record, err := GeneratePAT([]Scope{scope}, "test")
	if err != nil {
		b.t.Fatal(err)
	}

	record.ResourceScopes = resourceScopes

	if err := b.store.PutPAT(context.Background(), record); err != nil {
		b.t.Fatal(err)
	}

	return plain
}

func (b *trafficBox) pat(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/pat/v1/traffic"+path, strings.NewReader(body))
	patSign(req, b.token)

	return b.serve(b.api.PATHandler(log.New(io.Discard, "", 0), 100, 100), req)
}

func (b *trafficBox) local(method, path string) *httptest.ResponseRecorder {
	return b.serve(b.api.Handler(), httptest.NewRequest(method, "/traffic"+path, nil))
}

func (b *trafficBox) serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

func (b *trafficBox) expect(rec *httptest.ResponseRecorder, code int) {
	b.t.Helper()

	if rec.Code != code {
		b.t.Fatalf("status %d, want %d: %s", rec.Code, code, rec.Body)
	}
}

const adminRule = `{"version":%V,"mode":"block","rules":[{"id":"admin","name":"Admin","when":[{"field":"path","op":"starts_with","values":["/admin"]}],"action":"block"}]}`

func waf(version string) string { return strings.Replace(adminRule, "%V", version, 1) }

func TestTraffic_Scope(t *testing.T) {
	b := newTrafficBox(t)

	routes := [][2]string{
		{"GET", ""}, {"GET", "/dump"}, {"PUT", "/settings"}, {"PUT", "/waf"}, {"POST", "/forget"}, {"DELETE", "/requests"},
	}

	for _, token := range []string{b.mint(ScopeRead), b.mint(ScopeActions), b.mint(ScopeTraffic, "shop")} {
		b.token = token

		for _, route := range routes {
			b.expect(b.pat(route[0], route[1], "{}"), http.StatusForbidden)
		}
	}
}

func TestTraffic_SettingsReachTheRouterAndTheCollector(t *testing.T) {
	b := newTrafficBox(t)

	b.expect(b.pat("PUT", "/settings", `{"version":2,"enabled":true,"ip_mode":"short","https_redirect":true,"trusted_proxies":["10.0.0.0/8"],"request_days":3}`), 200)

	sent, _ := json.Marshal(b.router.last("settings"))
	want := `{"https_redirect":true,"proxy":{"trust_cloudflare":true,"trusted_proxies":["10.0.0.0/8"]},"traffic":{"enabled":true,"ip_mode":"short"},"version":2}`

	if string(sent) != want {
		t.Errorf("got  %s\nwant %s", sent, want)
	}

	if left, _ := filepath.Glob(filepath.Join(b.api.Traffic.Collector.Dir, "settings-*")); len(left) != 0 {
		t.Errorf("temporary files: %v", left)
	}

	b.expect(b.pat("PUT", "/settings", `{"version":1,"enabled":false}`), http.StatusConflict)
	b.expect(b.pat("PUT", "/settings", `{"version":3,"ip_mode":"x"}`), http.StatusUnprocessableEntity)

	// Same version again is the retry of a job.
	b.expect(b.pat("PUT", "/settings", `{"version":2,"enabled":true}`), 200)
}

func TestTraffic_RefusedSettingsAreNotSaved(t *testing.T) {
	b := newTrafficBox(t)
	b.router.fail("unknown field")

	rec := b.pat("PUT", "/settings", `{"version":2,"enabled":true}`)
	b.expect(rec, http.StatusBadGateway)

	if !strings.Contains(rec.Body.String(), "unknown field") {
		t.Errorf("no reason: %s", rec.Body)
	}

	if raw, _ := b.store.GetTraffic(context.Background(), trafficDocSettings); raw != nil {
		t.Errorf("saved %s", raw)
	}
}

func TestTraffic_EnableOnTheBoxKeepsTheRest(t *testing.T) {
	b := newTrafficBox(t)

	b.expect(b.pat("PUT", "/settings", `{"version":4,"enabled":true,"ip_hours":6}`), 200)
	b.expect(b.local("POST", "/disable"), 200)

	settings, err := b.api.Traffic.settings(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if settings.Enabled || settings.IPHours != 6 || settings.Version != 4 {
		t.Errorf("%+v", settings)
	}
}

func TestTraffic_DumpAndForget(t *testing.T) {
	b := newTrafficBox(t)
	b.expect(b.pat("PUT", "/settings", `{"version":1,"enabled":true}`), 200)

	collector := b.api.Traffic.Collector

	if err := os.MkdirAll(filepath.Dir(collector.LogPath), 0o755); err != nil {
		t.Fatal(err)
	}

	line := `{"ts":1798288200.5,"status":200,"size":10,"duration":0.01,"ua":"curl/8","request":{"client_ip":"203.0.113.9","method":"GET","host":"app.test","uri":"/a?token=x"}}` + "\n"

	if err := os.WriteFile(collector.LogPath, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	collector.Collect()

	rec := b.pat("GET", "/dump?since=1798288199", "")
	b.expect(rec, 200)

	if got := rec.Body.String(); !strings.Contains(got, "203.0.113.9") || strings.Contains(got, "token") {
		t.Errorf("dump: %s", got)
	}

	b.expect(b.pat("GET", "/dump?since=x", ""), http.StatusBadRequest)
	b.expect(b.pat("POST", "/forget", `{"ip":"nobody"}`), http.StatusBadRequest)

	// The same address, as IPv6 writes it.
	b.expect(b.pat("POST", "/forget", `{"ip":"::ffff:203.0.113.9"}`), 200)

	if got := b.pat("GET", "/dump", "").Body.String(); strings.Contains(got, "203.0.113.9") || !strings.Contains(got, `"path":"/a"`) {
		t.Errorf("after forget: %s", got)
	}

	b.expect(b.pat("DELETE", "/requests", ""), 200)

	if got := b.pat("GET", "/dump", "").Body.String(); got != "" {
		t.Errorf("after clear: %s", got)
	}
}

func TestTraffic_ForgetLeavesNoAddressInTheTrail(t *testing.T) {
	b := newTrafficBox(t)
	dir := t.TempDir()

	writer, err := activity.NewWriter(dir, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}

	b.api.Activity = writer
	b.expect(b.pat("POST", "/forget", `{"ip":"203.0.113.9"}`), 200)
	_ = writer.Close()

	files, _ := filepath.Glob(filepath.Join(dir, "*"))

	if len(files) != 1 {
		t.Fatalf("files %v", files)
	}

	raw, _ := os.ReadFile(files[0])

	if !bytes.Contains(raw, []byte("traffic.forget")) || bytes.Contains(raw, []byte("203.0.113.9")) {
		t.Errorf("trail: %s", raw)
	}
}

func TestWAF_NewestVersionWins(t *testing.T) {
	b := newTrafficBox(t)

	b.expect(b.pat("PUT", "/waf", waf("5")), 200)
	b.expect(b.pat("PUT", "/waf", waf("4")), http.StatusConflict)
	b.expect(b.pat("PUT", "/waf", waf("5")), 200)
	b.expect(b.pat("PUT", "/waf", waf("0")), http.StatusUnprocessableEntity)
	b.expect(b.pat("PUT", "/waf", "{"), http.StatusUnprocessableEntity)

	if got := b.router.last("waf")["version"]; got != 5.0 {
		t.Errorf("version %v in the router", got)
	}
}

func TestWAF_RefusedRulesKeepTheLastGoodOnes(t *testing.T) {
	b := newTrafficBox(t)

	b.expect(b.pat("PUT", "/waf", waf("1")), 200)
	b.router.fail("rule admin: unknown field")

	rec := b.pat("PUT", "/waf", waf("2"))
	b.expect(rec, http.StatusBadGateway)

	if !strings.Contains(rec.Body.String(), "rule admin: unknown field") {
		t.Errorf("no reason: %s", rec.Body)
	}

	b.router.fail("")

	status, err := b.api.Traffic.wafStatus(context.Background())
	if err != nil || status.Version != 1 {
		t.Errorf("%+v %v", status, err)
	}
}

func TestWAF_OffOnTheBoxBeatsTheConsole(t *testing.T) {
	b := newTrafficBox(t)

	mode := func() any { return b.router.last("waf")["mode"] }

	b.expect(b.pat("PUT", "/waf", waf("1")), 200)

	if mode() != "block" {
		t.Fatalf("mode %v", mode())
	}

	b.expect(b.local("POST", "/waf/off"), 200)

	if mode() != "off" {
		t.Errorf("after vd waf off: %v", mode())
	}

	b.expect(b.pat("PUT", "/waf", waf("2")), 200)

	if mode() != "off" {
		t.Errorf("a sync turned it on: %v", mode())
	}

	b.expect(b.pat("PUT", "/waf?turn_on=true", waf("3")), 200)

	if mode() != "block" {
		t.Errorf("after Turn on: %v", mode())
	}

	b.expect(b.local("POST", "/waf/off"), 200)
	b.expect(b.local("POST", "/waf/on"), 200)

	if mode() != "block" || b.router.last("waf")["version"] != 3.0 {
		t.Errorf("after vd waf on: %v", b.router.last("waf"))
	}
}

func TestWAF_OffBeforeAnyRule(t *testing.T) {
	b := newTrafficBox(t)
	b.expect(b.local("POST", "/waf/off"), 200)

	if n := b.router.count("waf"); n != 0 {
		t.Errorf("%d calls with nothing to apply", n)
	}
}

func TestWAF_RuleExpiresWithoutTheConsole(t *testing.T) {
	b := newTrafficBox(t)
	ctx := context.Background()

	drop := func() int {
		t.Helper()

		if err := b.api.Traffic.DropExpired(ctx); err != nil {
			t.Fatal(err)
		}

		return b.router.count("waf")
	}

	if got := drop(); got != 0 {
		t.Fatalf("%d calls without rules", got)
	}

	expiring := strings.Replace(waf("1"), `"action":"block"`, `"action":"block","expires_at":"2026-12-26T13:00:00Z"`, 1)
	b.expect(b.pat("PUT", "/waf", expiring), 200)

	if got := drop(); got != 1 {
		t.Errorf("%d calls before the time", got)
	}

	b.now = b.now.Add(31 * time.Minute)

	b.router.fail("busy")

	if err := b.api.Traffic.DropExpired(ctx); err == nil {
		t.Error("the failure must show")
	}

	b.router.fail("")

	if got := drop(); got != 3 {
		t.Errorf("%d calls, want another try", got)
	}

	if got := drop(); got != 3 {
		t.Errorf("%d calls, want one per expiry", got)
	}
}

func TestTraffic_RestartAppliesWhatWasSaved(t *testing.T) {
	b := newTrafficBox(t)
	b.expect(b.pat("PUT", "/settings", `{"version":1,"enabled":true,"request_days":14}`), 200)
	b.expect(b.pat("PUT", "/waf", waf("1")), 200)

	b.router = &fakeRouter{}
	b.api.Traffic = b.traffic(t.TempDir())

	if err := b.api.Traffic.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	if b.router.last("settings") == nil || b.router.last("waf") == nil {
		t.Errorf("calls: %+v", b.router.calls)
	}
}

func TestTraffic_StatusWithoutTheRouter(t *testing.T) {
	b := newTrafficBox(t)
	b.expect(b.pat("PUT", "/waf", waf("1")), 200)
	b.router.fail("caddy is down")

	rec := b.pat("GET", "", "")
	b.expect(rec, 200)

	var answer struct {
		Data TrafficStatus `json:"data"`
	}

	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(answer.Data.RouterError, "caddy is down") || answer.Data.WAF.Rules != 1 {
		t.Errorf("%+v", answer.Data)
	}
}

func TestTraffic_NotAvailable(t *testing.T) {
	b := newTrafficBox(t)
	b.api.Traffic = nil
	b.expect(b.pat("GET", "", ""), http.StatusServiceUnavailable)
	b.expect(b.local("POST", "/waf/off"), http.StatusServiceUnavailable)
}
