package collector

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
)

type planningCollector struct {
	fakeCollector
	prepareCalls []string
	prepare      func(Candidate) Candidate
}

func (source *planningCollector) PrepareScan(ctx context.Context, candidate Candidate) (Candidate, error) {
	if err := ctx.Err(); err != nil {
		return Candidate{}, err
	}
	source.prepareCalls = append(source.prepareCalls, candidate.Path)
	if source.prepare != nil {
		candidate = source.prepare(candidate)
	}
	return candidate, nil
}

func TestCoordinatorPreflightsWholeBatchBeforePreparingScan(t *testing.T) {
	now := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	source := &planningCollector{fakeCollector: fakeCollector{id: usage.SourceCodex,
		candidates: backfillBatchCandidates(now)}}
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		t.Fatal("low-space backfill reached Scan")
		return usage.IngestBatch{}, usage.CollectReport{}, nil
	}
	free := uint64(249)
	coordinator := NewCoordinator(newRecordingStore(), source)
	coordinator.now = func() time.Time { return now }
	coordinator.batchSize = 2
	configureBatchGuard(t, coordinator, &free)

	if _, err := coordinator.Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if len(source.prepareCalls) != 0 {
		t.Fatalf("PrepareScan calls = %v, want none before whole-batch low-space preflight", source.prepareCalls)
	}
}

func TestCoordinatorPassesContextToPlannerBeforeScan(t *testing.T) {
	key := struct{}{}
	ctx := context.WithValue(context.Background(), key, "scan-context")
	candidate := Candidate{Path: "recent", Identity: testIdentity("planner-recent"), Size: 1}
	source := &planningCollector{fakeCollector: fakeCollector{id: usage.SourceCodex,
		candidates: []Candidate{candidate}}}
	source.scan = func(scanCtx context.Context, got Candidate, _ Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		if scanCtx.Value(key) != "scan-context" || got.Path != candidate.Path {
			t.Fatalf("Scan context/candidate = %v/%#v", scanCtx.Value(key), got)
		}
		return usage.IngestBatch{Status: usage.CollectStatusComplete}, usage.CollectReport{}, nil
	}

	if _, err := NewCoordinator(newRecordingStore(), source).Run(ctx, usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if len(source.prepareCalls) != 1 || source.prepareCalls[0] != candidate.Path {
		t.Fatalf("PrepareScan calls = %v", source.prepareCalls)
	}
}

func TestPlannerCanCompleteMetadataOnlyCandidateIdentity(t *testing.T) {
	candidate := Candidate{Path: "metadata-only", Size: 1, ModifiedAt: time.Now().UTC()}
	source := &planningCollector{fakeCollector: fakeCollector{id: usage.SourceCodex,
		candidates: []Candidate{candidate}}, prepare: func(prepared Candidate) Candidate {
		prepared.Identity = testIdentity("planned-identity")
		return prepared
	}}
	scans := 0
	source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
		scans++
		return usage.IngestBatch{Status: usage.CollectStatusComplete}, usage.CollectReport{}, nil
	}
	if _, err := NewCoordinator(newRecordingStore(), source).Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if scans != 1 {
		t.Fatalf("Scan calls = %d, want metadata candidate prepared then scanned", scans)
	}
}

func TestPlannerCannotChangeDiscoveryMetadata(t *testing.T) {
	base := Candidate{Path: "stable", Identity: testIdentity("stable"), ParserVersion: "parser-v1",
		FileID: "file-1", ChangeToken: "change-1", Size: 1, ModifiedAt: time.Unix(1, 0).UTC()}
	mutations := []func(*Candidate){
		func(candidate *Candidate) { candidate.FileID = "file-2" },
		func(candidate *Candidate) { candidate.ChangeToken = "change-2" },
		func(candidate *Candidate) { candidate.ParserVersion = "parser-v2" },
	}
	for index, mutate := range mutations {
		scans := 0
		source := &planningCollector{fakeCollector: fakeCollector{id: usage.SourceCodex,
			candidates: []Candidate{base}}, prepare: func(candidate Candidate) Candidate {
			mutate(&candidate)
			return candidate
		}}
		source.scan = func(context.Context, Candidate, Cursor) (usage.IngestBatch, usage.CollectReport, error) {
			scans++
			return usage.IngestBatch{}, usage.CollectReport{}, nil
		}
		if _, err := NewCoordinator(newRecordingStore(), source).Run(context.Background(), usage.DefaultSettings()); err == nil || scans != 0 {
			t.Fatalf("mutation %d Run() error/scans = %v/%d", index, err, scans)
		}
	}
}
