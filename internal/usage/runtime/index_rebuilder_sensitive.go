package runtime

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

const maxSensitiveJSONDepth = 4

func sensitiveIndexKey(key string) bool {
	normalized := strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(key))
	for _, marker := range []string{"apikey", "accesskey", "authorization", "cookie", "credential", "encryptionkey", "password", "privatekey", "secret", "signingkey", "token"} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	return normalized == "key"
}

func safeIndexText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
		return ""
	}
	if containsSensitiveIndexText(value) {
		return ""
	}
	return value
}

func containsSensitiveIndexText(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{"access_key:", "access_key=", "api_key=", "api-key=", "authorization:", "bearer ", "encryption_key:", "encryption_key=", "password=", "signing_key:", "signing_key=", "x-api-key:"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	normalized := strings.NewReplacer("-", "", "_", "", " ", "", "\"", "").Replace(lower)
	for _, marker := range []string{"apikey", "accesskey", "encryptionkey", "privatekey", "signingkey"} {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	var decoded any
	return json.Unmarshal([]byte(value), &decoded) == nil && containsSensitiveIndexValue(decoded, 0)
}

func containsSensitiveIndexValue(value any, depth int) bool {
	switch value := value.(type) {
	case map[string]any:
		for key, item := range value {
			if sensitiveIndexKey(key) || containsSensitiveIndexValue(item, depth) {
				return true
			}
		}
	case []any:
		for _, item := range value {
			if containsSensitiveIndexValue(item, depth) {
				return true
			}
		}
	case string:
		if depth >= maxSensitiveJSONDepth {
			return true
		}
		var decoded any
		return json.Unmarshal([]byte(value), &decoded) == nil && containsSensitiveIndexValue(decoded, depth+1)
	}
	return false
}
