package store

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

type immediateFailingExportPublisher struct {
	err error
}

func (publisher immediateFailingExportPublisher) Put(context.Context, io.Reader) (usage.Artifact, error) {
	return usage.Artifact{}, publisher.err
}

type cancelingExportPublisher struct {
	cancel context.CancelFunc
	err    error
}

func (publisher cancelingExportPublisher) Put(context.Context, io.Reader) (usage.Artifact, error) {
	time.Sleep(25 * time.Millisecond)
	publisher.cancel()
	return usage.Artifact{}, publisher.err
}

func TestExportUsesSharedFilterAndPersistsArtifactReference(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	publisher := &fakeArtifactPublisher{result: usage.Artifact{ID: "sha256:export", SizeBytes: 1}}
	db.publisher = publisher
	result, err := db.Export(context.Background(), usage.ExportRequest{Filter: queryTestFilter(), Format: "json"}, ExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	content := string(publisher.content)
	if result.Artifact.ID != "sha256:export" || !strings.Contains(content, "session-parent") || !strings.Contains(content, "request-1") {
		t.Fatalf("export result/content = %#v/%s", result, content)
	}
	if rowCount(t, db, "artifact_refs") != 1 || rowCount(t, db, "artifacts") != 1 {
		t.Fatalf("export artifact/ref counts = %d/%d", rowCount(t, db, "artifacts"), rowCount(t, db, "artifact_refs"))
	}
}

func TestExportReplacesPreviousArtifactForSameScope(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	publisher := &sequenceExportPublisher{artifacts: []usage.Artifact{
		{ID: exportArtifactID("a"), SizeBytes: 1}, {ID: exportArtifactID("b"), SizeBytes: 1},
	}}
	db.publisher = publisher
	request := usage.ExportRequest{Filter: queryTestFilter(), Format: "json"}
	first, err := db.Export(context.Background(), request, ExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.Export(context.Background(), request, ExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Artifact.ID == second.Artifact.ID || rowCount(t, db, "artifact_refs") != 1 || rowCount(t, db, "artifacts") != 1 {
		t.Fatalf("export retention artifacts=%s/%s refs=%d artifacts=%d", first.Artifact.ID, second.Artifact.ID, rowCount(t, db, "artifact_refs"), rowCount(t, db, "artifacts"))
	}
	var retained string
	if err := db.db.QueryRow(`SELECT artifact_id FROM artifact_refs WHERE entity_type='export'`).Scan(&retained); err != nil || retained != second.Artifact.ID {
		t.Fatalf("retained export artifact=%q err=%v", retained, err)
	}
}

func TestCanceledExportCleansPublishedOrphan(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ctx, cancel := context.WithCancel(context.Background())
	publisher := &cancelAfterExportPublisher{blobs: NewBlobStore(), cancel: cancel}
	db.publisher = publisher
	_, err := db.Export(ctx, usage.ExportRequest{Filter: queryTestFilter(), Format: "json"}, ExportOptions{})
	if !errors.Is(err, context.Canceled) || publisher.artifact.ID == "" {
		t.Fatalf("canceled export error/artifact = %v/%#v", err, publisher.artifact)
	}
	if reader, err := NewBlobStore().Open(context.Background(), publisher.artifact.ID); err == nil {
		_ = reader.Close()
		t.Fatal("canceled export left an orphan artifact")
	}
}

type cancelAfterExportPublisher struct {
	blobs    BlobStore
	cancel   context.CancelFunc
	artifact usage.Artifact
}

func (publisher *cancelAfterExportPublisher) Put(ctx context.Context, source io.Reader) (usage.Artifact, error) {
	artifact, err := publisher.blobs.Put(ctx, source)
	publisher.artifact = artifact
	publisher.cancel()
	return artifact, err
}

type sequenceExportPublisher struct {
	artifacts []usage.Artifact
	index     int
}

func (publisher *sequenceExportPublisher) Put(_ context.Context, source io.Reader) (usage.Artifact, error) {
	_, _ = io.ReadAll(source)
	artifact := publisher.artifacts[publisher.index]
	publisher.index++
	return artifact, nil
}

func exportArtifactID(suffix string) string {
	return "sha256:" + strings.Repeat(suffix, 64)
}

func TestExportStopsEncodingAtMaxBytes(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	publisher := &fakeArtifactPublisher{result: usage.Artifact{ID: "sha256:oversize", SizeBytes: 1}}
	db.publisher = publisher
	_, err := db.Export(context.Background(), usage.ExportRequest{Filter: queryTestFilter(), Format: "json"},
		ExportOptions{MaxBytes: 32})
	if !errors.Is(err, ErrExportTooLarge) {
		t.Fatalf("small export limit error = %v", err)
	}
	if rowCount(t, db, "artifacts") != 0 || len(publisher.content) > 32 {
		t.Fatalf("oversize export persisted/content=%d", len(publisher.content))
	}
}

func TestExportUnblocksEncoderWhenPublisherReturnsWithoutReading(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	publishErr := errors.New("publisher stopped before reading")
	db.publisher = immediateFailingExportPublisher{err: publishErr}
	err := exportWithin(t, db, context.Background())
	if !errors.Is(err, publishErr) {
		t.Fatalf("export error = %v, want publisher error", err)
	}
	if !strings.Contains(err.Error(), "publish usage export") {
		t.Fatalf("export error lost publisher context: %v", err)
	}
}

func TestExportDeterministicallyJoinsPublisherAndContextErrors(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	ctx, cancel := context.WithCancel(context.Background())
	publishErr := errors.New("publisher stopped before reading")
	db.publisher = cancelingExportPublisher{cancel: cancel, err: publishErr}
	err := exportWithin(t, db, ctx)
	if !errors.Is(err, publishErr) || !errors.Is(err, context.Canceled) {
		t.Fatalf("export error = %v, want publisher and context errors", err)
	}
	if !strings.HasPrefix(err.Error(), "publish usage export") {
		t.Fatalf("export error order/context = %v", err)
	}
}

func TestNormalizeExportEncodeErrorPreservesIndependentCauses(t *testing.T) {
	independentErr := errors.New("independent encoder failure")
	tests := []struct {
		name       string
		encodeErr  error
		publishErr error
		contextErr error
	}{
		{"close signal", errors.Join(errExportPublisherStoppedReading, independentErr), errors.New("publish"), nil},
		{"context", errors.Join(context.Canceled, independentErr), nil, context.Canceled},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := normalizeExportEncodeError(test.encodeErr, test.publishErr, test.contextErr)
			if !errors.Is(got, independentErr) {
				t.Fatalf("normalized error = %v, want independent encoder cause", got)
			}
		})
	}
}

func exportWithin(t *testing.T, db *Store, ctx context.Context) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := db.Export(ctx, usage.ExportRequest{
			Filter: queryTestFilter(),
			Format: "json",
		}, ExportOptions{})
		done <- err
	}()
	// 挂起守卫:回归表现为 Export 永久阻塞在 <-encoded,预算只决定失败要等多久。
	select {
	case err := <-done:
		return err
	case <-time.After(hangGuardTimeout):
		t.Fatal("export blocked after publisher returned without reading")
		return nil
	}
}

