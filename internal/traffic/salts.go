package traffic

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Salts keeps one random secret per day. A visitor is the HMAC of the
// address and the User-Agent with it, so the same person is one visitor
// during a day and nobody knows who after the secret is gone.
//
// Without a secret the hash would protect nothing: there are only four
// billion IPv4 addresses, and trying them all takes minutes.
type Salts struct {
	dir   string
	cache map[string][]byte
}

func newSalts(dir string) *Salts { return &Salts{dir: dir, cache: map[string][]byte{}} }

const saltLayout = "2006-01-02"

// sum is the first 16 hex digits of the HMAC of the parts for that day.
func (s *Salts) sum(at time.Time, parts ...string) (string, error) {
	salt, err := s.of(at)
	if err != nil {
		return "", err
	}

	mac := hmac.New(sha256.New, salt)

	for _, part := range parts {
		mac.Write([]byte(part))
		mac.Write([]byte{0})
	}

	return hex.EncodeToString(mac.Sum(nil)[:8]), nil
}

// of reads the day's secret, or makes it. It is on disk so that a restart
// does not count everybody again.
func (s *Salts) of(at time.Time) ([]byte, error) {
	day := at.UTC().Format(saltLayout)

	if salt := s.cache[day]; salt != nil {
		return salt, nil
	}

	path := filepath.Join(s.dir, day)

	salt, err := os.ReadFile(path)

	if errors.Is(err, fs.ErrNotExist) || err == nil && len(salt) != 32 {
		salt = make([]byte, 32)

		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}

		err = writeFile(path, salt)
	}

	if err != nil {
		return nil, err
	}

	s.cache[day] = salt

	return salt, nil
}

// expire destroys the secrets of the days before yesterday. Yesterday's
// stays because its addresses are still here for one day.
func (s *Salts) expire(now time.Time) error {
	oldest := now.UTC().AddDate(0, 0, -1).Format(saltLayout)

	for day := range s.cache {
		if day < oldest {
			delete(s.cache, day)
		}
	}

	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return ignoreMissing(err)
	}

	for _, e := range entries {
		if e.Name() < oldest {
			err = errors.Join(err, ignoreMissing(os.Remove(filepath.Join(s.dir, e.Name()))))
		}
	}

	return err
}

func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	return err
}

// writeFile replaces path in one step, readable only by the controller.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}

	tmp := path + ".tmp"

	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}
