package overlay

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// DriftError reports owned settings changed outside the active overlay.
type DriftError struct {
	Source Source
	Fields []string
}

func (e *DriftError) Error() string {
	return fmt.Sprintf("%s overlay owned settings changed: %s", e.Source, strings.Join(e.Fields, ", "))
}

func (m *Manager) ensureNoOwnedDrift(source Source, data []byte, state *manifest, allowOriginal bool) error {
	live, err := ownedFingerprints(source, data)
	if err != nil {
		return err
	}
	if equalFingerprintMap(live, state.LastAppliedOwned) {
		return nil
	}
	if allowOriginal && equalFingerprintMap(live, state.OriginalOwnedFingerprint) {
		return nil
	}
	return &DriftError{Source: source, Fields: differingFingerprintKeys(live, state.LastAppliedOwned)}
}

func ownedFingerprints(source Source, data []byte) (map[string]string, error) {
	switch source {
	case Claude:
		_, env, err := decodeClaude(data)
		if err != nil {
			return nil, err
		}
		result := make(map[string]string, len(claudeOwnedKeys))
		for _, key := range claudeOwnedKeys {
			result[key] = ownedValueFingerprint(env[key])
		}
		return result, nil
	case Codex:
		if err := validateCodex(data); err != nil {
			return nil, err
		}
		_, root := exactCodexRoot(data)
		fields, err := directTOMLFields(root)
		if err != nil {
			return nil, err
		}
		result := make(map[string]string, len(codexOwnedFields))
		for _, key := range codexOwnedFields {
			result["otel."+key] = ownedValueFingerprint(canonicalTOMLValue(fields[key].value))
		}
		return result, nil
	default:
		return nil, fmt.Errorf("unknown overlay source %q", source)
	}
}

func ownedValueFingerprint(value []byte) string {
	marker := []byte("missing")
	if value != nil {
		marker = append([]byte("present\x00"), value...)
	}
	digest := sha256.Sum256(marker)
	return hex.EncodeToString(digest[:])
}

func equalFingerprintMap(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

func differingFingerprintKeys(left, right map[string]string) []string {
	keys := make([]string, 0)
	for key, value := range left {
		if right[key] != value {
			keys = append(keys, key)
		}
	}
	for key := range right {
		if _, exists := left[key]; !exists {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}
