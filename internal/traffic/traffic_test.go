package traffic

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.voodu.clowk.in/internal/metrics"
)

const (
	visitorIP = "200.147.3.157"
	safari    = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1"
)

// box is a collector over a temporary directory, with a clock.
type box struct {
	*Collector

	t   *testing.T
	log string
	now time.Time
}

func newBox(t *testing.T) *box {
	t.Helper()

	dir := t.TempDir()
	logs := t.TempDir()

	b := &box{t: t, log: filepath.Join(logs, "traffic.log"), now: time.Date(2026, 12, 26, 12, 30, 0, 0, time.UTC)}

	geo := &Geo{Dir: "testdata"}

	if err := geo.Open(); err != nil {
		t.Fatal(err)
	}

	hosts := &metrics.StaticHostResolver{Bindings: map[string]metrics.IngressBinding{
		"app.test":   {Host: "app.test", Scope: "shop", Name: "web"},
		"*.app.test": {Host: "*.app.test", Scope: "shop", Name: "tenants"},
	}}

	b.Collector = NewCollector(dir, b.log, hosts, geo, nil)
	b.Now = func() time.Time { return b.now }
	b.FreeBytes = func(string) (uint64, error) { return 10 << 30, nil }

	settings := DefaultSettings()
	settings.Enabled = true
	b.Configure(settings)

	return b
}

// restart is the same directory with a new process.
func (b *box) restart() {
	settings := b.settings
	b.Collector = NewCollector(b.Dir, b.log, b.Hosts, b.Geo, nil)
	b.Now = func() time.Time { return b.now }
	b.FreeBytes = func(string) (uint64, error) { return 10 << 30, nil }
	b.Configure(settings)
}

type hit struct {
	at                       time.Time
	host, uri, ip, ua, extra string
	status                   int
}

func (h hit) line() string {
	if h.host == "" {
		h.host = "app.test"
	}

	if h.uri == "" {
		h.uri = "/"
	}

	if h.status == 0 {
		h.status = 200
	}

	return fmt.Sprintf(`{"level":"info","ts":%.7f,"msg":"handled request","request":{"client_ip":%q,"method":"GET","host":%q,"uri":%q},"duration":0.012345678,"size":2048,"status":%d,"ua":%q%s}`+"\n",
		float64(h.at.UnixNano())/1e9, h.ip, h.host, h.uri, h.status, h.ua, h.extra)
}

func (b *box) write(text string) {
	b.t.Helper()

	file, err := os.OpenFile(b.log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		b.t.Fatal(err)
	}

	defer file.Close()

	if _, err := file.WriteString(text); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) roll(name string) {
	b.t.Helper()

	if err := os.Rename(b.log, strings.TrimSuffix(b.log, ".log")+"-"+name+".log"); err != nil {
		b.t.Fatal(err)
	}
}

func (b *box) dump(since time.Time) []Record {
	b.t.Helper()

	var out bytes.Buffer

	if err := b.Store().Dump(&out, since); err != nil {
		b.t.Fatal(err)
	}

	var records []Record

	for line := range strings.Lines(out.String()) {
		var record Record

		if err := json.Unmarshal([]byte(line), &record); err != nil {
			b.t.Fatalf("%v in %q", err, line)
		}

		records = append(records, record)
	}

	return records
}

func (b *box) paths() string {
	var out []string

	for _, record := range b.dump(time.Time{}) {
		out = append(out, record.Path)
	}

	return strings.Join(out, " ")
}

// contains looks for text in every byte on disk, compressed files too.
func (b *box) contains(text string) []string {
	b.t.Helper()

	var found []string

	for _, dir := range []string{b.Dir, filepath.Dir(b.log)} {
		_ = filepath.WalkDir(dir, func(path string, e fs.DirEntry, _ error) error {
			if e.IsDir() {
				return nil
			}

			raw, _ := os.ReadFile(path)

			if strings.HasSuffix(path, ".gz") {
				raw = nil
				_ = eachLine(path, func(line []byte) error { raw = append(raw, line...); return nil })
			}

			if bytes.Contains(raw, []byte(text)) {
				found = append(found, filepath.Base(path))
			}

			return nil
		})
	}

	return found
}

