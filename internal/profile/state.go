package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/chromedp/cdproto/network"
	"github.com/izzzzzi/agent-aget/internal/cookies"
	"github.com/izzzzzi/agent-aget/internal/state"
)

// LoadCookies reads JSON or legacy Netscape cookies saved alongside a
// profile. A missing file means the profile has no explicitly saved cookies.
func LoadCookies(profileName string) ([]*network.CookieParam, error) {
	if err := ValidateName(profileName); err != nil {
		return nil, err
	}
	cookieFile := state.ProfileCookieFile(profileName)
	data, err := ReadSidecar(cookieFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(strings.TrimSpace(string(data)), "[") {
		var parsed []*network.CookieParam
		if err := json.Unmarshal(data, &parsed); err != nil {
			return nil, fmt.Errorf("parse profile cookies: %w", err)
		}
		valid := parsed[:0]
		for _, c := range parsed {
			if c == nil || c.Name == "" {
				return nil, errors.New("invalid profile cookie")
			}
			if c.Expires != nil && time.Time(*c.Expires).Before(time.Now()) {
				continue
			}
			if c.Path == "" {
				c.Path = "/"
			}
			valid = append(valid, c)
		}
		return valid, nil
	}
	return cookies.ParseNetscape(strings.NewReader(string(data)), time.Now())
}

// Storage binds authentication data to the origin that produced it.
type Storage struct {
	Origin string            `json:"origin"`
	Data   map[string]string `json:"data"`
}

func DecodeStorage(data []byte) (*Storage, error) {
	var saved Storage
	if err := json.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("invalid profile storage; run `aget profile save NAME -s SID` to save it again: %w", err)
	}
	parsed, err := url.Parse(saved.Origin)
	if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || saved.Data == nil {
		return nil, errors.New("profile storage has no valid origin; run `aget profile save NAME -s SID` to save it again")
	}
	return &saved, nil
}

func LoadStorage(profileName string) (*Storage, error) {
	if err := ValidateName(profileName); err != nil {
		return nil, err
	}
	data, err := ReadSidecar(state.ProfileStorageFile(profileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return DecodeStorage(data)
}

// SeedCookies stores parsed cookies alongside the profile metadata.
// JSON preserves domainless cookies until open can bind them to a target URL.
// Legacy Netscape files remain readable.
func SeedCookies(name, cookieInput string) error {
	if err := ValidateName(name); err != nil {
		return err
	}
	parsed, err := cookies.ParseCookies(cookieInput)
	if err != nil {
		return fmt.Errorf("parse cookies: %w", err)
	}
	if len(parsed) == 0 {
		return fmt.Errorf("0 valid cookies parsed from input")
	}

	// JSON preserves domainless inline cookies until the target URL is known.
	for _, c := range parsed {
		if c.Path == "" {
			c.Path = "/"
		}
	}
	data, err := json.Marshal(parsed)
	if err != nil {
		return fmt.Errorf("encode cookies: %w", err)
	}

	return NewStore(state.ProfileMetaPath()).SaveExport(name, data, nil, true)
}
