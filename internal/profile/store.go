package profile

import (
	"encoding/json"
	"errors"
	"fmt"

	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/izzzzzi/agent-aget/internal/ids"
)

var (
	ErrNotFound    = errors.New("profile not found")
	ErrExists      = errors.New("profile already exists")
	ErrInvalidName = errors.New("invalid profile name")
)

func validateProfileName(name string) error {
	key := strings.ToLower(name)
	switch key {
	case "profiles.json", "profiles.json.pending", "profiles.json.lock":
		return ErrInvalidName
	}
	if strings.HasSuffix(key, ".cookies") || strings.HasSuffix(key, ".storage") || ids.ValidSessionID(key) {
		return ErrInvalidName
	}
	if strings.TrimRight(key, ". ") != key || strings.Contains(key, ":") {
		return ErrInvalidName
	}
	return validateStoredName(name)
}

// Keep legacy entries readable without allowing conflicting paths to be mutated.
func validateStoredName(name string) error {
	if name == "" || name == "." || name == ".." || len(name) > 64 {
		return ErrInvalidName
	}
	if name != filepath.Base(name) {
		return ErrInvalidName
	}
	if strings.ContainsAny(name, "/\\") {
		return ErrInvalidName
	}
	return nil
}

// ValidateName reports whether name is a safe profile name. Callers that build
// filesystem paths from a profile name should validate it before writing.
func ValidateName(name string) error {
	return validateProfileName(name)
}

type Record struct {
	Name            string    `json:"name"`
	CreatedAt       time.Time `json:"created_at"`
	CookiesImported bool      `json:"cookies_imported"`
	Fingerprint     string    `json:"fingerprint,omitempty"`
}

type Store struct {
	mu   sync.Mutex
	path string
}

func NewStore(metaPath string) *Store {
	return &Store{path: metaPath}
}

func (s *Store) load() ([]Record, error) {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create profiles dir: %w", err)
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read profiles: %w", err)
	}
	if len(data) == 0 {
		return nil, nil
	}
	var records []Record
	if err := json.Unmarshal(data, &records); err != nil {
		return nil, fmt.Errorf("parse profiles: %w", err)
	}
	for _, record := range records {
		if err := validateStoredName(record.Name); err != nil {
			return nil, fmt.Errorf("invalid stored profile name: %w", err)
		}
	}
	return records, nil
}

func (s *Store) save(records []Record) error {
	data, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal profiles: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create profiles dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".profiles-*")
	if err != nil {
		return fmt.Errorf("create temp: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

func (s *Store) Create(name string, cookiesImported bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := validateProfileName(name); err != nil {
		return err
	}

	release, err := s.lock()
	if err != nil {
		return err
	}
	defer release()

	records, err := s.load()
	if err != nil {
		return err
	}
	for _, r := range records {
		if strings.EqualFold(r.Name, name) {
			return ErrExists
		}
	}
	records = append(records, Record{
		Name:            name,
		CreatedAt:       time.Now().UTC(),
		CookiesImported: cookiesImported,
	})
	return s.save(records)
}

func (s *Store) List() ([]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	release, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer release()

	records, err := s.load()
	if err != nil {
		return nil, err
	}
	if records == nil {
		records = []Record{}
	}
	return records, nil
}

func (s *Store) Get(name string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validateProfileName(name); err != nil {
		return Record{}, err
	}

	release, err := s.lock()
	if err != nil {
		return Record{}, err
	}
	defer release()

	records, err := s.load()
	if err != nil {
		return Record{}, err
	}
	for _, r := range records {
		if r.Name == name {
			return r, nil
		}
	}
	return Record{}, ErrNotFound
}

func (s *Store) EnsureFingerprint(name string, generate func() string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validateProfileName(name); err != nil {
		return "", err
	}

	release, err := s.lock()
	if err != nil {
		return "", err
	}
	defer release()

	records, err := s.load()
	if err != nil {
		return "", err
	}
	for i := range records {
		if records[i].Name != name {
			continue
		}
		if records[i].Fingerprint != "" {
			return records[i].Fingerprint, nil
		}
		seed := generate()
		records[i].Fingerprint = seed
		if err := s.save(records); err != nil {
			return "", err
		}
		return seed, nil
	}
	return "", ErrNotFound
}

func (s *Store) Delete(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validateProfileName(name); err != nil {
		return err
	}

	release, err := s.lock()
	if err != nil {
		return err
	}
	defer release()

	records, err := s.load()
	if err != nil {
		return err
	}
	for _, r := range records {
		if r.Name == name {
			return s.commit(exportIntent{Name: name, Delete: true})
		}
	}
	return ErrNotFound
}

// lock serializes metadata transactions across Store instances and processes.
// The lock file is separate from the metadata replaced by atomic rename.
func (s *Store) lock() (func(), error) {
	return s.lockWith(lockFile)
}

func (s *Store) lockWith(acquire func(*os.File) error) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := acquire(file); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("lock profiles: %w", err)
	}
	release := func() { _ = unlockFile(file); _ = file.Close() }
	if filepath.Base(s.path) == "profiles.json" {
		if err := s.recoverExport(); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}