func TestCollect_OneRequest(t *testing.T) {
	b := newBox(t)

	b.write(hit{at: b.now, uri: "/users/42?token=secret", ip: visitorIP, ua: safari, status: 403, extra: `,"waf":"block:admin","waf_seen":",cn,ru"`}.line())
	b.Collect()

	records := b.dump(time.Time{})

	if len(records) != 1 {
		t.Fatalf("%d records", len(records))
	}

	got := records[0]

	if got.ID == "" || got.Visitor == "" {
		t.Errorf("no id or visitor: %+v", got)
	}

	got.ID, got.Visitor = "", ""

	want := Record{
		Ts: b.now, Host: "app.test", Scope: "shop", Name: "web", Method: "GET", Path: "/users/:id",
		Status: 403, Bytes: 2048, Ms: 12.346, Country: "BR", Browser: "Safari", OS: "iOS", Device: "mobile",
		IP: visitorIP, WAF: "block", WAFRule: "admin", WAFSeen: ",cn,ru",
	}

	if got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	if found := b.contains("Mozilla"); len(found) != 1 || found[0] != "traffic.log" {
		t.Errorf("the User-Agent text is in %v", found)
	}
}

func TestCollect_Off(t *testing.T) {
	b := newBox(t)
	b.Configure(DefaultSettings())
	b.write(hit{at: b.now, ip: visitorIP}.line())
	b.Collect()

	if len(b.dump(time.Time{})) != 0 {
		t.Error("a server that nobody configured collected a request")
	}
}

func TestCollect_FollowsTheRolls(t *testing.T) {
	b := newBox(t)

	add := func(path string) {
		b.now = b.now.Add(time.Second)
		b.write(hit{at: b.now, uri: path, ip: visitorIP}.line())
	}

	add("/a")
	b.Collect()

	add("/b")
	b.roll("1")
	add("/c")
	b.Collect()

	// Down for two rolls.
	add("/d")
	b.roll("2")
	add("/e")
	b.roll("3")
	add("/f")
	b.restart()
	b.Collect()
	b.Collect()

	if got := b.paths(); got != "/a /b /c /d /e /f" {
		t.Errorf("got %s", got)
	}
}

func TestCollect_HalfLineWaits(t *testing.T) {
	b := newBox(t)

	whole := hit{at: b.now, uri: "/a", ip: visitorIP}.line()
	half := hit{at: b.now.Add(time.Second), uri: "/b", ip: visitorIP}.line()

	b.write(whole + half[:40])
	b.Collect()

	if got := b.paths(); got != "/a" {
		t.Errorf("got %s", got)
	}

	b.write(half[40:] + "not json\n")
	b.Collect()

	if got := b.paths(); got != "/a /b" {
		t.Errorf("got %s", got)
	}
}

// A crash after the write and before the position: the lines are read
// again, with the same ids.
func TestCollect_CrashRepeatsTheSameIDs(t *testing.T) {
	b := newBox(t)

	b.write(hit{at: b.now, ip: visitorIP}.line())
	b.Collect()

	if err := os.Remove(b.positionPath()); err != nil {
		t.Fatal(err)
	}

	b.restart()
	b.Collect()

	records := b.dump(time.Time{})

	if len(records) != 2 || records[0].ID != records[1].ID {
		t.Fatalf("records: %+v", records)
	}

	b.now = b.now.Add(30 * time.Hour)
	b.Purge()

	if got := len(b.dump(time.Time{})); got != 1 {
		t.Errorf("%d after the archive, want 1", got)
	}
}

