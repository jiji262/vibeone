package overlay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
)

const journalVersion = 1

const journalEnvelopeAllowance = 4 << 10

type fileSnapshot struct {
	Exists  bool   `json:"exists"`
	Data    []byte `json:"data,omitempty"`
	version snapshotVersion
}

type stateFiles struct {
	config   fileSnapshot
	manifest fileSnapshot
}

type stateJournal struct {
	Version        int          `json:"version"`
	Source         Source       `json:"source"`
	Committed      bool         `json:"committed"`
	ConfigBefore   fileSnapshot `json:"config_before"`
	ManifestBefore fileSnapshot `json:"manifest_before"`
	ConfigAfter    fileSnapshot `json:"config_after"`
	ManifestAfter  fileSnapshot `json:"manifest_after"`
	Checksum       string       `json:"checksum"`
}

func (m *Manager) commitStateExpected(source Source, before, after stateFiles) error {
	journal := &stateJournal{
		Version: journalVersion, Source: source,
		ConfigBefore: before.config, ManifestBefore: before.manifest,
		ConfigAfter: after.config, ManifestAfter: after.manifest,
	}
	if err := m.writeJournal(source, journal); err != nil {
		return err
	}
	if err := m.applyJournalCAS(source, after, before); err != nil {
		return m.rollbackJournal(source, journal, err)
	}
	applied, err := m.captureJournalState(source, after)
	if err != nil {
		return m.rollbackJournal(source, journal, err)
	}
	journal.Committed = true
	if err := m.writeJournal(source, journal); err != nil {
		return m.rollbackJournal(source, journal, err)
	}
	if err := m.verifyJournalState(source, applied); err != nil {
		return err
	}
	return removeOptional(m.journalPath(source))
}

func (m *Manager) reconcile(source Source) error {
	return m.reconcileContext(context.Background(), source)
}

func (m *Manager) reconcileContext(ctx context.Context, source Source) error {
	data, exists, err := readOptionalContext(ctx, m.journalPath(source), overlayTransactionReadLimit)
	if err != nil {
		return err
	}
	if !exists {
		return m.resumeSuspendedContext(ctx, source)
	}
	journal, err := decodeJournal(data, source)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if journal.Committed {
		if err := m.recoverCommittedClaims(source, journal); err != nil {
			return fmt.Errorf("reconcile overlay journal: %w", err)
		}
		after := stateFiles{config: journal.ConfigAfter, manifest: journal.ManifestAfter}
		if _, err := m.captureJournalState(source, after); err != nil {
			return fmt.Errorf("reconcile overlay journal: %w", err)
		}
	} else {
		before := stateFiles{config: journal.ConfigBefore, manifest: journal.ManifestBefore}
		after := stateFiles{config: journal.ConfigAfter, manifest: journal.ManifestAfter}
		if err := m.applyJournalRollback(source, before, after); err != nil {
			return fmt.Errorf("reconcile overlay journal: %w", err)
		}
		if _, err := m.captureJournalState(source, before); err != nil {
			return fmt.Errorf("reconcile overlay journal: %w", err)
		}
	}
	if err := removeOptional(m.journalPath(source)); err != nil {
		return err
	}
	return m.resumeSuspendedContext(ctx, source)
}

func (m *Manager) rollbackJournal(source Source, journal *stateJournal, primary error) error {
	before := stateFiles{config: journal.ConfigBefore, manifest: journal.ManifestBefore}
	after := stateFiles{config: journal.ConfigAfter, manifest: journal.ManifestAfter}
	rollbackErr := m.applyJournalRollback(source, before, after)
	if rollbackErr != nil {
		return errors.Join(primary, fmt.Errorf("rollback overlay transaction: %w", rollbackErr))
	}
	if _, verifyErr := m.captureJournalState(source, before); verifyErr != nil {
		return errors.Join(primary, fmt.Errorf("rollback overlay transaction: %w", verifyErr))
	}
	removeErr := removeOptional(m.journalPath(source))
	return errors.Join(primary, removeErr)
}

func (m *Manager) applyJournalRollback(source Source, target, alternate stateFiles) error {
	liveConfig, configReadErr := m.snapshot(m.configPath(source))
	var configErr error
	if configReadErr == nil {
		configErr = m.replaceSnapshotCAS(snapshotCASRequest{
			path: m.configPath(source), live: liveConfig, target: target.config, alternate: alternate.config,
		})
	}
	liveManifest, manifestReadErr := m.snapshot(m.manifestPath(source))
	var manifestErr error
	if manifestReadErr == nil {
		manifestErr = m.replaceSnapshotCAS(snapshotCASRequest{
			path: m.manifestPath(source), live: liveManifest, target: target.manifest, alternate: alternate.manifest,
		})
	}
	return errors.Join(configReadErr, configErr, manifestReadErr, manifestErr)
}

