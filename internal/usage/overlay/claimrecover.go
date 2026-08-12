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
	claimPath := filepath.Join(filepath.Dir(path), casClaimName(filepath.Base(path)))
	claim, err := snapshotPathContext(context.Background(), claimPath, m.readLimit(path))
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

func knownJournalSnapshot(snapshot, first, second fileSnapshot) bool {
	return equalSnapshot(snapshot, first) || equalSnapshot(snapshot, second)
}

func (m *Manager) recoverCommittedClaims(source Source, journal *stateJournal) error {
	_, configErr := m.recoverSnapshotClaim(m.configPath(source), journal.ConfigAfter, journal.ConfigBefore)
	_, manifestErr := m.recoverSnapshotClaim(m.manifestPath(source), journal.ManifestAfter, journal.ManifestBefore)
	return errors.Join(configErr, manifestErr)
}