func TestCollect_HalfRecordOnDisk(t *testing.T) {
	b := newBox(t)

	path := b.Store().recentPath(b.now.Truncate(time.Hour))

	if err := writeFile(path, []byte(`{"id":"half`)); err != nil {
		t.Fatal(err)
	}

	b.write(hit{at: b.now, uri: "/a", ip: visitorIP}.line())
	b.Collect()

	if raw, _ := os.ReadFile(path); bytes.Count(raw, []byte("\n")) != 2 {
		t.Errorf("the new record is glued to the half one: %s", raw)
	}
}

func TestCollect_StopsBeforeTheDiskIsFull(t *testing.T) {
	b := newBox(t)
	b.FreeBytes = func(string) (uint64, error) { return 1 << 20, nil }

	b.write(hit{at: b.now, ip: visitorIP}.line())
	b.Collect()

	if b.Health().Paused == "" || len(b.dump(time.Time{})) != 0 {
		t.Errorf("health: %+v", b.Health())
	}

	b.FreeBytes = func(string) (uint64, error) { return 10 << 30, nil }
	b.Collect()

	if b.Health().Paused != "" || len(b.dump(time.Time{})) != 1 {
		t.Errorf("health: %+v", b.Health())
	}
}

func TestCollect_Ignores(t *testing.T) {
	b := newBox(t)

	settings := b.settings
	settings.IgnoreAssets = true
	settings.IgnoreIPs = []string{"203.0.113.0/24", "2001:db8::/32"}
	b.Configure(settings)

	b.write(hit{at: b.now, uri: "/up"}.line() +
		hit{at: b.now, uri: "/assets/app.js"}.line() +
		hit{at: b.now, uri: "/mine", ip: "203.0.113.7"}.line() +
		hit{at: b.now, uri: "/mine", ip: "2001:db8::7"}.line() +
		hit{at: b.now, uri: "/other", ip: "203.0.114.7"}.line())
	b.Collect()

	if got := b.paths(); got != "/other" {
		t.Errorf("got %s", got)
	}

	settings.IgnoreAssets, settings.IgnoreHealthChecks, settings.IgnoreIPs = false, false, nil
	b.Configure(settings)
	b.write(hit{at: b.now, uri: "/up"}.line() + hit{at: b.now, uri: "/assets/app.js"}.line())
	b.Collect()

	if got := b.paths(); got != "/other /up /assets/app.js" {
		t.Errorf("got %s", got)
	}
}

func TestHost(t *testing.T) {
	b := newBox(t)

	cases := map[string]string{
		"app.test":       "app.test web",
		"APP.test:443":   "app.test web",
		"a.app.test":     "a.app.test tenants",
		"a.b.app.test":   "other ",
		"evil.test":      "other ",
		"203.0.113.1":    "other ",
		"[2001:db8::1]":  "other ",
		"random.invalid": "other ",
	}

	enrich := &enricher{hosts: b.Hosts}

	for host, want := range cases {
		if got, _, name := enrich.host(host); got+" "+name != want {
			t.Errorf("%s: %s %s, want %s", host, got, name, want)
		}
	}
}

func TestPurge_AddressLeavesEveryFile(t *testing.T) {
	b := newBox(t)

	b.write(hit{at: b.now, uri: "/a", ip: visitorIP}.line())
	b.Collect()

	// Caddy drops its own buffer after an hour.
	if err := os.Remove(b.log); err != nil {
		t.Fatal(err)
	}

	b.now = b.now.Add(23 * time.Hour)
	b.Purge()

	if len(b.contains(visitorIP)) != 1 {
		t.Error("the address left before its time")
	}

	b.now = b.now.Add(time.Hour)
	b.Purge()

	if found := b.contains(visitorIP); len(found) != 0 {
		t.Errorf("24 hours later the address is still in %v", found)
	}

	records := b.dump(time.Time{})

	if len(records) != 1 || records[0].Country != "BR" || records[0].Visitor == "" {
		t.Errorf("the request must stay: %+v", records)
	}

	b.now = b.now.AddDate(0, 0, 7)
	b.Purge()

	if len(b.dump(time.Time{})) != 0 || b.Store().Usage() != 0 {
		t.Error("the request stayed longer than 7 days")
	}
}

