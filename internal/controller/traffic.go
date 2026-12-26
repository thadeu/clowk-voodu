// traffic.go keeps the traffic settings and the firewall rules of this box.
//
// The console is the source of both. It sends the whole document with a
// version, and the controller applies it through the router plugin before it
// answers, so an "ok" means that Caddy runs it. The copy in etcd is what
// survives without the console.

package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.voodu.clowk.in/internal/metrics"
	"go.voodu.clowk.in/internal/traffic"
)

var (
	// ErrTrafficStale is a document older than the one in use. Two sends
	// can cross on the network, and the last one written must win.
	ErrTrafficStale = errors.New("an older version")

	// ErrTrafficInvalid is a document that can never be applied.
	ErrTrafficInvalid = errors.New("invalid")

	// ErrTrafficRouter is the router plugin missing, too old or refusing.
	ErrTrafficRouter = errors.New("router")
)

// Documents of the traffic plane in etcd.
const (
	trafficDocSettings = "settings"
	trafficDocWAF      = "waf"
	trafficDocSwitch   = "waf-switch"
)

// NewTraffic wires the traffic plane of a server.
func NewTraffic(store Store, invoker PluginInvoker, dir string, log traffic.Logger) *Traffic {
	geo := &traffic.Geo{Dir: filepath.Join(dir, "geo")}
	hosts := metrics.NewCachedHostResolver(newIngressLister(store))

	return &Traffic{
		Store: store, Invoker: invoker, Geo: geo, Log: log,
		Collector: traffic.NewCollector(dir, traffic.DefaultCaddyLog, hosts, geo, log),
		countries: make(chan struct{}, 1),
	}
}

// Traffic applies the settings and the firewall of the box.
type Traffic struct {
	Store     Store
	Invoker   PluginInvoker
	Collector *traffic.Collector
	Geo       *traffic.Geo
	Log       traffic.Logger
	Now       func() time.Time

	// PluginName is the router. Empty means caddy.
	PluginName string

	// mu makes one change at a time: the version check and the write are
	// one step.
	mu sync.Mutex

	// expired is the last time the rules were checked for expiry.
	expired time.Time

	// countries asks Run for the country database without waiting for its
	// timer. Nil outside a server.
	countries chan struct{}
}

// WAFDocument is the firewall as the console sends it. The plugin checks
// the rules, and the controller reads only when they expire.
type WAFDocument struct {
	Version        int64             `json:"version"`
	Mode           string            `json:"mode"`
	ProtectedHosts []string          `json:"protected_hosts,omitempty"`
	Rules          []json.RawMessage `json:"rules"`
}

// wafSwitch is `vd waf off`. It is separate from the document so that the
// console cannot turn the firewall on again by sending the rules.
type wafSwitch struct {
	Off bool      `json:"off"`
	At  time.Time `json:"at"`
}

// TrafficStatus is what the console and the CLI show about this box.
type TrafficStatus struct {
	Settings traffic.Settings `json:"settings"`
	Health   traffic.Health   `json:"health"`

	DiskBytes int64  `json:"disk_bytes"`
	CountryDB string `json:"country_db,omitempty"`

	WAF WAFStatus `json:"waf"`

	// Router is the answer of the plugin, and RouterError why there is
	// none.
	Router      json.RawMessage `json:"router,omitempty"`
	RouterError string          `json:"router_error,omitempty"`
}

// WAFStatus is the firewall in use.
type WAFStatus struct {
	Version   int64  `json:"version"`
	Mode      string `json:"mode"`
	Rules     int    `json:"rules"`
	TurnedOff bool   `json:"turned_off"`
}

