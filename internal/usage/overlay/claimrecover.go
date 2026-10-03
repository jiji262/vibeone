package overlay

import (
	"context"
	"errors"
	"path/filepath"
)

func (m *Manager) recoverSnapshotClaim(path string, target, alternate fileSnapshot) (fileSnapshot, error) {
	live, err := m.snapshot(path)
	if err != nil {
		return fileSnapshot{}, err
	}
	claimPath, claim, err := m.findSnapshotClaim(path)
	if err != nil || !claim.Exists {
		return live, err
	}
	if !knownJournalSnapshot(claim, target, alternate) {
		return live, journalDrift(path)
	}
	if !live.Exists {
		if err := restoreClaimEntry(path); err != nil {
			return live, errors.Join(journalDrift(path), err)
		}
		return m.snapshot(path)
	}
	if !knownJournalSnapshot(live, target, alternate) {
		return live, journalDrift(path)
	}
	if err := removeOptional(claimPath); err != nil {
		return live, err
	}
	return m.snapshot(path)
}

// findSnapshotClaim 定位崩溃留下的孤儿 claim——它可能是用户原配置的唯一副本。
func (m *Manager) findSnapshotClaim(path string) (string, fileSnapshot, error) {
	directory, base := filepath.Dir(path), filepath.Base(path)
	claimPath := filepath.Join(directory, casClaimName(base))
	claim, err := snapshotPathContext(context.Background(), claimPath, m.readLimit(path))
	if err != nil || !claim.Exists {
		return "", fileSnapshot{}, err
	}
	return claimPath, claim, nil
}

func knownJournalSnapshot(snapshot, first, second fileSnapshot) bool {
	return equalSnapshot(snapshot, first) || equalSnapshot(snapshot, second)
}

func (m *Manager) recoverCommittedClaims(source Source, journal *stateJournal) error {
	_, configErr := m.recoverSnapshotClaim(m.configPath(source), journal.ConfigAfter, journal.ConfigBefore)
	_, manifestErr := m.recoverSnapshotClaim(m.manifestPath(source), journal.ManifestAfter, journal.ManifestBefore)
	return errors.Join(configErr, manifestErr)
}