func TestPurge_FollowsTheSettings(t *testing.T) {
	b := newBox(t)
	b.write(hit{at: b.now, ip: visitorIP}.line())
	b.Collect()
	_ = os.Remove(b.log)

	settings := b.settings
	settings.IPMode = IPOff
	b.Configure(settings)
	b.Purge()

	if found := b.contains(visitorIP); len(found) != 0 {
		t.Errorf("ip_mode off left the address in %v", found)
	}

	// The hour goes on after its archive.
	b.write(hit{at: b.now.Add(time.Minute), uri: "/late"}.line())
	b.Collect()
	b.Purge()

	if got := b.paths(); got != "/ /late" {
		t.Errorf("got %s", got)
	}

	settings.RequestDays = 1
	b.Configure(settings)
	b.now = b.now.Add(26 * time.Hour)
	b.Purge()

	if got := b.paths(); got != "" {
		t.Errorf("request_days 1 left %s", got)
	}
}

func TestPurge_CrashBetweenCopyAndDelete(t *testing.T) {
	b := newBox(t)
	b.write(hit{at: b.now, ip: visitorIP}.line())
	b.Collect()

	recent := b.Store().recentPath(b.now.Truncate(time.Hour))
	raw, _ := os.ReadFile(recent)

	b.now = b.now.Add(25 * time.Hour)
	b.Purge()

	if err := os.WriteFile(recent, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	b.Purge()

	if got := len(b.dump(time.Time{})); got != 1 {
		t.Errorf("%d records, want 1", got)
	}
}

func TestPurge_DiskLimitTakesTheOldest(t *testing.T) {
	b := newBox(t)
	store := b.Store()

	big := strings.Repeat("x", 30<<20)

	for i, path := range []string{"/old", "/new"} {
		if err := store.Append([]Record{{ID: path, Path: path, Ts: b.now.Add(time.Duration(i-2) * time.Hour), Browser: big}}); err != nil {
			t.Fatal(err)
		}
	}

	if err := store.fit(50 << 20); err != nil {
		t.Fatal(err)
	}

	files, _ := store.files()

	if len(files) != 1 || files[0].hour.Hour() != 11 {
		t.Errorf("files: %+v", files)
	}
}

func TestSalts(t *testing.T) {
	b := newBox(t)

	next := b.now.AddDate(0, 0, 1)

	same, _ := b.salts.sum(b.now, visitorIP, safari)
	b.restart()

	if again, _ := b.salts.sum(b.now, visitorIP, safari); again != same {
		t.Error("a restart must not make a new visitor")
	}

	if other, _ := b.salts.sum(next, visitorIP, safari); other == same {
		t.Error("the hash must change every day")
	}

	if glued, _ := b.salts.sum(b.now, visitorIP+safari); glued == same {
		t.Error("the parts must be separate")
	}

	if err := b.salts.expire(next.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}

	entries, _ := os.ReadDir(filepath.Join(b.Dir, "salts"))

	if len(entries) != 1 || entries[0].Name() != "2026-12-27" {
		t.Errorf("salts: %v", entries)
	}
}

func TestDump_Since(t *testing.T) {
	b := newBox(t)

	for i := range 3 {
		b.write(hit{at: b.now.Add(time.Duration(i) * 400 * time.Millisecond), uri: "/" + string(rune('a'+i))}.line())
	}

	b.Collect()

	// The poller asks with whole seconds and one second of overlap.
	if got := len(b.dump(b.now.Add(-time.Second))); got != 3 {
		t.Errorf("%d records with overlap, want 3", got)
	}

	if got := len(b.dump(b.now)); got != 2 {
		t.Errorf("%d records after the first, want 2", got)
	}

	if got := len(b.dump(b.now.Add(time.Hour))); got != 0 {
		t.Errorf("%d records from the future", got)
	}
}

func TestForget(t *testing.T) {
	b := newBox(t)

	b.write(hit{at: b.now, uri: "/a", ip: visitorIP}.line() + hit{at: b.now, uri: "/b", ip: "200.147.3.15"}.line())
	b.Collect()

	changed, err := b.Forget(visitorIP)
	if err != nil || changed != 1 {
		t.Fatalf("%d, %v", changed, err)
	}

	if found := b.contains(visitorIP); len(found) != 0 {
		t.Errorf("the address is in %v", found)
	}

	records := b.dump(time.Time{})

	if len(records) != 2 || records[0].Visitor != "" || records[1].IP != "200.147.3.15" {
		t.Errorf("records: %+v", records)
	}

	// The log still works, and nothing is read twice.
	b.write(hit{at: b.now.Add(time.Second), uri: "/c"}.line())
	b.Collect()

	if got := b.paths(); got != "/a /b /c" {
		t.Errorf("got %s", got)
	}
}

func TestClear(t *testing.T) {
	b := newBox(t)

	b.write(hit{at: b.now, uri: "/a", ip: visitorIP}.line())
	b.Collect()

	if err := b.Clear(); err != nil {
		t.Fatal(err)
	}

	b.write(hit{at: b.now.Add(time.Second), uri: "/b"}.line())
	b.Collect()

	if got := b.paths(); got != "/b" {
		t.Errorf("got %s", got)
	}
}

func TestFiles_OnlyTheControllerReads(t *testing.T) {
	b := newBox(t)
	b.write(hit{at: b.now, ip: visitorIP}.line())
	b.Collect()

	_ = filepath.WalkDir(b.Dir, func(path string, e fs.DirEntry, _ error) error {
		if info, _ := e.Info(); path != b.Dir && info.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s has mode %v", path, info.Mode())
		}

		return nil
	})
}

