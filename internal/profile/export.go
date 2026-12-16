package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A private intent file lets the next metadata lock holder finish an interrupted
// export. Sidecars are encoded before journaling and metadata is published last.
type exportIntent struct {
	Name    string
	Cookies []byte
	Storage []byte
	Delete  bool
}

func (s *Store) SaveExport(name string, cookies, storage []byte, createOnly bool) error {
	if err := ValidateName(name); err != nil {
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
		if strings.EqualFold(name, r.Name) && (createOnly || name != r.Name) {
			return ErrExists
		}
	}
	dir := filepath.Dir(s.path)
	for _, ext := range []string{".cookies", ".storage"} {
		path := filepath.Join(dir, name+ext)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("invalid profile export destination")
		}
		if _, err = ReadSidecar(path); err != nil {
			return err
		}
	}
	intent := exportIntent{Name: name}
	if intent.Cookies, err = encodeSidecar(cookies); err != nil {
		return err
	}
	if storage != nil {
		if intent.Storage, err = encodeSidecar(storage); err != nil {
			return err
		}
	}
	return s.commit(intent)
}

func (s *Store) commit(intent exportIntent) error {
	data, err := json.Marshal(intent)
	if err != nil {
		return err
	}
	if err = WritePrivate(s.path+".pending", data); err != nil {
		return err
	}
	return s.recoverExport()
}

func (s *Store) recoverExport() error {
	path := s.path + ".pending"
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var intent exportIntent
	if json.Unmarshal(data, &intent) != nil || ValidateName(intent.Name) != nil || (!intent.Delete && len(intent.Cookies) == 0) {
		return errors.New("invalid pending profile operation")
	}
	records, err := s.load()
	if err != nil {
		return err
	}
	base := filepath.Join(filepath.Dir(s.path), intent.Name)
	index := -1
	for i, r := range records {
		if r.Name == intent.Name {
			index = i
			break
		}
	}
	if intent.Delete {
		if index >= 0 {
			if err = os.RemoveAll(base); err != nil {
				return err
			}
			records = append(records[:index], records[index+1:]...)
		}
	} else if index < 0 {
		records = append(records, Record{Name: intent.Name, CreatedAt: time.Now().UTC(), CookiesImported: true})
	} else {
		records[index].CookiesImported = true
	}
	for ext, value := range map[string][]byte{".cookies": intent.Cookies, ".storage": intent.Storage} {
		if intent.Delete || value == nil {
			err = os.Remove(base + ext)
			if os.IsNotExist(err) {
				continue
			}
		} else {
			err = WritePrivate(base+ext, value)
		}
		if err != nil {
			return fmt.Errorf("pending profile export: %w", err)
		}
	}
	if err = s.save(records); err != nil {
		return err
	}
	return os.Remove(path)
}
