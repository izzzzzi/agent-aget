package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/izzzzzi/agent-aget/internal/ids"
)

var (
	ErrNotFound   = errors.New("session not found")
	ErrInvalidSID = errors.New("invalid session id")
)

type Record struct {
	SID        string    `json:"sid"`
	Name       string    `json:"name,omitempty"`
	URL        string    `json:"url"`
	Title      string    `json:"title,omitempty"`
	Profile    string    `json:"profile,omitempty"`
	BrowserPID int       `json:"browser_pid"`
	DebugURL   string    `json:"debug_url"`
	TargetID   string    `json:"target_id,omitempty"`
	FrameID    string    `json:"frame_id,omitempty"`
	Headless   bool      `json:"headless"`
	Device     string    `json:"device,omitempty"`
	Clean      bool      `json:"clean,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type Registry struct {
	dir string
}

func NewRegistry(dir string) *Registry {
	return &Registry{dir: dir}
}

func (r *Registry) Save(record Record) error {
	if err := validateSID(record.SID); err != nil {
		return err
	}

	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(r.dir, 0o700); err != nil {
		return err
	}

	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	file, err := os.CreateTemp(r.dir, ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), r.path(record.SID))
}

func (r *Registry) Get(sid string) (Record, error) {
	if err := validateSID(sid); err != nil {
		return Record{}, err
	}

	data, err := os.ReadFile(r.path(sid))
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, err
	}

	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return Record{}, err
	}
	if record.SID != sid {
		return Record{}, ErrInvalidSID
	}
	return record, nil
}

func (r *Registry) List() ([]Record, error) { return r.list(false) }

// ListStrict refuses incomplete evidence when checking profile ownership.
func (r *Registry) ListStrict() ([]Record, error) { return r.list(true) }
func (r *Registry) list(strict bool) ([]Record, error) {
	entries, err := os.ReadDir(r.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	records := make([]Record, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}

		data, err := os.ReadFile(filepath.Join(r.dir, entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			// Concurrent deletion (close/gc) must not break listing.
			continue
		}
		if err != nil {
			return nil, err
		}

		var record Record
		if err := json.Unmarshal(data, &record); err != nil || !ids.ValidSessionID(record.SID) || entry.Name() != record.SID+".json" {
			if strict {
				return nil, errors.New("invalid session record: " + entry.Name())
			}
			// A single corrupt file must not break listing/gc/inspect for
			// every other session.
			continue
		}
		records = append(records, record)
	}

	sort.Slice(records, func(i, j int) bool {
		return records[i].CreatedAt.Before(records[j].CreatedAt)
	})

	return records, nil
}

func (r *Registry) Delete(sid string) error {
	if err := validateSID(sid); err != nil {
		return err
	}

	if err := os.Remove(r.path(sid)); errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	return nil
}

func (r *Registry) path(sid string) string {
	return filepath.Join(r.dir, sid+".json")
}

func validateSID(sid string) error {
	if !ids.ValidSessionID(sid) || sid != filepath.Base(sid) {
		return ErrInvalidSID
	}
	return nil
}