// Start applies what etcd has. Caddy keeps its own copy, so a router that
// fails here is only logged. The error is of etcd: until the settings are
// read, the collector neither collects nor deletes.
func (t *Traffic) Start(ctx context.Context) error {
	if err := t.Geo.Open(); err != nil {
		t.logf("traffic: %v", err)
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	settings, err := t.settings(ctx)
	if err != nil {
		return fmt.Errorf("read settings: %w", err)
	}

	t.Collector.Configure(settings)

	if err := t.resend(ctx); err != nil {
		t.logf("traffic: %v", err)
	}

	return nil
}

// Resend applies the documents again, after the plugin was installed.
func (t *Traffic) Resend(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.resend(ctx)
}

func (t *Traffic) resend(ctx context.Context) error {
	raw, err := t.Store.GetTraffic(ctx, trafficDocSettings)
	if err != nil {
		return err
	}

	if raw != nil {
		settings, err := t.settings(ctx)
		if err != nil {
			return err
		}

		if err := t.applySettings(ctx, settings); err != nil {
			return err
		}
	}

	document, err := t.waf(ctx)
	if err != nil || document.Version == 0 {
		return err
	}

	return t.applyWAF(ctx, document)
}

// settings reads the saved settings, or the defaults.
func (t *Traffic) settings(ctx context.Context) (traffic.Settings, error) {
	raw, err := t.Store.GetTraffic(ctx, trafficDocSettings)
	if err != nil {
		return traffic.Settings{}, err
	}

	return traffic.ParseSettings(raw)
}

// PutSettings applies the settings that the console sent.
func (t *Traffic) PutSettings(ctx context.Context, raw []byte) (traffic.Settings, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	next, err := traffic.ParseSettings(raw)
	if err != nil {
		return next, fmt.Errorf("%w: %v", ErrTrafficInvalid, err)
	}

	current, err := t.settings(ctx)
	if err != nil {
		return next, err
	}

	if next.Version < current.Version {
		return current, fmt.Errorf("settings version %d: %w than %d", next.Version, ErrTrafficStale, current.Version)
	}

	return next, t.saveSettings(ctx, next)
}

// Collect turns the collection on or off from the box. It keeps the
// version: the next change on the console still wins.
func (t *Traffic) Collect(ctx context.Context, on bool) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	settings, err := t.settings(ctx)
	if err != nil {
		return err
	}

	settings.Enabled = on

	return t.saveSettings(ctx, settings)
}

// saveSettings asks the router first. Settings that it refuses are not
// saved.
func (t *Traffic) saveSettings(ctx context.Context, settings traffic.Settings) error {
	if err := t.applySettings(ctx, settings); err != nil {
		return err
	}

	if err := t.put(ctx, trafficDocSettings, settings); err != nil {
		return err
	}

	t.Collector.Configure(settings)
	t.Collector.Purge()
	t.wantCountries()

	return nil
}

// applySettings sends the router the part of the settings that is its own.
func (t *Traffic) applySettings(ctx context.Context, settings traffic.Settings) error {
	return t.send(ctx, "settings", "VOODU_CADDY_SETTINGS_FILE", map[string]any{
		"version": settings.Version,
		"traffic": map[string]any{
			"enabled": settings.Enabled,
			"ip_mode": settings.IPMode,
		},
		"proxy": map[string]any{
			"trust_cloudflare": settings.TrustCloudflare,
			"trusted_proxies":  settings.TrustedProxies,
		},
		"https_redirect": settings.HTTPSRedirect,
	})
}

// waf reads the saved firewall. Version zero means that there is none.
func (t *Traffic) waf(ctx context.Context) (WAFDocument, error) {
	document := WAFDocument{Mode: "off"}

	raw, err := t.Store.GetTraffic(ctx, trafficDocWAF)
	if err != nil || raw == nil {
		return document, err
	}

	return document, json.Unmarshal(raw, &document)
}

func (t *Traffic) turnedOff(ctx context.Context) (bool, error) {
	raw, err := t.Store.GetTraffic(ctx, trafficDocSwitch)
	if err != nil || raw == nil {
		return false, err
	}

	var position wafSwitch

	err = json.Unmarshal(raw, &position)

	return position.Off, err
}

