package overlay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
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
	expected, err := m.expectedOwnedFingerprints(source, live, state)
	if err != nil {
		return err
	}
	if equalFingerprintMap(live, expected) {
		return nil
	}
	if allowOriginal && equalFingerprintMap(live, state.OriginalOwnedFingerprint) {
		return nil
	}
	return &DriftError{Source: source, Fields: differingFingerprintKeys(live, expected)}
}

// codexPromptKey 是唯一改过写入值的接管字段:旧版本写 true,现在写 false(见 legacyCodexAppliedValues)。
const codexPromptKey = "log_user_prompt"

// expectedOwnedFingerprints 返回漂移比对的基准。manifest 记的是旧版本写入的 log_user_prompt = true、
// 实时值已是现在的写入值时,这一项不算漂移:旧版期间用户自己关掉,与新写入值不可区分。
func (m *Manager) expectedOwnedFingerprints(source Source, live map[string]string, state *manifest) (map[string]string, error) {
	if source != Codex || !legacyCodexPromptRecorded(state) {
		return state.LastAppliedOwned, nil
	}
	applied, err := codexAppliedPromptField(m.options)
	if err != nil {
		return nil, err
	}
	key := "otel." + codexPromptKey
	if live[key] != ownedValueFingerprint(canonicalTOMLValue(applied.value)) {
		return state.LastAppliedOwned, nil
	}
	expected := maps.Clone(state.LastAppliedOwned)
	expected[key] = live[key]
	return expected, nil
}

// downgradeLegacyCodexPrompt 在漂移拦下 Enable 时单独关掉旧版本写入的 log_user_prompt = true,
// 否则用户处理漂移之前提示词会一直外流。只改这一个值,其余字节(含用户漂移)不动;
// manifest 只刷新这一个键,之后照常返回漂移。
func (m *Manager) downgradeLegacyCodexPrompt(ctx context.Context, before externalState, drift error) error {
	var driftErr *DriftError
	if !errors.As(drift, &driftErr) || before.state.Source != Codex || !legacyCodexPromptRecorded(before.state) {
		return drift
	}
	downgraded, ok, err := m.downgradedCodexPrompt(before.config.Data, before.state)
	if err != nil {
		return errors.Join(drift, err)
	}
	if !ok {
		return drift
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(drift, err)
	}
	files := stateFiles{config: before.config, manifest: before.manifest}
	write := stateWrite{config: downgraded, state: before.state, onlyOwnedKey: "otel." + codexPromptKey}
	if err := m.writeStateExpected(Codex, files, write); err != nil {
		return errors.Join(drift, err)
	}
	return drift
}

// downgradedCodexPrompt 在实时值仍是旧写入值 true 时返回只替换了这个值的文件。
// manifest 键集合异常(发布过的版本写不出)时不动,保持 fail-closed。
func (m *Manager) downgradedCodexPrompt(data []byte, state *manifest) ([]byte, bool, error) {
	key := "otel." + codexPromptKey
	live, err := ownedFingerprints(Codex, data)
	if err != nil || !sameFingerprintKeys(live, state.LastAppliedOwned) || live[key] != state.LastAppliedOwned[key] {
		return nil, false, err
	}
	target, root := exactCodexRoot(data)
	fields, err := directTOMLFields(root)
	if err != nil {
		return nil, false, err
	}
	applied, err := codexAppliedPromptField(m.options)
	if err != nil {
		return nil, false, err
	}
	field := fields[codexPromptKey]
	valueEnd := target.start + field.valueEnd
	result := append(bytes.Clone(data[:valueEnd-len(field.value)]), applied.value...)
	result = append(result, data[valueEnd:]...)
	return result, true, validateCodex(result)
}

// legacyCodexPromptRecorded 判定 manifest 记下的 log_user_prompt 是不是旧版本的写入值。
func legacyCodexPromptRecorded(state *manifest) bool {
	legacy := ownedValueFingerprint(canonicalTOMLValue(legacyCodexAppliedValues[codexPromptKey]))
	return state.LastAppliedOwned["otel."+codexPromptKey] == legacy
}

func codexAppliedPromptField(options Options) (tomlField, error) {
	_, root := exactCodexRoot(codexOverlayTable(options))
	fields, err := directTOMLFields(root)
	if err != nil {
		return tomlField{}, err
	}
	return fields[codexPromptKey], nil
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

func sameFingerprintKeys(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key := range left {
		if _, exists := right[key]; !exists {
			return false
		}
	}
	return true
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
