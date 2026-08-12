package codex

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

const maxCodexDiscoveryDiagnostics = 64

func metadataCandidate(ctx context.Context, path string) (base.Candidate, bool, error) {
	if err := ctx.Err(); err != nil {
		return base.Candidate{}, false, err
	}
	absolute, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		return base.Candidate{}, false, err
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		return base.Candidate{}, false, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return base.Candidate{}, false, nil
	}
	fileID, changeToken := platformFileMetadata(absolute, info)
	if fileID == "" || changeToken == "" {
		return base.Candidate{}, false, errors.New("Codex rollout identity metadata unavailable")
	}
	return base.Candidate{Path: absolute, FileID: fileID, ChangeToken: changeToken,
		ParserVersion: parserVersion, Size: info.Size(), ModifiedAt: info.ModTime().UTC()}, true, nil
}

func appendDiscoveryDiagnostic(items []base.DiscoveryDiagnostic, path string, err error) []base.DiscoveryDiagnostic {
	if err == nil || errors.Is(err, fs.ErrNotExist) || len(items) >= maxCodexDiscoveryDiagnostics {
		return items
	}
	absolute, absoluteErr := filepath.Abs(filepath.Clean(path))
	if absoluteErr != nil {
		absolute = filepath.Clean(path)
	}
	if len(items) == maxCodexDiscoveryDiagnostics-1 {
		err = errors.New("additional Codex discovery diagnostics suppressed")
	}
	return append(items, base.DiscoveryDiagnostic{Candidate: base.Candidate{
		Path: absolute, Scope: absolute, ParserVersion: parserVersion,
	}, Err: fmt.Errorf("Codex candidate %s skipped: %w", filepath.Base(absolute), err)})
}

// TakeDiscoveryDiagnostics drains non-fatal per-file discovery failures.
func (collector *Collector) TakeDiscoveryDiagnostics() []base.DiscoveryDiagnostic {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	result := append([]base.DiscoveryDiagnostic(nil), collector.diagnostics...)
	collector.diagnostics = nil
	return result
}

func (collector *Collector) prunePersistentIndex(ctx context.Context, candidates []base.Candidate) error {
	if collector.repository == nil {
		return nil
	}
	paths := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		paths = append(paths, candidate.Path)
	}
	scope := base.DiscoveryIndexScope{SourceID: usage.SourceCodex,
		IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion}
	return collector.repository.Prune(ctx, scope, paths)
}

func discoveryMetadata(candidate base.Candidate) base.DiscoveryIndexMetadata {
	return base.DiscoveryIndexMetadata{SourceID: usage.SourceCodex,
		IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion, Path: candidate.Path,
		FileID: candidate.FileID, Size: candidate.Size, ModifiedAt: candidate.ModifiedAt,
		ChangeToken: candidate.ChangeToken}
}

func metadataSignature(candidate base.Candidate) string {
	return stableID("codex-discovery", candidate.Path, candidate.FileID, candidate.ChangeToken,
		stringInt(candidate.Size), candidate.ModifiedAt.UTC().Format("20060102T150405.000000000Z07:00"))
}

func candidateMetadataMatches(current, frozen base.Candidate) bool {
	return current.Path == frozen.Path && current.FileID == frozen.FileID &&
		current.Size == frozen.Size && current.ModifiedAt.Equal(frozen.ModifiedAt) &&
		current.ChangeToken == frozen.ChangeToken
}

func candidatePrefixStillValid(current, frozen base.Candidate) bool {
	if current.Path != frozen.Path || current.FileID != frozen.FileID || current.Size < frozen.Size {
		return false
	}
	return current.Size > frozen.Size || candidateMetadataMatches(current, frozen)
}

var _ base.DiscoveryDiagnosticsProvider = (*Collector)(nil)
