// Package legacy imports the read-only CursorHub history/usage.json snapshot.
package legacy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"cursor/internal/usage"
	collectorpkg "cursor/internal/usage/collector"
)

const (
	SourceID                    = "cursorhub-legacy"
	parserVersion               = "legacy-usage-v1-v2"
	maxLegacyUsageBytes   int64 = 8 * 1024 * 1024
	maxLegacyDailyCount         = 4096
	maxLegacyRecentEvents       = 4096
)

var (
	errUnsafeFile     = errors.New("legacy usage symlink, reparse point, or non-regular file rejected")
	errSourceChanged  = errors.New("legacy usage source changed during collection")
	errSourceTooLarge = errors.New("legacy usage source exceeds collection limit")
)

// Collector imports a single history/usage.json path without altering it.
type Collector struct {
	path      string
	now       func() time.Time
	mu        sync.Mutex
	snapshots map[string]sourceSnapshot
}

type sourceSnapshot struct {
	hash   string
	fileID string
}

// New creates a collector for a caller-supplied legacy usage.json path.
func New(path string) *Collector {
	return &Collector{path: path, now: time.Now, snapshots: make(map[string]sourceSnapshot)}
}

// ID is the stable source identifier used for checkpoints and health reports.
func (source *Collector) ID() string { return SourceID }

// Discover returns one verified file candidate when the supplied source is safe.
func (source *Collector) Discover(ctx context.Context, _ usage.Settings) ([]collectorpkg.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := cleanPath(source.path)
	if err != nil {
		return nil, err
	}
	fingerprint, snapshot, err := inspectSource(ctx, path)
	if os.IsNotExist(err) || errors.Is(err, errUnsafeFile) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	identity, err := collectorpkg.NewCandidateIdentity(SourceID, "usage-file:"+path)
	if err != nil {
		return nil, err
	}
	source.mu.Lock()
	scope := snapshotScope(path, snapshot)
	source.snapshots[scope] = snapshot
	source.mu.Unlock()
	return []collectorpkg.Candidate{{
		Path: path, Scope: scope, Identity: identity, ParserVersion: parserVersion,
		Size: fingerprint.Size, ModifiedAt: fingerprint.ModifiedAt, Fingerprint: fingerprint,
	}}, nil
}

// Scan reads exactly the discovery snapshot, never producing facts for a changed source.
func (source *Collector) Scan(ctx context.Context, candidate collectorpkg.Candidate, cursor collectorpkg.Cursor) (usage.IngestBatch, usage.CollectReport, error) {
	if err := ctx.Err(); err != nil {
		return failed(err)
	}
	if err := source.validateCandidate(candidate); err != nil {
		return partial(err)
	}
	body, info, fileID, err := readCandidate(ctx, candidate)
	if errors.Is(err, errSourceChanged) || errors.Is(err, errSourceTooLarge) {
		return partial(err)
	}
	if err != nil {
		return failed(err)
	}
	hash := usage.ComputeArtifactID(body)
	if !source.matchesSnapshot(candidate.Scope, hash, fileID) {
		return partial(errSourceChanged)
	}
	if cursor.Cursor == hash {
		return usage.IngestBatch{Status: usage.CollectStatusComplete}, usage.CollectReport{Status: usage.CollectStatusComplete, Deduplicated: 1}, nil
	}
	document, err := parseDocument(ctx, body)
	if err != nil {
		return partial(err)
	}
	now := source.now().UTC()
	return source.batch(ctx, candidate, document, body, info, hash, now)
}

func (source *Collector) validateCandidate(candidate collectorpkg.Candidate) error {
	path, err := cleanPath(source.path)
	if err != nil || candidate.Path != path || candidate.Scope == "" || candidate.ParserVersion != parserVersion {
		return fmt.Errorf("legacy candidate does not match configured source")
	}
	if _, err := collectorpkg.ParseCandidateIdentity(string(candidate.Identity)); err != nil {
		return err
	}
	if candidate.Size < 0 || candidate.Fingerprint.Path != path || candidate.Fingerprint.Size != candidate.Size || !candidate.Fingerprint.ModifiedAt.Equal(candidate.ModifiedAt.UTC()) || candidate.Fingerprint.ParserVersion != parserVersion {
		return fmt.Errorf("legacy candidate metadata is inconsistent")
	}
	return nil
}

func (source *Collector) batch(ctx context.Context, candidate collectorpkg.Candidate, document document, body []byte, info os.FileInfo, hash string, now time.Time) (usage.IngestBatch, usage.CollectReport, error) {
	daily, err := document.dailyFacts(ctx, hash, now)
	if err != nil {
		return partial(err)
	}
	observations, err := document.recentObservations(ctx, hash)
	if err != nil {
		return partial(err)
	}
	artifact := rawArtifact(hash, info, body, now)
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete, Artifacts: []usage.Artifact{artifact}, LegacyDaily: daily, Observations: observations,
		Checkpoint: &usage.CollectorCheckpoint{Cursor: hash, Path: candidate.Path, Offset: int64(len(body)), TailHash: hash, UpdatedAt: now}}
	return batch, usage.CollectReport{Status: usage.CollectStatusComplete, Imported: len(daily) + len(observations) + 1}, nil
}

func snapshotScope(path string, snapshot sourceSnapshot) string {
	return path + "\x00" + snapshot.hash + "\x00" + snapshot.fileID
}

func cleanPath(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("legacy usage path is empty")
	}
	return filepath.Abs(filepath.Clean(path))
}

func (source *Collector) matchesSnapshot(key, hash, fileID string) bool {
	source.mu.Lock()
	defer source.mu.Unlock()
	snapshot, ok := source.snapshots[key]
	return ok && snapshot.hash == hash && snapshot.fileID == fileID
}

func failed(err error) (usage.IngestBatch, usage.CollectReport, error) {
	return usage.IngestBatch{Status: usage.CollectStatusFailed}, usage.CollectReport{Status: usage.CollectStatusFailed, Warnings: []string{err.Error()}}, err
}

func partial(err error) (usage.IngestBatch, usage.CollectReport, error) {
	return usage.IngestBatch{Status: usage.CollectStatusPartial}, usage.CollectReport{Status: usage.CollectStatusPartial, Warnings: []string{err.Error()}}, nil
}

var _ collectorpkg.Collector = (*Collector)(nil)
