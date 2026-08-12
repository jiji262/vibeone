package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

type discoveryState struct {
	diagnostics []usagecollector.DiscoveryDiagnostic
	observe     func(string, bool)
}

func (collector *Collector) beginDiscovery() *discoveryState {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	collector.diagnostics = nil
	return &discoveryState{observe: collector.observeInspection}
}

func (collector *Collector) finishMetadataDiscovery(files []sourceFile, state *discoveryState) {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	collector.meta = map[string]fileMeta{}
	collector.discovered = make(map[string]sourceFile, len(files))
	collector.prepared = make(map[string]usagecollector.Candidate, len(files))
	for _, file := range files {
		collector.discovered[file.path] = file
	}
	for path := range collector.cache {
		if _, found := collector.discovered[path]; !found {
			delete(collector.cache, path)
		}
	}
	collector.diagnostics = append([]usagecollector.DiscoveryDiagnostic(nil), state.diagnostics...)
}

// TakeDiscoveryDiagnostics drains non-fatal per-file discovery failures.
func (collector *Collector) TakeDiscoveryDiagnostics() []usagecollector.DiscoveryDiagnostic {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	diagnostics := append([]usagecollector.DiscoveryDiagnostic(nil), collector.diagnostics...)
	collector.diagnostics = nil
	return diagnostics
}

func (state *discoveryState) recordFailure(path string, err error) {
	if err == nil || len(state.diagnostics) >= maxClaudeWarnings {
		return
	}
	absolute, absoluteErr := filepath.Abs(filepath.Clean(path))
	if absoluteErr != nil {
		absolute = filepath.Clean(path)
	}
	nativeID := strings.TrimSuffix(filepath.Base(absolute), filepath.Ext(absolute))
	identity, _ := usagecollector.NewCandidateIdentity(usage.SourceClaude, nativeID)
	if len(state.diagnostics) == maxClaudeWarnings-1 {
		err = fmt.Errorf("additional Claude discovery diagnostics suppressed")
	}
	state.diagnostics = append(state.diagnostics, usagecollector.DiscoveryDiagnostic{
		Candidate: usagecollector.Candidate{
			Path: absolute, Scope: nativeID, Identity: identity, ParserVersion: parserVersion,
		},
		Err: fmt.Errorf("Claude candidate %s skipped: %w", filepath.Base(absolute), err),
	})
}

func reuseCachedInspection(file *os.File, cached fileInspection) (fileInspection, bool, error) {
	if cached.fingerprint.Path == "" {
		return fileInspection{}, false, nil
	}
	info, err := file.Stat()
	if err != nil {
		return fileInspection{}, false, err
	}
	identity, err := openedFileIdentity(file)
	if err != nil {
		return fileInspection{}, false, err
	}
	probe := cachedInspectionProbe{file: file, info: info, identity: identity, fileStamp: openedFileStamp(file)}
	if !cachedInspectionStampMatches(probe, cached) {
		return fileInspection{}, false, nil
	}
	matches, err := cachedInspectionContentMatches(probe, cached)
	if err != nil {
		return fileInspection{}, false, err
	}
	if !matches {
		return fileInspection{}, false, nil
	}
	expected := openedExpectation{identity: identity, size: info.Size(), modifiedAt: info.ModTime(), fileStamp: probe.fileStamp}
	if err := verifyOpenedFile(file, expected); err != nil {
		return fileInspection{}, false, err
	}
	return cached, true, nil
}

type cachedInspectionProbe struct {
	file      *os.File
	info      os.FileInfo
	identity  string
	fileStamp string
}

func cachedInspectionContentMatches(probe cachedInspectionProbe, cached fileInspection) (bool, error) {
	if cached.fileStamp != "" && probe.fileStamp != "" {
		return cached.fileStamp == probe.fileStamp, nil
	}
	return cachedInspectionEdgesMatch(probe.file, probe.info.Size(), cached)
}

func cachedInspectionStampMatches(probe cachedInspectionProbe, cached fileInspection) bool {
	if probe.identity != cached.fileID || probe.info.Size() != cached.fingerprint.Size {
		return false
	}
	if !probe.info.ModTime().UTC().Equal(cached.fingerprint.ModifiedAt) {
		return false
	}
	return filepath.Clean(probe.file.Name()) == cached.fingerprint.Path
}

func cachedInspectionEdgesMatch(file *os.File, size int64, cached fileInspection) (bool, error) {
	head, tail, err := headTailOpened(file, size)
	if err != nil {
		return false, err
	}
	return head == cached.fingerprint.HeadSHA256 && tail == cached.fingerprint.TailSHA256, nil
}

var _ usagecollector.DiscoveryDiagnosticsProvider = (*Collector)(nil)
