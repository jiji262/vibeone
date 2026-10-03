package overlay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
)

const manifestVersion = 3

type manifest struct {
	Version                  int               `json:"version"`
	Source                   Source            `json:"source"`
	Active                   bool              `json:"active"`
	Suspended                bool              `json:"suspended,omitempty"`
	Conflicts                []string          `json:"conflicts,omitempty"`
	OriginalExists           bool              `json:"original_exists"`
	OriginalBytes            []byte            `json:"original_bytes,omitempty"`
	OriginalFingerprint      string            `json:"original_fingerprint"`
	OriginalOwned            json.RawMessage   `json:"original_owned"`
	OriginalOwnedFingerprint map[string]string `json:"original_owned_fingerprint,omitempty"`
	LastAppliedOwned         map[string]string `json:"last_applied_owned,omitempty"`
	OverlayFingerprint       string            `json:"overlay_fingerprint"`
}

type stateWrite struct {
	config []byte
	state  *manifest
	// onlyOwnedKey 非空时只刷新 LastAppliedOwned 的这一个键:文件里还留着用户漂移时,
	// 全量重算会把漂移吸收成「我们的」。
	onlyOwnedKey string
}

func newManifest(source Source, original fileSnapshot, owned json.RawMessage) *manifest {
	return &manifest{
		Version:             manifestVersion,
		Source:              source,
		Active:              true,
		OriginalExists:      original.Exists,
		OriginalBytes:       bytes.Clone(original.Data),
		OriginalFingerprint: fingerprint(original.Data),
		OriginalOwned:       bytes.Clone(owned),
	}
}

func newConflictManifest(source Source, conflicts []string) *manifest {
	return &manifest{Version: manifestVersion, Source: source, Conflicts: append([]string(nil), conflicts...)}
}

func encodeManifest(state *manifest) ([]byte, error) {
	encoded, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode overlay manifest: %w", err)
	}
	return append(encoded, '\n'), nil
}

func (m *Manager) loadManifest(source Source) (*manifest, error) {
	return m.loadManifestContext(context.Background(), source)
}

func (m *Manager) loadManifestContext(ctx context.Context, source Source) (*manifest, error) {
	path := m.manifestPath(source)
	if path == "" {
		return nil, fmt.Errorf("unknown overlay source %q", source)
	}
	data, exists, err := readOptionalContext(ctx, path, overlayManifestReadLimit)
	if err != nil {
		return nil, fmt.Errorf("read overlay manifest: %w", err)
	}
	if !exists {
		return nil, nil
	}
	return decodeManifestSnapshot(source, fileSnapshot{Exists: true, Data: data})
}

func decodeManifestSnapshot(source Source, snapshot fileSnapshot) (*manifest, error) {
	if !snapshot.Exists {
		return nil, nil
	}
	var state manifest
	if err := json.Unmarshal(snapshot.Data, &state); err != nil {
		return nil, fmt.Errorf("decode overlay manifest: %w", err)
	}
	if state.Version != manifestVersion || state.Source != source {
		return nil, fmt.Errorf("overlay manifest does not match source %q", source)
	}
	if state.Active && fingerprint(state.OriginalBytes) != state.OriginalFingerprint {
		return nil, fmt.Errorf("overlay manifest original fingerprint mismatch")
	}
	return &state, nil
}

func (m *Manager) writeStateExpected(source Source, before stateFiles, write stateWrite) error {
	applied, err := ownedFingerprints(source, write.config)
	if err != nil {
		return err
	}
	if write.onlyOwnedKey != "" {
		refreshed := make(map[string]string, len(write.state.LastAppliedOwned))
		maps.Copy(refreshed, write.state.LastAppliedOwned)
		refreshed[write.onlyOwnedKey] = applied[write.onlyOwnedKey]
		applied = refreshed
	}
	write.state.LastAppliedOwned = applied
	encoded, err := encodeManifest(write.state)
	if err != nil {
		return err
	}
	if err := requireOverlaySize("manifest", encoded, overlayManifestReadLimit); err != nil {
		return err
	}
	if err := requireOverlaySize("config", write.config, overlayManagedConfigReadLimit); err != nil {
		return err
	}
	after := stateFiles{
		config:   fileSnapshot{Exists: true, Data: bytes.Clone(write.config)},
		manifest: fileSnapshot{Exists: true, Data: encoded},
	}
	return m.commitStateExpected(source, before, after)
}

func (m *Manager) disableTarget(source Source, current []byte, state *manifest) ([]byte, bool, []string, error) {
	if fingerprint(current) == state.OriginalFingerprint {
		return bytes.Clone(current), state.OriginalExists, nil, nil
	}
	if fingerprint(current) == state.OverlayFingerprint {
		return bytes.Clone(state.OriginalBytes), state.OriginalExists, nil, nil
	}
	restored, conflicts, err := m.restore(source, current, state.OriginalOwned)
	if err != nil {
		return nil, false, nil, err
	}
	return restored, true, conflicts, nil
}

func fingerprint(data []byte) string {
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:])
}
