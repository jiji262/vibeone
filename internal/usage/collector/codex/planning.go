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
	index, err := collector.loadIndex(ctx, candidate)
	if err != nil {
		return base.Candidate{}, err
	}
	prepared, err := candidateFor(candidate, index)
	if err != nil {
		return base.Candidate{}, err
	}
	file := physicalFile{candidate: prepared, index: index}
	collector.mu.Lock()
	defer collector.mu.Unlock()
	collector.prepared[prepared.Path] = file
	byID := indexSelectedSessions(mapFiles(collector.prepared))
	selected := collector.selectPrepared(file)
	collector.snapshots[snapshotKey(prepared)] = snapshot{
		index: index, boundary: computeReplayBoundary(index, byID), selected: selected,
	}
	return prepared, nil
}

func (collector *Collector) selectPrepared(current physicalFile) bool {
	selected := true
	for _, existing := range collector.prepared {
		if existing.candidate.Path == current.candidate.Path || existing.candidate.Scope != current.candidate.Scope {
			continue
		}
		if moreComplete(existing, current) {
			selected = false
			continue
		}
		key := snapshotKey(existing.candidate)
		value, found := collector.snapshots[key]
		if found {
			value.selected = false
			collector.snapshots[key] = value
		}
	}
	return selected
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
