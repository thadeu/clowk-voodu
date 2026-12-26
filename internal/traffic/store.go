package traffic

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Store is the NDJSON on disk. Each file is one UTC hour.
type Store struct {
	dir string
	mu  sync.Mutex
}

// NewStore returns the store of dir. It writes nothing until the first
// record.
func NewStore(dir string) *Store { return &Store{dir: dir} }

const (
	hourLayout = "2006-01-02T15"
	recentExt  = ".ndjson"
	oldExt     = ".ndjson.gz"
	maxLine    = 1 << 20
)

func (s *Store) recentDir() string { return filepath.Join(s.dir, "recent") }
func (s *Store) oldDir() string    { return filepath.Join(s.dir, "requests") }

func (s *Store) recentPath(hour time.Time) string {
	return filepath.Join(s.recentDir(), hour.Format(hourLayout)+recentExt)
}

func (s *Store) oldPath(hour time.Time) string {
	return filepath.Join(s.oldDir(), hour.Format(hourLayout)+oldExt)
}

// Append writes the records to the file of their hour.
func (s *Store) Append(records []Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	hours := map[time.Time]*bytes.Buffer{}

	for _, record := range records {
		hour := record.Ts.UTC().Truncate(time.Hour)

		if hours[hour] == nil {
			hours[hour] = &bytes.Buffer{}
		}

		// Encode ends with a newline.
		if err := json.NewEncoder(hours[hour]).Encode(record); err != nil {
			return err
		}
	}

	for hour, lines := range hours {
		if err := s.appendHour(hour, lines.Bytes()); err != nil {
			return err
		}
	}

	return nil
}

func (s *Store) appendHour(hour time.Time, lines []byte) error {
	if err := os.MkdirAll(s.recentDir(), 0o700); err != nil {
		return err
	}

	file, err := os.OpenFile(s.recentPath(hour), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}

	if cut, err := endsInHalfLine(file); err != nil {
		return errors.Join(err, file.Close())
	} else if cut {
		lines = append([]byte("\n"), lines...)
	}

	_, err = file.Write(lines)

	return errors.Join(err, file.Close())
}

// endsInHalfLine is true after a crash in the middle of a write. The next
// line would be glued to the half one, and both would be lost.
func endsInHalfLine(file *os.File) (bool, error) {
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return false, err
	}

	last := make([]byte, 1)

	if _, err := file.ReadAt(last, info.Size()-1); err != nil {
		return false, err
	}

	return last[0] != '\n', nil
}

// hourFile is one file of the store.
type hourFile struct {
	hour   time.Time
	path   string
	recent bool
	size   int64
}

// files lists the store from the oldest hour to the newest. An hour can
// have both files for a while. See archive.
func (s *Store) files() ([]hourFile, error) {
	recent, err := listHours(s.recentDir(), recentExt, true)
	if err != nil {
		return nil, err
	}

	old, err := listHours(s.oldDir(), oldExt, false)
	if err != nil {
		return nil, err
	}

	all := append(old, recent...)

	sort.SliceStable(all, func(i, j int) bool { return all[i].hour.Before(all[j].hour) })

	return all, nil
}

func listHours(dir, ext string, recent bool) ([]hourFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, ignoreMissing(err)
	}

	var files []hourFile

	for _, e := range entries {
		hour, err := time.Parse(hourLayout+ext, e.Name())
		if err != nil {
			continue
		}

		info, err := e.Info()
		if err != nil {
			continue
		}

		files = append(files, hourFile{
			hour: hour, path: filepath.Join(dir, e.Name()), recent: recent, size: info.Size(),
		})
	}

	return files, nil
}

// Dump writes the records newer than since, oldest hour first, one JSON
// object per line. An unreadable file is skipped, as in /metrics/dump.
func (s *Store) Dump(w io.Writer, since time.Time) error {
	files, err := s.files()
	if err != nil {
		return err
	}

	out := bufio.NewWriterSize(w, 64*1024)

	for _, file := range files {
		if !file.hour.Add(time.Hour).After(since) {
			continue
		}

		var failed error

		write := func(line []byte) error {
			if !newerThan(line, since) {
				return nil
			}

			_, failed = out.Write(append(line, '\n'))

			return failed
		}

		// The purge may have archived the hour since the listing.
		if err := eachLine(file.path, write); errors.Is(err, fs.ErrNotExist) && file.recent {
			_ = eachLine(s.oldPath(file.hour), write)
		}

		if failed != nil {
			return failed
		}
	}

	return out.Flush()
}

func newerThan(line []byte, since time.Time) bool {
	var record struct {
		Ts time.Time `json:"ts"`
	}

	return json.Unmarshal(line, &record) == nil && record.Ts.After(since)
}

