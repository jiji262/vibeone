// Package codex collects local Codex rollout history.
package codex

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

const parserVersion = "codex-v2"
const discoveryIndexVersion = "codex-discovery-v2"

// Collector discovers both live and archived Codex rollouts.
type Collector struct {
	mu            sync.RWMutex
	planMu        sync.Mutex
	repository    base.DiscoveryIndexRepository
	appendPlanner lineAppendPlanner
	discovered    map[string]base.Candidate
	snapshots     map[string]snapshot
	indexes       map[string]cachedIndex
	prepared      map[string]physicalFile
	planErrors    map[string]error
	diagnostics   []base.DiscoveryDiagnostic
}

type cachedIndex struct {
	signature string
	index     fileIndex
}

type snapshot struct {
	index     fileIndex
	boundary  replayBoundary
	selected  bool
	continued bool
}

type physicalFile struct {
	candidate base.Candidate
	index     fileIndex
}

// New creates a collector. Roots are resolved at discovery time so CODEX_HOME
// and user settings remain testable and can change without restarting.
func New() *Collector {
	return NewWithDiscoveryIndex(nil)
}

// NewWithDiscoveryIndex persists compact inspection results across restarts.
func NewWithDiscoveryIndex(repository base.DiscoveryIndexRepository) *Collector {
	return &Collector{repository: repository, snapshots: make(map[string]snapshot),
		indexes: make(map[string]cachedIndex), prepared: make(map[string]physicalFile),
		discovered: make(map[string]base.Candidate), planErrors: make(map[string]error)}
}

// NewCollector is an explicit alias for callers that prefer the type name.
func NewCollector() *Collector { return New() }

func (collector *Collector) ID() string { return usage.SourceCodex }

