package runtime

import (
	"context"

	"cursor/internal/usage/collector"
)

type planningFilteredCollector struct {
	*filteredCollector
	planner collector.ScanPlanner
}

type scanRunPlanner interface {
	PrepareScanRun(context.Context, []collector.Candidate) error
}

type runPlannerForwarder struct {
	planner scanRunPlanner
}

func (forwarder runPlannerForwarder) PrepareScanRun(
	ctx context.Context, candidates []collector.Candidate,
) error {
	return forwarder.planner.PrepareScanRun(ctx, candidates)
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

type runFilteredCollector struct {
	*filteredCollector
	runPlannerForwarder
}

type runPlanningFilteredCollector struct {
	*planningFilteredCollector
	runPlannerForwarder
}

type runPagedFilteredCollector struct {
	*pagedFilteredCollector
	runPlannerForwarder
}

type runPlannedPagedFilteredCollector struct {
	*plannedPagedFilteredCollector
	runPlannerForwarder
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
	runPlanner, plansRun := source.Collector.(scanRunPlanner)
	forwarder := runPlannerForwarder{planner: runPlanner}
	switch {
	case plansRun && planned && streams:
		filtered := &plannedPagedFilteredCollector{filteredCollector: source, planner: planner, paged: paged}
		return &runPlannedPagedFilteredCollector{plannedPagedFilteredCollector: filtered,
			runPlannerForwarder: forwarder}
	case plansRun && planned:
		filtered := &planningFilteredCollector{filteredCollector: source, planner: planner}
		return &runPlanningFilteredCollector{planningFilteredCollector: filtered,
			runPlannerForwarder: forwarder}
	case plansRun && streams:
		filtered := &pagedFilteredCollector{filteredCollector: source, paged: paged}
		return &runPagedFilteredCollector{pagedFilteredCollector: filtered,
			runPlannerForwarder: forwarder}
	case plansRun:
		return &runFilteredCollector{filteredCollector: source, runPlannerForwarder: forwarder}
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
