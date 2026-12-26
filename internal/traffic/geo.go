package traffic

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/oschwald/maxminddb-golang/v2"
)

// DefaultGeoURL is DB-IP Lite, free under CC BY 4.0. The console shows the
// link that the licence asks for. %s is the month.
const DefaultGeoURL = "https://download.db-ip.com/free/dbip-country-lite-%s.mmdb.gz"

const (
	geoMonth = "2006-01"

	// maxGeoBytes stops a wrong file from filling the disk. The real one
	// has about 8 MB.
	maxGeoBytes = 100 << 20
)

// Geo is the country database. Caddy reads the same file for the country
// rules of the firewall, so its name has the month: see CountryDB in
// voodu-caddy.
type Geo struct {
	Dir    string
	URL    string
	Client *http.Client

	mu      sync.RWMutex
	reader  *maxminddb.Reader
	version string
}

// Country returns the ISO code of ip, or "" when it is not known.
func (g *Geo) Country(ip netip.Addr) string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	if g.reader == nil {
		return ""
	}

	return countryOf(g.reader, ip)
}

func countryOf(reader *maxminddb.Reader, ip netip.Addr) string {
	var code string

	if reader.Lookup(ip).DecodePath(&code, "country", "iso_code") != nil {
		return ""
	}

	return code
}

// Version is the month of the database in use, or "".
func (g *Geo) Version() string {
	g.mu.RLock()
	defer g.mu.RUnlock()

	return g.version
}

// Open uses the newest file of the directory. No file is not an error.
func (g *Geo) Open() error {
	names, err := filepath.Glob(filepath.Join(g.Dir, "country-*.mmdb"))
	if err != nil || len(names) == 0 {
		return err
	}

	sort.Strings(names)
	newest := names[len(names)-1]

	reader, err := maxminddb.Open(newest)
	if err != nil {
		return fmt.Errorf("country database: %w", err)
	}

	version := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(newest), "country-"), ".mmdb")

	g.mu.Lock()
	defer g.mu.Unlock()

	// The lookups hold the read lock, so nobody uses the old one here.
	if g.reader != nil {
		_ = g.reader.Close()
	}

	g.reader, g.version = reader, version

	return nil
}

// Refresh downloads the file of the month when it is missing. changed says
// that Caddy must load its config again. In the first days of a month the
// new file may not exist yet, and the old one stays.
func (g *Geo) Refresh(ctx context.Context, now time.Time) (changed bool, err error) {
	month := now.UTC().Format(geoMonth)

	if g.Version() >= month {
		return false, nil
	}

	err = g.download(ctx, month)

	if errors.Is(err, errNoGeoFile) {
		month = now.UTC().AddDate(0, 0, -now.UTC().Day()).Format(geoMonth)

		if g.Version() >= month {
			return false, nil
		}

		err = g.download(ctx, month)
	}

	if err != nil {
		return false, err
	}

	return true, g.Open()
}

var errNoGeoFile = errors.New("country database: no file for this month")

func (g *Geo) download(ctx context.Context, month string) error {
	url := g.URL

	if url == "" {
		url = DefaultGeoURL
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(url, month), nil)
	if err != nil {
		return err
	}

	client := g.Client

	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("country database: %w", err)
	}

	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return errNoGeoFile
	}

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("country database: %s", resp.Status)
	}

	return g.install(resp.Body, month)
}

// install checks the file before it takes the place of the old one. Caddy
// refuses its whole config over a bad database.
func (g *Geo) install(body io.Reader, month string) error {
	unzipped, err := gzip.NewReader(body)
	if err != nil {
		return fmt.Errorf("country database: %w", err)
	}

	data, err := io.ReadAll(io.LimitReader(unzipped, maxGeoBytes+1))
	if err != nil {
		return fmt.Errorf("country database: %w", err)
	}

	if len(data) > maxGeoBytes {
		return fmt.Errorf("country database: more than %d bytes", maxGeoBytes)
	}

	reader, err := maxminddb.OpenBytes(data)
	if err != nil {
		return fmt.Errorf("country database: %w", err)
	}

	if got := countryOf(reader, netip.MustParseAddr("8.8.8.8")); got != "US" {
		return fmt.Errorf("country database: 8.8.8.8 is in %q, want US", got)
	}

	if err := os.MkdirAll(g.Dir, 0o755); err != nil {
		return err
	}

	path := filepath.Join(g.Dir, "country-"+month+".mmdb")

	if err := os.WriteFile(path+".tmp", data, 0o644); err != nil {
		return err
	}

	return os.Rename(path+".tmp", path)
}

// Prune deletes the databases that are not in use. Call it after Caddy
// loaded the new one.
func (g *Geo) Prune() {
	names, _ := filepath.Glob(filepath.Join(g.Dir, "country-*.mmdb"))

	for _, name := range names {
		if filepath.Base(name) != "country-"+g.Version()+".mmdb" {
			_ = os.Remove(name)
		}
	}
}