// PutWAF applies the firewall that the console sent. While the box has it
// turned off, the rules are saved and checked, and none runs.
//
// turnOn undoes `vd waf off`. Only a person who pressed "Turn on" sends it:
// a sync never does.
func (t *Traffic) PutWAF(ctx context.Context, raw []byte, turnOn bool) (WAFStatus, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	var next WAFDocument

	if err := json.Unmarshal(raw, &next); err != nil {
		return WAFStatus{}, fmt.Errorf("%w: %v", ErrTrafficInvalid, err)
	}

	if next.Version < 1 {
		return WAFStatus{}, fmt.Errorf("%w: the version must be 1 or more", ErrTrafficInvalid)
	}

	current, err := t.waf(ctx)
	if err != nil {
		return WAFStatus{}, err
	}

	if next.Version < current.Version {
		return WAFStatus{}, fmt.Errorf("waf version %d: %w than %d", next.Version, ErrTrafficStale, current.Version)
	}

	if turnOn {
		if err := t.put(ctx, trafficDocSwitch, wafSwitch{At: t.now()}); err != nil {
			return WAFStatus{}, err
		}
	}

	if err := t.applyWAF(ctx, next); err != nil {
		return WAFStatus{}, err
	}

	if err := t.put(ctx, trafficDocWAF, next); err != nil {
		return WAFStatus{}, err
	}

	t.wantCountries()

	return t.wafStatus(ctx)
}

// SwitchWAF is `vd waf off` and `vd waf on`.
func (t *Traffic) SwitchWAF(ctx context.Context, on bool) (WAFStatus, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if err := t.put(ctx, trafficDocSwitch, wafSwitch{Off: !on, At: t.now()}); err != nil {
		return WAFStatus{}, err
	}

	document, err := t.waf(ctx)
	if err != nil {
		return WAFStatus{}, err
	}

	if document.Version > 0 {
		if err := t.applyWAF(ctx, document); err != nil {
			return WAFStatus{}, err
		}
	}

	return t.wafStatus(ctx)
}

func (t *Traffic) applyWAF(ctx context.Context, document WAFDocument) error {
	off, err := t.turnedOff(ctx)
	if err != nil {
		return err
	}

	if off {
		document.Mode = "off"
	}

	return t.send(ctx, "waf", "VOODU_CADDY_WAF_FILE", document)
}

func (t *Traffic) wafStatus(ctx context.Context) (WAFStatus, error) {
	document, err := t.waf(ctx)
	if err != nil {
		return WAFStatus{}, err
	}

	off, err := t.turnedOff(ctx)

	return WAFStatus{
		Version: document.Version, Mode: document.Mode, Rules: len(document.Rules), TurnedOff: off,
	}, err
}

// Status is the state of the box, plugin included.
func (t *Traffic) Status(ctx context.Context) (TrafficStatus, error) {
	settings, err := t.settings(ctx)
	if err != nil {
		return TrafficStatus{}, err
	}

	waf, err := t.wafStatus(ctx)
	if err != nil {
		return TrafficStatus{}, err
	}

	status := TrafficStatus{
		Settings:  settings,
		Health:    t.Collector.Health(),
		DiskBytes: t.Collector.Store().Usage(),
		CountryDB: t.Geo.Version(),
		WAF:       waf,
	}

	status.Router, err = t.invoke(ctx, "status", nil)

	if err != nil {
		status.RouterError = err.Error()
	}

	return status, nil
}

// Run keeps the country database fresh and drops expired rules.
func (t *Traffic) Run(ctx context.Context) {
	started := t.start(ctx)
	t.refreshCountries(ctx)

	expiry := time.NewTicker(30 * time.Second)
	defer expiry.Stop()

	monthly := time.NewTicker(6 * time.Hour)
	defer monthly.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-expiry.C:
			started = started || t.start(ctx)

			if err := t.DropExpired(ctx); err != nil {
				t.logf("traffic: drop expired rules: %v", err)
			}
		case <-monthly.C:
			t.refreshCountries(ctx)
		case <-t.countries:
			t.refreshCountries(ctx)
		}
	}
}

