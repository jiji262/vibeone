package claude

import (
	"context"
	"errors"
	"sort"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

type plannedFile struct {
	source     sourceFile
	inspection fileInspection
	candidate  base.Candidate
	commit     *base.DiscoveryRecordCommit
}

func metadataCandidates(files []sourceFile) []base.Candidate {
	candidates := make([]base.Candidate, 0, len(files))
	for _, file := range files {
		candidates = append(candidates, metadataCandidateFor(file))
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Path < candidates[j].Path })
	return candidates
}

func metadataCandidateFor(file sourceFile) base.Candidate {
	return base.Candidate{Path: file.path, FileID: file.fileID, ChangeToken: file.changeToken,
		ParserVersion: parserVersion, Size: file.fingerprint.Size, ModifiedAt: file.fingerprint.ModifiedAt}
}

func (collector *Collector) prunePersistentIndex(ctx context.Context, candidates []base.Candidate) error {
	repository := collector.options.DiscoveryIndex
	if repository == nil {
		return nil
	}
	paths := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		paths = append(paths, candidate.Path)
	}
	scope := base.DiscoveryIndexScope{SourceID: usage.SourceClaude,
		IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion}
	return repository.Prune(ctx, scope, paths)
}

// PrepareScan inspects the complete latest discovery for direct callers.
func (collector *Collector) PrepareScan(ctx context.Context, candidate base.Candidate) (base.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return base.Candidate{}, err
	}
	collector.planMu.Lock()
	defer collector.planMu.Unlock()
	if prepared, found := collector.preparedCandidate(candidate); found {
		return prepared, nil
	}
	if err := collector.prepareScanRunLocked(ctx, collector.discoveredCandidates()); err != nil {
		return base.Candidate{}, err
	}
	prepared, found := collector.preparedCandidate(candidate)
	if !found {
		return base.Candidate{}, errors.New("Claude candidate was not part of the latest discovery")
	}
	return prepared, nil
}

// PrepareScanRun atomically activates every candidate that passed coordinator preflight.
func (collector *Collector) PrepareScanRun(ctx context.Context, candidates []base.Candidate) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	collector.planMu.Lock()
	defer collector.planMu.Unlock()
	return collector.prepareScanRunLocked(ctx, candidates)
}

func (collector *Collector) ensurePrepared(ctx context.Context,
	candidate base.Candidate,
) (base.Candidate, error) {
	if prepared, found := collector.preparedCandidate(candidate); found {
		return prepared, nil
	}
	return collector.PrepareScan(ctx, candidate)
}

func (collector *Collector) prepareScanRunLocked(ctx context.Context, candidates []base.Candidate) error {
	planned, err := collector.planCandidates(ctx, candidates)
	if err != nil {
		collector.abortPlannedStages(ctx, planned)
		return err
	}
	commits := discoveryRecordCommits(planned)
	if len(commits) > 0 {
		if err := collector.records.CommitRecordStages(ctx, commits); err != nil {
			collector.abortPlannedStages(ctx, planned)
			return err
		}
	} else if err := ctx.Err(); err != nil {
		return err
	}
	collector.commitPlan(planned)
	return nil
}

func (collector *Collector) planCandidates(ctx context.Context,
	candidates []base.Candidate,
) ([]plannedFile, error) {
	planned := make([]plannedFile, 0, len(candidates))
	for _, candidate := range candidates {
		source, found := collector.discoveredSource(candidate)
		if !found {
			return planned, errors.New("Claude candidate was not part of the latest discovery")
		}
		if prepared, reusable := collector.preparedCandidate(candidate); reusable {
			planned = append(planned, collector.reusePrepared(source, prepared))
			continue
		}
		inspection, err := collector.loadInspectionPlan(ctx, candidate, source)
		if err != nil {
			return planned, err
		}
		prepared, err := prepareCandidate(candidate, source, inspection.inspection)
		if err != nil {
			return planned, err
		}
		planned = append(planned, plannedFile{source: source, inspection: inspection.inspection,
			candidate: prepared, commit: inspection.commit})
	}
	return planned, nil
}

func prepareCandidate(candidate base.Candidate, source sourceFile,
	inspection fileInspection,
) (base.Candidate, error) {
	identity, err := base.NewCandidateIdentity(usage.SourceClaude, source.nativeID)
	if err != nil {
		return base.Candidate{}, err
	}
	candidate.Scope, candidate.Identity = source.nativeID, identity
	candidate.Fingerprint = inspection.fingerprint
	return candidate, nil
}

func (collector *Collector) reusePrepared(source sourceFile, prepared base.Candidate) plannedFile {
	collector.mu.RLock()
	inspection := collector.cache[source.path]
	collector.mu.RUnlock()
	return plannedFile{source: source, inspection: inspection, candidate: prepared}
}

func (collector *Collector) abortPlannedStages(ctx context.Context, planned []plannedFile) {
	stages := discoveryRecordStages(discoveryRecordCommits(planned))
	if len(stages) == 0 {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = collector.records.AbortRecordStages(cleanup, stages)
}

func (collector *Collector) commitPlan(planned []plannedFile) {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	for _, item := range planned {
		file := mergeInspection(item.source, item.inspection)
		collector.meta[file.path] = metadataFor(file)
		collector.prepared[file.path] = item.candidate
		collector.cache[file.path] = item.inspection
	}
}

func mergeInspection(source sourceFile, inspection fileInspection) sourceFile {
	source.fingerprint, source.snapshotID = inspection.fingerprint, inspection.snapshotID
	source.fileID, source.fileStamp = inspection.fileID, inspection.fileStamp
	source.partial = inspection.partial
	return source
}

func metadataFor(file sourceFile) fileMeta {
	return fileMeta{project: file.project, fallback: file.fallback, snapshotID: file.snapshotID,
		fileID: file.fileID, fileStamp: file.fileStamp, partial: file.partial}
}

func (collector *Collector) preparedCandidate(candidate base.Candidate) (base.Candidate, bool) {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	prepared, found := collector.prepared[candidate.Path]
	return prepared, found && sameDiscoveryMetadata(prepared, candidate)
}

func (collector *Collector) discoveredSource(candidate base.Candidate) (sourceFile, bool) {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	source, found := collector.discovered[candidate.Path]
	return source, found && sameDiscoveryMetadata(metadataCandidateFor(source), candidate)
}

func (collector *Collector) discoveredCandidates() []base.Candidate {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	result := make([]base.Candidate, 0, len(collector.discovered))
	for _, source := range collector.discovered {
		result = append(result, metadataCandidateFor(source))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result
}

func sameDiscoveryMetadata(left, right base.Candidate) bool {
	return left.Path == right.Path && left.FileID == right.FileID && left.ChangeToken == right.ChangeToken &&
		left.Size == right.Size && left.ModifiedAt.Equal(right.ModifiedAt) && left.ParserVersion == right.ParserVersion
}

var _ base.ScanPlanner = (*Collector)(nil)
