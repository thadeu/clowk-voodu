package traffic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.voodu.clowk.in/internal/metrics"
)

const (
	collectEvery = 5 * time.Second
	purgeEvery   = 10 * time.Minute

	// batchLines is how many lines go to disk before the position moves.
	batchLines = 5000

	// minFreeBytes stops the collection before a full disk stops the apps.
	minFreeBytes = 1 << 30
)

// Collector moves requests from Caddy's buffer to the Store.
type Collector struct {
	// LogPath is Caddy's traffic.log. The files that Caddy rolled are next
	// to it.
	LogPath string
	Dir     string
	Hosts   metrics.HostResolver
	Geo     *Geo
	Logger  Logger
	Now     func() time.Time

	// FreeBytes is the room left on the disk of Dir. A seam for tests.
	FreeBytes func(dir string) (uint64, error)

	store *Store
	salts *Salts

	mu       sync.Mutex
	settings Settings

	// configured is false until the first Configure. The defaults must
	// not delete what the saved settings keep.
	configured bool

	health Health
}

// Health is what `vd traffic status` and the console show.
type Health struct {
	LastRequestAt *time.Time `json:"last_request_at,omitempty"`
	Paused        string     `json:"paused,omitempty"`
	Error         string     `json:"error,omitempty"`
}

// NewCollector returns a Collector over dir.
func NewCollector(dir, logPath string, hosts metrics.HostResolver, geo *Geo, logger Logger) *Collector {
	return &Collector{
		LogPath: logPath, Dir: dir, Hosts: hosts, Geo: geo, Logger: logger,
		Now:       time.Now,
		FreeBytes: freeBytes,
		store:     NewStore(dir),
		salts:     newSalts(filepath.Join(dir, "salts")),
		settings:  DefaultSettings(),
	}
}

// Store returns the files, for Dump.
func (c *Collector) Store() *Store { return c.store }

// Configure changes the settings from the next pass on.
func (c *Collector) Configure(settings Settings) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.settings, c.configured = settings, true
}

// Health returns the last state.
func (c *Collector) Health() Health {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.health
}

// Run collects until ctx ends. The purge runs even with the collection off:
// what was collected before still has to expire.
func (c *Collector) Run(ctx context.Context) {
	collect := time.NewTicker(collectEvery)
	defer collect.Stop()

	purge := time.NewTicker(purgeEvery)
	defer purge.Stop()

	c.Purge()
	c.Collect()

	for {
		select {
		case <-ctx.Done():
			return
		case <-purge.C:
			c.Purge()
		case <-collect.C:
			c.Collect()
		}
	}
}

// Purge applies the retention.
func (c *Collector) Purge() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.configured {
		return
	}

	now := c.Now()

	if err := errors.Join(c.store.Purge(now, c.settings), c.salts.expire(now)); err != nil {
		c.logf("traffic: purge: %v", err)
	}
}

// Collect reads what Caddy wrote since the last pass.
func (c *Collector) Collect() {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.settings.Enabled {
		return
	}

	c.health.Paused = ""

	if free, err := c.FreeBytes(c.Dir); err == nil && free < minFreeBytes {
		c.health.Paused = "less than 1 GB free on the disk"

		return
	}

	if r, ok := c.Hosts.(interface{ Refresh() error }); ok {
		if err := r.Refresh(); err != nil {
			c.logf("traffic: refresh hosts: %v", err)
		}
	}

	err := c.collect()
	c.health.Error = ""

	if err != nil {
		c.health.Error = err.Error()
		c.logf("traffic: collect: %v", err)
	}
}

func (c *Collector) collect() error {
	logs, err := c.logs()
	if err != nil {
		return err
	}

	at := c.position()

	for _, log := range logs[startOf(logs, at):] {
		offset := int64(0)

		if log.key == at.Key {
			offset = at.Offset
		}

		if err := c.read(log, offset); err != nil {
			return err
		}
	}

	return nil
}

// position is how far the collector read, saved in tail.json so that a
// restart neither loses nor repeats a request.
type position struct {
	Key    string `json:"key"`
	Offset int64  `json:"offset"`
}

func (c *Collector) positionPath() string { return filepath.Join(c.Dir, "tail.json") }

func (c *Collector) position() position {
	var at position

	if raw, err := os.ReadFile(c.positionPath()); err == nil {
		_ = json.Unmarshal(raw, &at)
	}

	return at
}

func (c *Collector) savePosition(at position) error {
	raw, err := json.Marshal(at)
	if err != nil {
		return err
	}

	return writeFile(c.positionPath(), raw)
}

// logFile is one of Caddy's files. Its key comes from the first line, so
// the file is still the same after Caddy renames it.
type logFile struct {
	path string
	key  string
	at   float64
}