func TestGroupPath(t *testing.T) {
	cases := map[string]string{
		"/":                 "/",
		"/users/42":         "/users/:id",
		"/users/42/posts/7": "/users/:id/posts/:id",
		"/o/0192f0c1-2b3c-7d4e-8f50-123456789abc": "/o/:id",
		"/reset/aB3dE5fG7hI9jK1l":                 "/reset/:id",
		"/c/507f1f77bcf86cd799439011":             "/c/:id",
		"/u/ana@example.com":                      "/u/:id",
		"/blog/how-to-deploy-ruby-on-rails-8-app": "/blog/how-to-deploy-ruby-on-rails-8-app",
		"/api/v1/health":                          "/api/v1/health",
		"/wp-login.php":                           "/wp-login.php",
		"/.env":                                   "/.env",
	}

	for path, want := range cases {
		if got := groupPath(path); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
	}
}

func TestCleanPath(t *testing.T) {
	if got := cleanPath("/a?token=1#x"); got != "/a" {
		t.Errorf("got %s", got)
	}

	if got := cleanPath("/" + strings.Repeat("a", 500)); len(got) > maxPath+3 {
		t.Errorf("%d bytes", len(got))
	}
}

func TestParseAgent(t *testing.T) {
	const kit = " AppleWebKit/537.36 (KHTML, like Gecko) "

	cases := map[string]agent{
		safari: {"Safari", "iOS", "mobile"},
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64)" + kit + "Chrome/143.0.0.0 Safari/537.36":                           {"Chrome", "Windows", "desktop"},
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64)" + kit + "Chrome/143.0.0.0 Safari/537.36 Edg/143.0.0.0":             {"Edge", "Windows", "desktop"},
		"Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:146.0) Gecko/20100101 Firefox/146.0":                         {"Firefox", "macOS", "desktop"},
		"Mozilla/5.0 (Linux; Android 16; Pixel 9)" + kit + "Chrome/143.0.0.0 Mobile Safari/537.36":                     {"Chrome", "Android", "mobile"},
		"Mozilla/5.0 (Linux; Android 16; SM-X910)" + kit + "Chrome/143.0.0.0 Safari/537.36":                            {"Chrome", "Android", "tablet"},
		"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)":                                     {"Googlebot", "", "bot"},
		"Mozilla/5.0 (Linux; Android 6.0.1)" + kit + "Chrome/143.0.0.0 Mobile Safari/537.36 (compatible; bingbot/2.0)": {"bingbot", "", "bot"},
		"curl/8.9.1":             {"curl", "", "bot"},
		"python-requests/2.32":   {"Python", "", "bot"},
		"sqlmap/1.8#stable":      {"sqlmap", "", "bot"},
		"":                       {"", "", "other"},
		"something nobody knows": {"", "", "other"},
		"Go-http-client/1.1":     {"Go", "", "bot"},
	}

	for raw, want := range cases {
		if got := parseAgent(raw); got != want {
			t.Errorf("%s: %+v, want %+v", raw, got, want)
		}
	}
}

