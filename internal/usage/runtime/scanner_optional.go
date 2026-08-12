package runtime

import (
	"context"

	"cursor/internal/usage/collector"
)

type planningFilteredCollector struct {
	*filteredCollector
	planner collector.ScanPlanner
}

func (source *planningFilteredCollector) PrepareScan(ctx context.Context, candidate collector.Candidate) (collector.Candidate, error) {
	return source.planner.PrepareScan(ctx, candidate)
}

type pagedFilteredCollector struct {
	*filteredCollector
	paged collector.PagedScanner
}

func (source *pagedFilteredCollector) ScanPages(ctx context.Context, candidate collector.Candidate, cursor collector.Cursor, emit collector.ScanPageEmitter) error {
	return source.paged.ScanPages(ctx, candidate, cursor, emit)
}

type plannedPagedFilteredCollector struct {
	*filteredCollector
	planner collector.ScanPlanner
	paged   collector.PagedScanner
}

func (source *plannedPagedFilteredCollector) PrepareScan(ctx context.Context, candidate collector.Candidate) (collector.Candidate, error) {
	return source.planner.PrepareScan(ctx, candidate)
}

func (source *plannedPagedFilteredCollector) ScanPages(ctx context.Context, candidate collector.Candidate, cursor collector.Cursor, emit collector.ScanPageEmitter) error {
	return source.paged.ScanPages(ctx, candidate, cursor, emit)
}

func preserveOptionalCollector(source *filteredCollector) collector.Collector {
	planner, planned := source.Collector.(collector.ScanPlanner)
	paged, streams := source.Collector.(collector.PagedScanner)
	switch {
	case planned && streams:
		return &plannedPagedFilteredCollector{filteredCollector: source, planner: planner, paged: paged}
	case planned:
		return &planningFilteredCollector{filteredCollector: source, planner: planner}
	case streams:
		return &pagedFilteredCollector{filteredCollector: source, paged: paged}
	default:
		return source
	}
}