func (collector *Collector) Discover(ctx context.Context, settings usage.Settings) ([]base.Candidate, error) {
	collector.planMu.Lock()
	defer collector.planMu.Unlock()
	paths, err := discoverPaths(ctx, settings.Sources.Codex.Roots)
	if err != nil {
		return nil, err
	}
	candidates := make([]base.Candidate, 0, len(paths))
	diagnostics := make([]base.DiscoveryDiagnostic, 0)
	for _, path := range paths {
		candidate, ok, err := metadataCandidate(ctx, path)
		if err != nil {
			diagnostics = appendDiscoveryDiagnostic(diagnostics, path, err)
			continue
		}
		if ok {
			candidates = append(candidates, candidate)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := collector.prunePersistentIndex(ctx, candidates); err != nil {
		return nil, err
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Size != candidates[j].Size {
			return candidates[i].Size > candidates[j].Size
		}
		return candidates[i].Path < candidates[j].Path
	})
	collector.mu.Lock()
	collector.discovered = indexDiscoveredCandidates(candidates)
	collector.snapshots = make(map[string]snapshot)
	collector.prepared = make(map[string]physicalFile)
	collector.planErrors = make(map[string]error)
	collector.diagnostics = diagnostics
	collector.pruneIndexes(candidates)
	collector.mu.Unlock()
	return candidates, nil
}

func indexDiscoveredCandidates(candidates []base.Candidate) map[string]base.Candidate {
	result := make(map[string]base.Candidate, len(candidates))
	for _, candidate := range candidates {
		result[candidate.Path] = candidate
	}
	return result
}

func candidateFor(candidate base.Candidate, index fileIndex) (base.Candidate, error) {
	scope := candidate.Path
	identity, err := base.NewCandidateIdentity(usage.SourceCodex, "unparsed:"+candidate.Path)
	if err != nil {
		return base.Candidate{}, err
	}
	if index.Header.SessionID != "" {
		scope = logScope(candidate.Path, index.Header.SessionID)
		identity, err = base.NewCandidateIdentity(usage.SourceCodex, index.Header.SessionID)
		if err != nil {
			return base.Candidate{}, err
		}
	}
	candidate.Scope, candidate.Identity = scope, identity
	candidate.Fingerprint = base.FileFingerprint{Path: candidate.Path, Size: candidate.Size,
		ModifiedAt: candidate.ModifiedAt, HeadSHA256: index.HeadSHA256,
		TailSHA256: index.TailSHA256, ParserVersion: parserVersion}
	return candidate, nil
}

func (collector *Collector) pruneIndexes(candidates []base.Candidate) {
	active := make(map[string]bool, len(candidates))
	for _, candidate := range candidates {
		active[candidate.Path] = true
	}
	for path := range collector.indexes {
		if !active[path] {
			delete(collector.indexes, path)
		}
	}
}

func selectPhysicalFiles(files []physicalFile) []physicalFile {
	selected := make(map[string]physicalFile)
	for _, file := range files {
		key := file.candidate.Scope
		current, found := selected[key]
		if !found || moreComplete(file, current) {
			selected[key] = file
		}
	}
	result := make([]physicalFile, 0, len(selected))
	for _, file := range selected {
		result = append(result, file)
	}
	return result
}

func moreComplete(left, right physicalFile) bool {
	if left.index.ParsedRecords != right.index.ParsedRecords {
		return left.index.ParsedRecords > right.index.ParsedRecords
	}
	if left.index.CompleteBytes != right.index.CompleteBytes {
		return left.index.CompleteBytes > right.index.CompleteBytes
	}
	if isClean(left.index) != isClean(right.index) {
		return isClean(left.index)
	}
	if left.candidate.Size != right.candidate.Size {
		return left.candidate.Size > right.candidate.Size
	}
	if !left.candidate.ModifiedAt.Equal(right.candidate.ModifiedAt) {
		return left.candidate.ModifiedAt.After(right.candidate.ModifiedAt)
	}
	return left.candidate.Path < right.candidate.Path
}

func isClean(index fileIndex) bool { return !index.Partial && !index.Corrupt }

// indexSelectedSessions 按会话编号列出父会话的索引。会话有几个文件时取最完整的那个,结果不随遍历顺序变。
func indexSelectedSessions(files []physicalFile) map[string]fileIndex {
	result := make(map[string]fileIndex, len(files))
	chosen := make(map[string]physicalFile, len(files))
	for _, file := range files {
		id := file.index.Header.SessionID
		current, found := chosen[id]
		if id != "" && (!found || moreComplete(file, current)) {
			chosen[id], result[id] = file, file.index
		}
	}
	return result
}

func snapshotKey(candidate base.Candidate) string {
	return candidate.Path + "\x00" + candidate.Scope + "\x00" + stringInt(candidate.Size)
}

func discoverPaths(ctx context.Context, customRoots []string) ([]string, error) {
	defaultHome, err := codexHome()
	if err != nil {
		return nil, err
	}
	dirs := []string{filepath.Join(defaultHome, "sessions"), filepath.Join(defaultHome, "archived_sessions")}
	for _, root := range customRoots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		dirs = append(dirs, root, filepath.Join(root, "sessions"), filepath.Join(root, "archived_sessions"))
	}
	seen, paths := map[string]bool{}, []string{}
	for _, dir := range dirs {
		err := walkJSONL(ctx, dir, func(path string) {
			clean, _ := filepath.Abs(filepath.Clean(path))
			if !seen[clean] {
				seen[clean] = true
				paths = append(paths, clean)
			}
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	sort.Strings(paths)
	return paths, nil
}

func walkJSONL(ctx context.Context, root string, visit func(string)) error {
	return filepath.WalkDir(filepath.Clean(root), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() && strings.EqualFold(filepath.Ext(entry.Name()), ".jsonl") {
			visit(path)
		}
		return nil
	})
}

func codexHome() (string, error) {
	if configured := strings.TrimSpace(os.Getenv("CODEX_HOME")); configured != "" {
		return filepath.Abs(filepath.Clean(configured))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".codex"), nil
}
