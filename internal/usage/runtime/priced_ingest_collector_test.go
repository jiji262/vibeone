package runtime

import (
	"context"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
)

type historyRequestCollector struct{ batch usage.IngestBatch }

func (historyRequestCollector) ID() string { return usage.SourceCodex }

func (historyRequestCollector) Discover(
	context.Context, usage.Settings,
) ([]collector.Candidate, error) {
	identity, err := collector.NewCandidateIdentity("priced-ingest", "history")
	if err != nil {
		return nil, err
	}
	return []collector.Candidate{{Path: "/history", Scope: "history", Identity: identity,
		Size: 1, ModifiedAt: time.Now().UTC()}}, nil
}

func (source historyRequestCollector) Scan(
	context.Context, collector.Candidate, collector.Cursor,
) (usage.IngestBatch, usage.CollectReport, error) {
	return source.batch, usage.CollectReport{Status: usage.CollectStatusComplete, Imported: 1}, nil
}