func TestParseSettings(t *testing.T) {
	got, err := ParseSettings([]byte(`{"version":3,"enabled":true,"ip_hours":1}`))
	if err != nil {
		t.Fatal(err)
	}

	if !got.Enabled || got.IPHours != 1 || got.RequestDays != 7 || !got.TrustCloudflare || got.IPMode != IPFull {
		t.Errorf("got %+v", got)
	}

	for _, raw := range []string{
		`{`, `{"ip_mode":"x"}`, `{"ip_hours":0}`, `{"ip_hours":169}`, `{"request_days":0}`, `{"request_days":15}`,
		`{"disk_limit_mb":1}`, `{"ignore_ips":["x"]}`, `{"trusted_proxies":["10.0.0.0/99"]}`,
	} {
		if _, err := ParseSettings([]byte(raw)); err == nil {
			t.Errorf("%s must be refused", raw)
		}
	}
}

func geoServer(t *testing.T, months map[string][]byte) *Geo {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := months[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)

			return
		}

		_, _ = w.Write(data)
	}))
	t.Cleanup(server.Close)

	return &Geo{Dir: t.TempDir(), URL: server.URL + "/%s"}
}

func gzipped(t *testing.T, data []byte) []byte {
	t.Helper()

	var out bytes.Buffer

	writer := gzip.NewWriter(&out)
	_, _ = writer.Write(data)
	_ = writer.Close()

	return out.Bytes()
}

func TestGeo_Refresh(t *testing.T) {
	database, err := os.ReadFile("testdata/country-2026-12.mmdb")
	if err != nil {
		t.Fatal(err)
	}

	good := gzipped(t, database)
	months := map[string][]byte{"2026-12": good}
	geo := geoServer(t, months)
	ctx := context.Background()
	december := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

	refresh := func(at time.Time) bool {
		t.Helper()

		changed, err := geo.Refresh(ctx, at)
		if err != nil {
			t.Fatal(err)
		}

		return changed
	}

	if !refresh(december) || refresh(december) {
		t.Error("one download per month")
	}

	if got := geo.Country(netip.MustParseAddr(visitorIP)); got != "BR" {
		t.Errorf("country %q", got)
	}

	january := december.AddDate(0, 0, 7)

	if refresh(january) || geo.Version() != "2026-12" {
		t.Error("before the new file exists, the old one stays")
	}

	months["2027-01"] = gzipped(t, []byte("not a database"))

	if _, err := geo.Refresh(ctx, january); err == nil || geo.Version() != "2026-12" {
		t.Errorf("a bad file replaced a good one: %v", err)
	}

	months["2027-01"] = good

	if !refresh(january) || geo.Version() != "2027-01" {
		t.Errorf("version %s", geo.Version())
	}

	geo.Prune()

	if names, _ := filepath.Glob(geo.Dir + "/*"); len(names) != 1 {
		t.Errorf("files: %v", names)
	}
}

func TestGeo_FirstMonthNotReadyYet(t *testing.T) {
	database, _ := os.ReadFile("testdata/country-2026-12.mmdb")
	geo := geoServer(t, map[string][]byte{"2026-12": gzipped(t, database)})

	changed, err := geo.Refresh(context.Background(), time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))

	if err != nil || !changed || geo.Version() != "2026-12" {
		t.Errorf("%v %v %s", changed, err, geo.Version())
	}
}
