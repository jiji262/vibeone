package overlay

import (
	"context"
	"fmt"
	"os"
)

const (
	overlayConfigReadLimit        = 8 << 20
	overlayConfigExpansionLimit   = 64 << 10
	overlayManagedConfigReadLimit = overlayConfigReadLimit + overlayConfigExpansionLimit
	overlayManifestReadLimit      = 33 << 20
	overlayTransactionReadLimit   = 128 << 20
)

type snapshotVersion struct {
	info    os.FileInfo
	size    int64
	mode    os.FileMode
	modTime int64
}

type journalDriftError struct {
	path string
}

func (e *journalDriftError) Error() string {
	return fmt.Sprintf("overlay journal drift at %s: external edit requires manual reconciliation", e.path)
}

func snapshotPath(path string) (fileSnapshot, error) {
	return snapshotPathContext(context.Background(), path, overlayConfigReadLimit)
}

func snapshotPathContext(ctx context.Context, path string, limit int64) (fileSnapshot, error) {
	if ctx == nil {
		return fileSnapshot{}, fmt.Errorf("overlay snapshot context is required")
	}
	if path == "" {
		return fileSnapshot{}, fmt.Errorf("overlay path is empty")
	}
	if err := ctx.Err(); err != nil {
		return fileSnapshot{}, err
	}
	file, err := openOverlayFile(path)
	if os.IsNotExist(err) {
		return fileSnapshot{}, nil
	}
	if err != nil {
		return fileSnapshot{}, err
	}
	defer file.Close()
	before, err := file.Stat()
	if err != nil {
		return fileSnapshot{}, err
	}
	data, err := readOverlayBounded(ctx, file, overlayReadBounds{size: before.Size(), limit: limit})
	if err != nil {
		return fileSnapshot{}, err
	}
	after, err := file.Stat()
	if err != nil {
		return fileSnapshot{}, err
	}
	if !sameFileInfo(before, after) {
		return fileSnapshot{}, journalDrift(path)
	}
	if err := verifySnapshotName(path, after); err != nil {
		return fileSnapshot{}, err
	}
	return fileSnapshot{Exists: true, Data: data, version: newSnapshotVersion(after)}, nil
}

func (m *Manager) snapshotManagedPath(ctx context.Context, path string) (fileSnapshot, error) {
	return snapshotPathContext(ctx, path, m.readLimit(path))
}

func (m *Manager) snapshot(path string) (fileSnapshot, error) {
	return m.snapshotManagedPath(context.Background(), path)
}

func (m *Manager) readLimit(path string) int64 {
	for _, source := range []Source{Claude, Codex} {
		if samePath(path, m.configPath(source)) {
			return overlayManagedConfigReadLimit
		}
		if samePath(path, m.manifestPath(source)) {
			return overlayManifestReadLimit
		}
		if samePath(path, m.journalPath(source)) {
			return overlayTransactionReadLimit
		}
	}
	return overlayConfigReadLimit
}

func verifySnapshotName(path string, expected os.FileInfo) error {
	current, err := openOverlayFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return journalDrift(path)
		}
		return err
	}
	defer current.Close()
	info, err := current.Stat()
	if err != nil {
		return err
	}
	if !sameFileInfo(expected, info) {
		return journalDrift(path)
	}
	return nil
}

func newSnapshotVersion(info os.FileInfo) snapshotVersion {
	return snapshotVersion{info: info, size: info.Size(), mode: info.Mode(), modTime: info.ModTime().UnixNano()}
}

func sameFileInfo(left, right os.FileInfo) bool {
	return os.SameFile(left, right) && left.Size() == right.Size() && left.Mode() == right.Mode() &&
		left.ModTime().UnixNano() == right.ModTime().UnixNano()
}

func snapshotMatches(current, expected fileSnapshot) bool {
	if !equalSnapshot(current, expected) {
		return false
	}
	if !expected.Exists || expected.version.info == nil {
		return true
	}
	return current.version.info != nil && os.SameFile(current.version.info, expected.version.info) &&
		current.version.size == expected.version.size && current.version.mode == expected.version.mode &&
		current.version.modTime == expected.version.modTime
}

func (m *Manager) replaceSnapshotCAS(request snapshotCASRequest) error {
	recovered, err := m.recoverSnapshotClaim(request.path, request.target, request.alternate)
	if err != nil {
		return err
	}
	request.live = recovered
	if snapshotMatches(request.live, request.target) {
		return nil
	}
	if !snapshotMatches(request.live, request.alternate) {
		return journalDrift(request.path)
	}
	verify := func() error {
		if m.beforeCAS != nil {
			m.beforeCAS(request.path)
		}
		if m.casError != nil {
			if err := m.casError(request.path); err != nil {
				return err
			}
		}
		verified, err := m.snapshot(request.path)
		if err != nil {
			return err
		}
		if !snapshotMatches(verified, request.live) {
			return journalDrift(request.path)
		}
		if m.afterCAS != nil {
			m.afterCAS(request.path)
		}
		return nil
	}
	replace := snapshotReplaceRequest{
		path: request.path, target: request.target, expected: request.live,
		limit: m.readLimit(request.path), verify: verify,
	}
	if err := replaceOptionalVerified(replace); err != nil {
		return err
	}
	applied, err := m.snapshot(request.path)
	if err != nil {
		return err
	}
	if !equalSnapshot(applied, request.target) {
		return journalDrift(request.path)
	}
	return nil
}

func (m *Manager) captureJournalState(source Source, expected stateFiles) (stateFiles, error) {
	liveConfig, err := m.snapshot(m.configPath(source))
	if err != nil {
		return stateFiles{}, err
	}
	if !equalSnapshot(liveConfig, expected.config) {
		return stateFiles{}, journalDrift(m.configPath(source))
	}
	liveManifest, err := m.snapshot(m.manifestPath(source))
	if err != nil {
		return stateFiles{}, err
	}
	if !equalSnapshot(liveManifest, expected.manifest) {
		return stateFiles{}, journalDrift(m.manifestPath(source))
	}
	return stateFiles{config: liveConfig, manifest: liveManifest}, nil
}

func (m *Manager) verifyJournalState(source Source, expected stateFiles) error {
	liveConfig, err := m.snapshot(m.configPath(source))
	if err != nil {
		return err
	}
	if !snapshotMatches(liveConfig, expected.config) {
		return journalDrift(m.configPath(source))
	}
	liveManifest, err := m.snapshot(m.manifestPath(source))
	if err != nil {
		return err
	}
	if !snapshotMatches(liveManifest, expected.manifest) {
		return journalDrift(m.manifestPath(source))
	}
	return nil
}

func journalDrift(path string) error {
	return &journalDriftError{path: path}
}