func TestCSVExportsDailyLedgerRows(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	publisher := &fakeArtifactPublisher{result: usage.Artifact{ID: "sha256:export", SizeBytes: 1}}
	db.publisher = publisher
	filter := queryTestFilter()
	_, err := db.Export(context.Background(), usage.ExportRequest{Filter: filter, Format: "csv"}, ExportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	data, err := csv.NewReader(bytes.NewReader(publisher.content)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	records, err := db.ListDailyRecords(context.Background(), usage.ListDailyRecordsQuery{Filter: filter})
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 2 || len(data) != 1+len(records.Items) || data[0][0] != "date" || data[1][0] != records.Items[0].Date {
		t.Fatalf("unexpected daily CSV: %v", data)
	}
}

func TestDailyExportRejectsInvalidatedCache(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	filter := queryTestFilter()
	if err := db.ensureBucketCache(ctx, filter.Timezone, defaultAggregationVersion); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec("DELETE FROM bucket_cache_timezones"); err != nil {
		t.Fatal(err)
	}
	var csv bytes.Buffer
	if err := db.encodeExportSnapshot(ctx, usage.ExportRequest{Filter: filter, Format: "csv"}, &csv); err == nil || csv.Len() != 0 {
		t.Fatalf("invalidated cache exported %d bytes with error %v", csv.Len(), err)
	}
}
