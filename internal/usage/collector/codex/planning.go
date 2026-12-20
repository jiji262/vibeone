package codex

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"

	"cursor/internal/usage"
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

// planRun 是一轮并发预检的共享状态。
type planRun struct {
	collector        *Collector
	bulk             map[string]base.DiscoveryIndexEntry
	total            int
	prepared, staged atomic.Int64
}

type planResult struct {
	file physicalFile
	err  error
	ok   bool
}

func (collector *Collector) planCandidates(
	ctx context.Context, candidates []base.Candidate,
) ([]physicalFile, map[string]error) {
	if len(candidates) == 0 {
		return nil, map[string]error{}
	}
	run := &planRun{collector: collector, total: len(candidates), bulk: collector.preloadPersistentIndexScope(ctx, len(candidates))}
	results := make([]planResult, len(candidates))
	indexes := make(chan int)
	var wait sync.WaitGroup
	workers := min(4, max(1, min(len(candidates), runtime.GOMAXPROCS(0))))
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for index := range indexes {
				results[index] = run.plan(ctx, candidates[index])
				run.prepared.Add(1)
				run.report(ctx)
			}
		}()
	}
	for index := range candidates {
		if ctx.Err() != nil {
			break
		}
		indexes <- index
	}
	close(indexes)
	wait.Wait()

	files := make([]physicalFile, 0, len(candidates))
	failures := make(map[string]error)
	for index, item := range results {
		if item.ok {
			files = append(files, item.file)
		} else if item.err != nil {
			failures[candidates[index].Path] = item.err
		}
	}
	return files, failures
}

func (run *planRun) plan(ctx context.Context, candidate base.Candidate) planResult {
	if !run.collector.wasDiscovered(candidate) {
		return planResult{err: fmt.Errorf("Codex candidate was not part of the latest discovery")}
	}
	index, err := run.collector.loadIndexWithCache(ctx, candidate, run.bulk, func() {
		run.staged.Add(1)
		run.report(ctx)
	})
	if err != nil {
		return planResult{err: err}
	}
	prepared, err := candidateFor(candidate, index)
	if err != nil {
		return planResult{err: err}
	}
	return planResult{file: physicalFile{candidate: prepared, index: index}, ok: true}
}

func (run *planRun) report(ctx context.Context) {
	base.ReportPrepareProgress(ctx, base.PrepareProgress{
		Prepared: int(run.prepared.Load()), Total: run.total, Staged: int(run.staged.Load()),
	})
}

func (collector *Collector) preloadPersistentIndexScope(
	ctx context.Context, candidateCount int,
) map[string]base.DiscoveryIndexEntry {
	if candidateCount <= 1 || collector.repository == nil {
		return nil
	}
	lister, ok := collector.repository.(base.DiscoveryIndexBulkLister)
	if !ok {
		return nil
	}
	scope := base.DiscoveryIndexScope{SourceID: usage.SourceCodex,
		IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion}
	entries, err := lister.ListScope(ctx, scope)
	if err != nil {
		return nil
	}
	return entries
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
			boundary: computeReplayBoundary(file.index, byID), selected: selectedPaths[file.candidate.Path],
			continued: continuationSegment(file.candidate.Path, file.index.Header.SessionID) != ""}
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