func (m *Manager) applyJournalCAS(source Source, target, alternate stateFiles) error {
	liveConfig, err := m.snapshot(m.configPath(source))
	if err != nil {
		return err
	}
	configRequest := snapshotCASRequest{
		path: m.configPath(source), live: liveConfig, target: target.config, alternate: alternate.config,
	}
	if err := m.replaceSnapshotCAS(configRequest); err != nil {
		return err
	}
	liveManifest, err := m.snapshot(m.manifestPath(source))
	if err != nil {
		return err
	}
	return m.replaceSnapshotCAS(snapshotCASRequest{
		path: m.manifestPath(source), live: liveManifest, target: target.manifest, alternate: alternate.manifest,
	})
}

func equalSnapshot(left, right fileSnapshot) bool {
	return left.Exists == right.Exists && bytes.Equal(left.Data, right.Data)
}

func (m *Manager) writeJournal(source Source, journal *stateJournal) error {
	if journalEncodedUpperBound(journal) > uint64(overlayTransactionReadLimit) {
		return fmt.Errorf("overlay journal exceeds size limit %d", overlayTransactionReadLimit)
	}
	data, err := encodeJournal(journal)
	if err != nil {
		return err
	}
	if err := requireOverlaySize("journal", data, overlayTransactionReadLimit); err != nil {
		return err
	}
	if err := m.write(m.journalPath(source), data); err != nil {
		return fmt.Errorf("write overlay journal: %w", err)
	}
	return nil
}

func journalEncodedUpperBound(journal *stateJournal) uint64 {
	snapshots := [...]fileSnapshot{
		journal.ConfigBefore, journal.ManifestBefore,
		journal.ConfigAfter, journal.ManifestAfter,
	}
	total := uint64(journalEnvelopeAllowance)
	for _, snapshot := range snapshots {
		size := uint64(len(snapshot.Data))
		total += 4 * ((size + 2) / 3)
	}
	return total
}

func requireOverlaySize(label string, data []byte, limit int64) error {
	if int64(len(data)) > limit {
		return fmt.Errorf("overlay %s size %d exceeds limit %d", label, len(data), limit)
	}
	return nil
}

func encodeJournal(journal *stateJournal) ([]byte, error) {
	journal.Checksum = journalChecksum(journal)
	data, err := json.MarshalIndent(journal, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode overlay journal: %w", err)
	}
	return append(data, '\n'), nil
}

func decodeJournal(data []byte, source Source) (*stateJournal, error) {
	var journal stateJournal
	if err := json.Unmarshal(data, &journal); err != nil {
		return nil, fmt.Errorf("decode overlay journal: %w", err)
	}
	checksum := journal.Checksum
	if journal.Version != journalVersion || journal.Source != source || checksum == "" {
		return nil, fmt.Errorf("overlay journal does not match source %q", source)
	}
	if journalChecksum(&journal) != checksum {
		return nil, fmt.Errorf("overlay journal checksum mismatch")
	}
	return &journal, nil
}

func journalChecksum(journal *stateJournal) string {
	digest := sha256.New()
	hashJournalInt(digest, uint64(journal.Version))
	hashJournalBytes(digest, []byte(journal.Source))
	_, _ = digest.Write([]byte{boolByte(journal.Committed)})
	for _, snapshot := range [...]fileSnapshot{
		journal.ConfigBefore, journal.ManifestBefore,
		journal.ConfigAfter, journal.ManifestAfter,
	} {
		_, _ = digest.Write([]byte{boolByte(snapshot.Exists)})
		hashJournalBytes(digest, snapshot.Data)
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func hashJournalBytes(digest hash.Hash, data []byte) {
	hashJournalInt(digest, uint64(len(data)))
	_, _ = digest.Write(data)
}

func hashJournalInt(digest hash.Hash, value uint64) {
	var encoded [8]byte
	binary.BigEndian.PutUint64(encoded[:], value)
	_, _ = digest.Write(encoded[:])
}

func boolByte(value bool) byte {
	if value {
		return 1
	}
	return 0
}

func (m *Manager) journalPath(source Source) string {
	path := m.manifestPath(source)
	if path == "" {
		return ""
	}
	return path + ".journal"
}