// logs lists Caddy's files that have a line, from the oldest.
func (c *Collector) logs() ([]logFile, error) {
	base := strings.TrimSuffix(c.LogPath, ".log")

	paths, err := filepath.Glob(base + "*.log")
	if err != nil {
		return nil, err
	}

	var logs []logFile

	for _, path := range paths {
		if log, ok := identify(path); ok {
			logs = append(logs, log)
		}
	}

	sort.Slice(logs, func(i, j int) bool { return logs[i].at < logs[j].at })

	return logs, nil
}

func identify(path string) (logFile, bool) {
	file, err := os.Open(path)
	if err != nil {
		return logFile{}, false
	}

	defer file.Close()

	first, err := bufio.NewReader(io.LimitReader(file, maxLine)).ReadBytes('\n')
	if err != nil {
		return logFile{}, false
	}

	line, ok := parseLine(first)

	return logFile{path: path, key: fmt.Sprintf("%f/%f", line.Ts, line.Duration), at: line.Ts}, ok
}

// startOf is the file of the position. When it is gone, everything that is
// left was never read.
func startOf(logs []logFile, at position) int {
	for i, log := range logs {
		if log.key == at.Key {
			return i
		}
	}

	return 0
}

// read stores the lines of one file from offset on. The position moves
// after the lines are on disk: a stop in between reads them again, and the
// same line has the same id.
func (c *Collector) read(log logFile, offset int64) error {
	file, err := os.Open(log.path)
	if err != nil {
		return ignoreMissing(err)
	}

	defer file.Close()

	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return err
	}

	reader := bufio.NewReaderSize(file, 64*1024)
	enrich := &enricher{hosts: c.Hosts, countries: c.Geo, salts: c.salts}

	for {
		records, read, done, err := c.batch(reader, enrich)
		if err != nil {
			return err
		}

		if read > 0 {
			if err := c.store.Append(records); err != nil {
				return err
			}

			offset += read

			if err := c.savePosition(position{Key: log.key, Offset: offset}); err != nil {
				return err
			}
		}

		if done {
			return nil
		}
	}
}

// batch reads up to batchLines whole lines. The last line of the file may
// still be half written, and it waits for the next pass.
func (c *Collector) batch(reader *bufio.Reader, enrich *enricher) (records []Record, read int64, done bool, err error) {
	for range batchLines {
		line, err := reader.ReadBytes('\n')

		if errors.Is(err, io.EOF) {
			return records, read, true, nil
		}

		if err != nil {
			return nil, 0, false, err
		}

		read += int64(len(line))

		record, ok, err := enrich.record(bytes.TrimSpace(line), c.settings)
		if err != nil {
			return nil, 0, false, err
		}

		if ok {
			records = append(records, record)
			c.health.LastRequestAt = &record.Ts
		}
	}

	return records, read, false, nil
}

// Forget deletes one address from the store and from Caddy's buffer.
func (c *Collector) Forget(ip string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	changed, err := c.store.Forget(ip)
	if err != nil {
		return changed, err
	}

	paths, err := filepath.Glob(strings.TrimSuffix(c.LogPath, ".log") + "*.log")

	for _, path := range paths {
		err = errors.Join(err, blank(path, ip))
	}

	return changed, err
}

// blank writes over the address in a log that Caddy has open. The new text
// has the same length, so the lines that Caddy appends meanwhile are safe.
func blank(path, ip string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return ignoreMissing(err)
	}

	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		return err
	}

	target := []byte(`"client_ip":"` + ip + `"`)
	empty := []byte(`"client_ip":"` + strings.Repeat("-", len(ip)) + `"`)

	for from := 0; ; {
		i := bytes.Index(data[from:], target)
		if i < 0 {
			return nil
		}

		if _, err := file.WriteAt(empty, int64(from+i)); err != nil {
			return err
		}

		from += i + len(target)
	}
}

// Clear deletes every request. Caddy's buffer counts as read.
func (c *Collector) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	logs, err := c.logs()
	if err != nil {
		return err
	}

	if len(logs) > 0 {
		last := logs[len(logs)-1]

		info, err := os.Stat(last.path)
		if err != nil {
			return err
		}

		if err := c.savePosition(position{Key: last.key, Offset: info.Size()}); err != nil {
			return err
		}
	}

	c.health.LastRequestAt = nil

	return c.store.Clear()
}

func freeBytes(dir string) (uint64, error) {
	var stat syscall.Statfs_t

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, err
	}

	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, err
	}

	return stat.Bavail * uint64(stat.Bsize), nil
}

func (c *Collector) logf(format string, args ...any) {
	if c.Logger != nil {
		c.Logger.Printf(format, args...)
	}
}
