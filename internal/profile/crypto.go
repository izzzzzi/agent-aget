package profile

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

const envelopeMagic = "aget-profile-aes256gcm"

var aad = []byte("aget-profile-aes256gcm:v1")

type envelope struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	Nonce   []byte `json:"nonce"`
	Data    []byte `json:"data"`
}

func encryptionKey(required bool) ([]byte, error) {
	s := os.Getenv("AGET_ENCRYPTION_KEY")
	if s == "" && !required {
		return nil, nil
	}
	key, err := hex.DecodeString(s)
	if err != nil || len(key) != 32 {
		return nil, errors.New("AGET_ENCRYPTION_KEY must contain 64 hexadecimal characters")
	}
	return key, nil
}
func encodeSidecar(data []byte) ([]byte, error) {
	key, err := encryptionKey(false)
	if err != nil {
		return nil, err
	}
	if key == nil {
		return data, nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	return json.Marshal(envelope{envelopeMagic, 1, nonce, gcm.Seal(nil, nonce, data, aad)})
}

// ReadSidecar accepts legacy plaintext; encrypted envelopes never fall back.
func ReadSidecar(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var marker map[string]json.RawMessage
	parseErr := json.Unmarshal(data, &marker)
	if parseErr != nil && bytes.Contains(data, []byte(envelopeMagic)) {
		return nil, errors.New("invalid encrypted profile envelope")
	}
	if marker["format"] == nil && marker["nonce"] == nil && marker["data"] == nil {
		return data, nil
	} // storage plaintext contains data, distinguish by origin
	if marker["origin"] != nil && marker["format"] == nil && marker["nonce"] == nil {
		return data, nil
	}
	var e envelope
	if json.Unmarshal(data, &e) != nil || e.Format != envelopeMagic || e.Version != 1 {
		return nil, errors.New("invalid encrypted profile envelope")
	}
	key, err := encryptionKey(true)
	if err != nil {
		return nil, err
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	if len(e.Nonce) != gcm.NonceSize() {
		return nil, errors.New("invalid encrypted profile envelope")
	}
	plain, err := gcm.Open(nil, e.Nonce, e.Data, aad)
	if err != nil {
		return nil, errors.New("encrypted profile authentication failed; check AGET_ENCRYPTION_KEY")
	}
	return plain, nil
}

// WritePrivate atomically replaces a regular file with private permissions.
func WritePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	for parent := filepath.Dir(abs); ; parent = filepath.Dir(parent) {
		if info, err := os.Lstat(parent); err == nil && info.Mode()&os.ModeSymlink != 0 {
			if runtime.GOOS != "darwin" || (parent != "/var" && parent != "/tmp") {
				return errors.New("symlink parent paths are not allowed")
			}
		}
		if parent == filepath.Dir(parent) {
			break
		}
	}
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return errors.New("destination must be a regular file")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".aget-private-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// LockState shares the existing cross-process private lock implementation.
func LockState(path string) (func(), error) { return NewStore(path).lock() }

// EncryptSidecars migrates exported authentication state under the metadata lock.
func (s *Store) EncryptSidecars(name string, paths ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ValidateName(name); err != nil {
		return err
	}
	metaDir, err := filepath.Abs(filepath.Dir(s.path))
	if err != nil {
		return err
	}
	for _, p := range paths {
		dir, err := filepath.Abs(filepath.Dir(p))
		if err != nil {
			return err
		}
		if dir != metaDir {
			return errors.New("profile sidecars must share the metadata directory")
		}
	}
	if _, err := encryptionKey(true); err != nil {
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
	found := false
	for _, r := range records {
		if r.Name == name {
			found = true
		}
	}
	if !found {
		return ErrNotFound
	}
	encoded := make(map[string][]byte)
	for _, path := range paths {
		data, err := ReadSidecar(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		encoded[path], err = encodeSidecar(data)
		if err != nil {
			return err
		}
	}
	for path, data := range encoded {
		if err := WritePrivate(path, data); err != nil {
			return err
		}
	}
	return nil
}