func (t *Traffic) start(ctx context.Context) bool {
	err := t.Start(ctx)

	if err != nil {
		t.logf("traffic: %v", err)
	}

	return err == nil
}

// DropExpired applies the firewall again when a rule expired since the last
// look. The plugin leaves expired rules out by itself. Doing it here means
// that a rule ends on time with the console down.
func (t *Traffic) DropExpired(ctx context.Context) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	now, last := t.now(), t.expired

	document, err := t.waf(ctx)
	if err != nil {
		return err
	}

	if !anyExpired(document.Rules, last, now) {
		t.expired = now

		return nil
	}

	if err := t.applyWAF(ctx, document); err != nil {
		return err
	}

	t.expired = now

	return nil
}

func anyExpired(rules []json.RawMessage, after, until time.Time) bool {
	for _, raw := range rules {
		var rule struct {
			ExpiresAt *time.Time `json:"expires_at"`
		}

		if json.Unmarshal(raw, &rule) != nil || rule.ExpiresAt == nil {
			continue
		}

		if rule.ExpiresAt.After(after) && !rule.ExpiresAt.After(until) {
			return true
		}
	}

	return false
}

// refreshCountries downloads the database of the month, when the box uses
// it, and makes Caddy open it before the old one goes.
func (t *Traffic) refreshCountries(ctx context.Context) {
	if !t.needsCountries(ctx) {
		return
	}

	changed, err := t.Geo.Refresh(ctx, t.now())
	if err != nil {
		t.logf("traffic: %v", err)

		return
	}

	if !changed {
		return
	}

	if err := t.Resend(ctx); err != nil {
		t.logf("traffic: load the new country database: %v", err)

		return
	}

	t.Geo.Prune()
}

func (t *Traffic) needsCountries(ctx context.Context) bool {
	settings, err := t.settings(ctx)
	if err != nil {
		return false
	}

	document, err := t.waf(ctx)

	return settings.Enabled || err == nil && len(document.Rules) > 0
}

// wantCountries asks for the database now: the first country rule, or the
// first day of the collection, should not wait for the timer.
func (t *Traffic) wantCountries() {
	select {
	case t.countries <- struct{}{}:
	default:
	}
}

func (t *Traffic) put(ctx context.Context, name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}

	return t.Store.PutTraffic(ctx, name, raw)
}

// send gives the router a document in a file: Linux takes at most 128 KB in
// one environment variable.
func (t *Traffic) send(ctx context.Context, command, variable string, document any) error {
	raw, err := json.Marshal(document)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(t.Collector.Dir, 0o700); err != nil {
		return err
	}

	file, err := os.CreateTemp(t.Collector.Dir, command+"-*.json")
	if err != nil {
		return err
	}

	defer os.Remove(file.Name())

	_, err = file.Write(raw)

	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}

	path, err := filepath.Abs(file.Name())
	if err != nil {
		return err
	}

	_, err = t.invoke(ctx, command, map[string]string{variable: path})

	return err
}

// invoke runs one command of the router plugin and returns its data.
func (t *Traffic) invoke(ctx context.Context, command string, env map[string]string) (json.RawMessage, error) {
	name := t.PluginName

	if name == "" {
		name = "caddy"
	}

	res, err := t.Invoker.Invoke(ctx, name, command, nil, env)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return nil, fmt.Errorf("%w: the %s plugin of this server has no traffic support, install it again: %v", ErrTrafficRouter, name, err)
		}

		return nil, fmt.Errorf("%w: %v", ErrTrafficRouter, err)
	}

	if res.ExitCode != 0 || res.Envelope == nil || res.Envelope.Status == "error" {
		return nil, fmt.Errorf("%w: %s", ErrTrafficRouter, pluginErrorDetail(res))
	}

	return json.Marshal(res.Envelope.Data)
}

func (t *Traffic) now() time.Time {
	if t.Now == nil {
		return time.Now()
	}

	return t.Now()
}

func (t *Traffic) logf(format string, args ...any) {
	if t.Log != nil {
		t.Log.Printf(format, args...)
	}
}