// eachLine reads a file of the store, compressed or not.
func eachLine(path string, visit func(line []byte) error) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}

	defer file.Close()

	var reader io.Reader = file

	if strings.HasSuffix(path, ".gz") {
		unzipped, err := gzip.NewReader(file)
		if err != nil {
			return err
		}

		reader = unzipped
	}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 4096), maxLine)

	for scanner.Scan() {
		if len(scanner.Bytes()) == 0 {
			continue
		}

		if err := visit(bytes.Clone(scanner.Bytes())); err != nil {
			return err
		}
	}

	return scanner.Err()
}

// Purge applies the settings to the files: addresses older than IPHours
// go, then whole hours older than RequestDays, then the oldest hours above
// the disk limit.
func (s *Store) Purge(now time.Time, settings Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	files, err := s.files()
	if err != nil {
		return err
	}

	// The hour starts at its oldest request, so no address stays longer
	// than promised.
	addresses := now.Add(-time.Duration(settings.IPHours) * time.Hour)
	requests := now.AddDate(0, 0, -settings.RequestDays)

	if settings.IPMode == IPOff {
		addresses = now
	}

	for _, file := range files {
		switch {
		case file.hour.Before(requests):
			err = errors.Join(err, s.remove(file.hour))
		case file.recent && !file.hour.After(addresses):
			err = errors.Join(err, s.archive(file))
		}
	}

	return errors.Join(err, s.fit(int64(settings.DiskLimitMB)<<20))
}

// archive moves an hour to its compressed file, without the addresses.
//
// The compressed file may exist: a stop between the copy and the delete,
// or requests that arrived late because the controller was down. So it
// joins both by id, and doing it twice changes nothing.
func (s *Store) archive(file hourFile) error {
	var compressed bytes.Buffer

	writer := gzip.NewWriter(&compressed)
	seen := map[string]bool{}

	keep := func(line []byte) error {
		var record Record

		if json.Unmarshal(line, &record) != nil || seen[record.ID] {
			return nil
		}

		seen[record.ID] = true
		record.IP = ""

		return json.NewEncoder(writer).Encode(record)
	}

	for _, path := range []string{s.oldPath(file.hour), file.path} {
		if err := ignoreMissing(eachLine(path, keep)); err != nil {
			return fmt.Errorf("archive %s: %w", filepath.Base(path), err)
		}
	}

	if err := writer.Close(); err != nil {
		return err
	}

	if err := writeFile(s.oldPath(file.hour), compressed.Bytes()); err != nil {
		return err
	}

	return ignoreMissing(os.Remove(file.path))
}

// fit deletes the oldest hours until the store has at most limit bytes.
func (s *Store) fit(limit int64) error {
	files, err := s.files()
	if err != nil {
		return err
	}

	total := sizeOf(files)

	for _, file := range files {
		if total <= limit {
			return nil
		}

		if err := os.Remove(file.path); err != nil {
			return err
		}

		total -= file.size
	}

	return nil
}

func sizeOf(files []hourFile) int64 {
	var total int64

	for _, file := range files {
		total += file.size
	}

	return total
}

func (s *Store) remove(hour time.Time) error {
	return errors.Join(
		ignoreMissing(os.Remove(s.recentPath(hour))),
		ignoreMissing(os.Remove(s.oldPath(hour))),
	)
}

// Forget deletes what ties the requests of one address to it: the address
// and the visitor hash, which today's salt could still match. The request
// stays in the totals. It returns how many requests it changed.
func (s *Store) Forget(ip string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	files, err := listHours(s.recentDir(), recentExt, true)
	if err != nil {
		return 0, err
	}

	total := 0

	for _, file := range files {
		changed, err := forgetIn(file.path, ip)
		if err != nil {
			return total, err
		}

		total += changed
	}

	return total, nil
}

func forgetIn(path, ip string) (int, error) {
	var (
		lines   bytes.Buffer
		changed int
	)

	err := eachLine(path, func(line []byte) error {
		var record Record

		if json.Unmarshal(line, &record) == nil && record.IP == ip {
			record.IP, record.Visitor = "", ""
			changed++

			return json.NewEncoder(&lines).Encode(record)
		}

		lines.Write(append(line, '\n'))

		return nil
	})
	if err != nil || changed == 0 {
		return 0, err
	}

	return changed, writeFile(path, lines.Bytes())
}

// Clear deletes every request.
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return errors.Join(os.RemoveAll(s.recentDir()), os.RemoveAll(s.oldDir()))
}

// Usage is the number of bytes on disk.
func (s *Store) Usage() int64 {
	files, _ := s.files()

	return sizeOf(files)
}
