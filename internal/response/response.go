package response

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

type OK map[string]any

type Error struct {
	OK      bool           `json:"ok"`
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func Marshal(v any) ([]byte, error) {
	body, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

func MarshalError(code, message string, details map[string]any) ([]byte, error) {
	return Marshal(Error{OK: false, Code: code, Message: message, Details: details})
}

// MarshalLimited bounds the complete JSON line, including its trailing newline.
// Zero preserves the unlimited Marshal contract.
func MarshalLimited(v any, maxBytes int) ([]byte, error) {
	if maxBytes < 0 || (maxBytes > 0 && maxBytes < 256) {
		return nil, fmt.Errorf("max-output must be zero or at least 256 bytes")
	}
	body, err := Marshal(v)
	if err != nil || maxBytes == 0 || len(body) <= maxBytes {
		return body, err
	}
	envelope := map[string]any{"output_truncated": true, "original_bytes": len(body), "preview": ""}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) == nil {
		// Keep enough information to resume a failed batch without replaying mutations.
		var failed int
		if raw := fields["failed_index"]; len(raw) > 0 && json.Unmarshal(raw, &failed) == nil {
			envelope["failed_index"] = failed
		}
		var failure struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(fields["error"], &failure) == nil && failure.Code != "" {
			envelope["code"] = failure.Code
		}
		for _, key := range []string{"ok", "sid", "code"} {
			if raw, exists := fields[key]; exists {
				var value any
				if json.Unmarshal(raw, &value) == nil {
					envelope[key] = value
				}
			}
		}
	}
	base, err := Marshal(envelope)
	if err != nil {
		return nil, err
	}
	// Escaping can expand short metadata sixfold (for example control bytes).
	// Shrink those values until the empty-preview envelope fits.
	for len(base) > maxBytes {
		largestKey, largestBytes := "", 0
		for _, key := range []string{"sid", "code", "ok"} {
			switch value := envelope[key].(type) {
			case nil, bool, float64:
				continue
			case string:
				if value == "" {
					continue
				}
			}
			encoded, err := json.Marshal(envelope[key])
			if err != nil {
				return nil, err
			}
			if len(encoded) > largestBytes {
				largestKey, largestBytes = key, len(encoded)
			}
		}
		if largestKey == "" {
			return nil, fmt.Errorf("max-output metadata exceeds byte budget")
		}
		if value, ok := envelope[largestKey].(string); ok {
			envelope[largestKey] = prefixBytes(value, len(value)/2)
		} else {
			envelope[largestKey] = "[truncated]"
		}
		base, err = Marshal(envelope)
		if err != nil {
			return nil, err
		}
	}

	// Search the encoded size rather than slicing serialized JSON. Rune-boundary
	// prefixes preserve UTF-8; JSON escaping and the newline count toward the cap.
	low, high := 0, len(body)-1
	for low < high {
		mid := low + (high-low+1)/2
		envelope["preview"] = prefixBytes(string(body[:len(body)-1]), mid)
		candidate, err := Marshal(envelope)
		if err != nil {
			return nil, err
		}
		if len(candidate) <= maxBytes {
			low = mid
		} else {
			high = mid - 1
		}
	}
	envelope["preview"] = prefixBytes(string(body[:len(body)-1]), low)
	return Marshal(envelope)
}

func prefixBytes(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	for limit > 0 && !utf8.RuneStart(value[limit]) {
		limit--
	}
	return value[:limit]
}
