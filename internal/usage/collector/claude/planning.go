package claude

import (
	"context"
	"errors"
	"sort"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

type plannedFile struct {
	source     sourceFile
	inspection fileInspection
	candidate  usagecollector.Candidate
}

func metadataCandidates(files []sourceFile) []usagecollector.Candidate {
	candidates := make([]usagecollector.Candidate, 0, len(files))
	for _, file := range files {
		candidates = append(candidates, metadataCandidateFor(file))
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Path < candidates[j].Path })
	return candidates
}

func metadataCandidateFor(file sourceFile) usagecollector.Candidate {
	return usagecollector.Candidate{
		Path: file.path, FileID: file.fileID, ChangeToken: file.changeToken,
		ParserVersion: parserVersion, Size: file.fingerprint.Size,
		ModifiedAt: file.fingerprint.ModifiedAt,
	}
}

func (collector *Collector) prunePersistentIndex(ctx context.Context, candidates []usagecollector.Candidate) error {
	repository := collector.options.DiscoveryIndex
	if repository == nil {
		return nil
	}
	paths := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		paths = append(paths, candidate.Path)
	}
	scope := usagecollector.DiscoveryIndexScope{
		SourceID: usage.SourceClaude, IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion,
	}
	return repository.Prune(ctx, scope, paths)
}

// PrepareScan inspects frozen content only after coordinator preflight.
func (collector *Collector) PrepareScan(ctx context.Context, candidate usagecollector.Candidate) (usagecollector.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return usagecollector.Candidate{}, err
	}
	collector.planMu.Lock()
	defer collector.planMu.Unlock()
	if prepared, found := collector.preparedCandidate(candidate); found {
		return prepared, nil
	}
	files := collector.discoveredFiles()
	planned, err := collector.planFiles(ctx, files)
	if err != nil {
		return usagecollector.Candidate{}, err
	}
	collector.commitPlan(planned)
	prepared, found := collector.preparedCandidate(candidate)
	if !found {
		return usagecollector.Candidate{}, errors.New("Claude candidate was not part of the latest discovery")
	}
	return prepared, nil
}

func (collector *Collector) ensurePrepared(ctx context.Context, candidate usagecollector.Candidate) (usagecollector.Candidate, error) {
	if prepared, found := collector.preparedCandidate(candidate); found {
		return prepared, nil
	}
	return collector.PrepareScan(ctx, candidate)
}

func (collector *Collector) preparedCandidate(candidate usagecollector.Candidate) (usagecollector.Candidate, bool) {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	prepared, found := collector.prepared[candidate.Path]
	return prepared, found && sameDiscoveryMetadata(prepared, candidate)
}

func (collector *Collector) discoveredFiles() []sourceFile {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	files := make([]sourceFile, 0, len(collector.discovered))
	for _, file := range collector.discovered {
		files = append(files, file)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	return files
}

func (collector *Collector) planFiles(ctx context.Context, files []sourceFile) ([]plannedFile, error) {
	planned := make([]plannedFile, 0, len(files))
	for _, source := range files {
		candidate := metadataCandidateFor(source)
		inspection, err := collector.loadInspection(ctx, candidate, source)
		if err != nil {
			return nil, err
		}
		prepared, err := prepareCandidate(candidate, source, inspection)
		if err != nil {
			return nil, err
		}
		planned = append(planned, plannedFile{source: source, inspection: inspection, candidate: prepared})
	}
	return planned, nil
}

func prepareCandidate(candidate usagecollector.Candidate, source sourceFile, inspection fileInspection) (usagecollector.Candidate, error) {
	identity, err := usagecollector.NewCandidateIdentity(usage.SourceClaude, source.nativeID)
	if err != nil {
		return usagecollector.Candidate{}, err
	}
	candidate.Scope, candidate.Identity = source.nativeID, identity
	candidate.Fingerprint = inspection.fingerprint
	return candidate, nil
}

func (collector *Collector) commitPlan(planned []plannedFile) {
	files := make([]sourceFile, 0, len(planned))
	meta := make(map[string]fileMeta, len(planned))
	prepared := make(map[string]usagecollector.Candidate, len(planned))
	collector.mu.Lock()
	defer collector.mu.Unlock()
	for _, item := range planned {
		file := mergeInspection(item.source, item.inspection)
		files = append(files, file)
		meta[file.path] = metadataFor(file)
		prepared[file.path] = item.candidate
		collector.cache[file.path] = item.inspection
	}
	collector.meta, collector.prepared = meta, prepared
	collector.winners = indexUsageWinners(files)
}

func mergeInspection(source sourceFile, inspection fileInspection) sourceFile {
	source.fingerprint, source.snapshotID = inspection.fingerprint, inspection.snapshotID
	source.fileID, source.fileStamp = inspection.fileID, inspection.fileStamp
	source.partial, source.winners = inspection.partial, inspection.winners
	source.winnerRefs = inspection.winnerRefs
	return source
}

func metadataFor(file sourceFile) fileMeta {
	return fileMeta{
		project: file.project, fallback: file.fallback, snapshotID: file.snapshotID,
		fileID: file.fileID, fileStamp: file.fileStamp, partial: file.partial,
		winnerRefs: append([]winnerReference(nil), file.winnerRefs...),
	}
}

func sameDiscoveryMetadata(left, right usagecollector.Candidate) bool {
	return left.Path == right.Path && left.FileID == right.FileID && left.ChangeToken == right.ChangeToken &&
		left.Size == right.Size && left.ModifiedAt.Equal(right.ModifiedAt) && left.ParserVersion == right.ParserVersion
}

var _ usagecollector.ScanPlanner = (*Collector)(nil)
