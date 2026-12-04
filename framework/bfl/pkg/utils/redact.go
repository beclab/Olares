package utils

import (
	"encoding/json"
	"net/http"
	"strings"
)

const redacted = "***"

// sensitiveLogKeys are JSON keys whose values must never reach the logs:
// custom domain certificates and private keys, and cert-manager tokens.
var sensitiveLogKeys = map[string]struct{}{
	"cert":  {},
	"key":   {},
	"token": {},
}

// RedactJSON renders v as JSON for logging with sensitive values replaced.
// v may be a value to marshal or raw JSON bytes.  Sensitive keys are also
// redacted inside string values that hold JSON, such as the customDomain
// application setting.  Input that is not valid JSON is returned unchanged.
func RedactJSON(v any) string {
	var data []byte
	switch t := v.(type) {
	case []byte:
		data = t
	case string:
		data = []byte(t)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		data = b
	}

	var parsed any
	if err := json.Unmarshal(data, &parsed); err != nil {
		return string(data)
	}
	out, err := json.Marshal(redactValue(parsed))
	if err != nil {
		return ""
	}
	return string(out)
}

// RedactHeader renders HTTP headers for logging with credentials removed.
func RedactHeader(h http.Header) string {
	c := h.Clone()
	for _, name := range []string{"Authorization", "X-Authorization", "Cookie"} {
		if c.Get(name) != "" {
			c.Set(name, redacted)
		}
	}
	return ToJSON(c)
}

func redactValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if _, ok := sensitiveLogKeys[strings.ToLower(k)]; ok {
				if s, isString := val.(string); !isString || s != "" {
					t[k] = redacted
				}
				continue
			}
			t[k] = redactValue(val)
		}
		return t
	case []any:
		for i := range t {
			t[i] = redactValue(t[i])
		}
		return t
	case string:
		trimmed := strings.TrimSpace(t)
		if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
			return t
		}
		var nested any
		if err := json.Unmarshal([]byte(trimmed), &nested); err != nil {
			return t
		}
		out, err := json.Marshal(redactValue(nested))
		if err != nil {
			return t
		}
		return string(out)
	default:
		return v
	}
}
