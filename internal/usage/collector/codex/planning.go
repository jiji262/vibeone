package codex

import (
	"context"
	"fmt"

	base "cursor/internal/usage/collector"
)

// PrepareScan performs content inspection only after history and disk preflight.
func (collector *Collector) PrepareScan(ctx context.Context, candidate base.Candidate) (base.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return base.Candidate{}, err
	}
	collector.planMu.Lock()
	defer collector.planMu.Unlock()
	if !collector.wasDiscovered(candidate) {
		return base.Candidate{}, fmt.Errorf("Codex candidate was not part of the latest discovery")
	}
	if prepared, err, found := collector.plannedCandidate(candidate); found {
		return prepared, err
	}
	files, failures := collector.planCandidates(ctx, []base.Candidate{candidate})
	collector.commitPreparedPlan(files, failures)
	prepared, err, _ := collector.plannedCandidate(candidate)
	return prepared, err
}

// PrepareScanRun freezes selection across every candidate that passed coordinator preflight.
func (collector *Collector) PrepareScanRun(ctx context.Context, candidates []base.Candidate) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	collector.planMu.Lock()
	defer collector.planMu.Unlock()
	files, failures := collector.planCandidates(ctx, candidates)
	collector.commitPreparedPlan(files, failures)
	return ctx.Err()
}

func (collector *Collector) planCandidates(
	ctx context.Context, candidates []base.Candidate,
) ([]physicalFile, map[string]error) {
	files := make([]physicalFile, 0, len(candidates))
	failures := make(map[string]error)
	for _, candidate := range candidates {
		if !collector.wasDiscovered(candidate) {
			failures[candidate.Path] = fmt.Errorf("Codex candidate was not part of the latest discovery")
			continue
		}
		index, err := collector.loadIndex(ctx, candidate)
		if err == nil {
			var prepared base.Candidate
			prepared, err = candidateFor(candidate, index)
			if err == nil {
				files = append(files, physicalFile{candidate: prepared, index: index})
			}
		}
		if err != nil {
			failures[candidate.Path] = err
		}
	}
	return files, failures
}

func (collector *Collector) commitPreparedPlan(files []physicalFile, failures map[string]error) {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	for path, err := range failures {
		collector.planErrors[path] = err
	}
	for _, file := range files {
		collector.prepared[file.candidate.Path] = file
		delete(collector.planErrors, file.candidate.Path)
	}
	selected := selectPhysicalFiles(mapFiles(collector.prepared))
	selectedPaths := make(map[string]bool, len(selected))
	for _, file := range selected {
		selectedPaths[file.candidate.Path] = true
	}
	byID := indexSelectedSessions(selected)
	collector.snapshots = make(map[string]snapshot, len(collector.prepared))
	for _, file := range collector.prepared {
		collector.snapshots[snapshotKey(file.candidate)] = snapshot{index: file.index,
			boundary: computeReplayBoundary(file.index, byID), selected: selectedPaths[file.candidate.Path]}
	}
}

func (collector *Collector) plannedCandidate(
	candidate base.Candidate,
) (base.Candidate, error, bool) {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	if err, found := collector.planErrors[candidate.Path]; found {
		return base.Candidate{}, err, true
	}
	file, found := collector.prepared[candidate.Path]
	if !found || !candidateMetadataMatches(file.candidate, candidate) {
		return base.Candidate{}, nil, false
	}
	return file.candidate, nil, true
}

func (collector *Collector) wasDiscovered(candidate base.Candidate) bool {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	discovered, found := collector.discovered[candidate.Path]
	return found && candidateMetadataMatches(discovered, candidate)
}

func mapFiles(items map[string]physicalFile) []physicalFile {
	result := make([]physicalFile, 0, len(items))
	for _, item := range items {
		result = append(result, item)
	}
	return result
}

func (collector *Collector) prepareDirectScan(ctx context.Context, candidate base.Candidate) (base.Candidate, error) {
	prepared, err := collector.PrepareScan(ctx, candidate)
	if err != nil {
		return base.Candidate{}, fmt.Errorf("prepare Codex scan: %w", err)
	}
	return prepared, nil
}

var _ base.ScanPlanner = (*Collector)(nil)
