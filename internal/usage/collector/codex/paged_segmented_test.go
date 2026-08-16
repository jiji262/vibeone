package codex

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"

	"cursor/internal/usage/usagetest"
)

type capturedScanPage struct {
	batch  usage.IngestBatch
	report usage.CollectReport
}

func TestPagedScanBuildsExactOwnerAlignedRawManifest(t *testing.T) {
	usagetest.WithRawEvidence(t)
	content := baseMeta("owned-session") + "\n" +
		turnAndUsage("2026-08-09T04:00:01Z", 10, 2, 12) +
		turnAndUsage("2026-08-09T04:01:01Z", 20, 4, 24)
	home, path := writeHomeSession(t, content)
	t.Setenv("CODEX_HOME", home)
	collector := NewPersistent(nil, nil)
	pages, _ := scanAllPages(t, collector, base.Cursor{})
	manifest, root, chunks := capturedRawManifest(t, pages)
	if manifest.Generation != 1 || manifest.PreviousRootID != "" || root.ID != usage.ComputeArtifactID([]byte(content)) {
		t.Fatalf("initial raw lineage = %#v / %#v", manifest, root)
	}
	if got := joinManifestChunks(t, manifest, chunks); !bytes.Equal(got, []byte(content)) {
		t.Fatalf("segmented raw differs from %s: got %d bytes", path, len(got))
	}
	owners := map[string]bool{}
	for _, segment := range manifest.Segments {
		owners[segment.OwnerType+":"+segment.OwnerID] = true
	}
	sessionID := usage.CanonicalSessionID(usage.SourceCodex, "owned-session")
	_, firstRequest := requestIdentity("owned-session", 1)
	_, secondRequest := requestIdentity("owned-session", 2)
	for _, owner := range []string{"session:" + sessionID, "request:" + firstRequest, "request:" + secondRequest} {
		if !owners[owner] {
			t.Fatalf("raw owner %q missing from %#v", owner, owners)
		}
	}
}

func TestPagedScanPropagatesEmitErrorWithoutCheckpoint(t *testing.T) {
	home, _ := writeHomeSession(t, baseRollout("emit-error"))
	t.Setenv("CODEX_HOME", home)
	collector := NewPersistent(nil, nil)
	candidates, err := collector.Discover(context.Background(), usage.DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := collector.PrepareScan(context.Background(), candidates[0])
	if err != nil {
		t.Fatal(err)
	}
	want := errors.New("emit stopped")
	calls := 0
	err = collector.ScanPages(context.Background(), base.ScanPageRequest{Candidate: prepared}, func(batch usage.IngestBatch, _ usage.CollectReport) error {
		calls++
		if batch.Checkpoint != nil {
			t.Fatal("checkpoint reached emitter before prior page succeeded")
		}
		return want
	})
	if !errors.Is(err, want) || calls != 1 {
		t.Fatalf("ScanPages emit error/calls = %v/%d", err, calls)
	}
}

func TestPagedScanLimitsChunkPublishPageForDenseHistory(t *testing.T) {
	usagetest.WithRawEvidence(t)
	home, path := writeHomeSession(t, baseMeta("dense-session")+"\n")
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	line := `{"timestamp":"2026-08-09T04:00:01Z","type":"response_item","payload":{"content":"` +
		strings.Repeat("x", (1<<20)-256) + `"}}` + "\n"
	for index := 0; index < 65; index++ {
		if _, err := file.WriteString(line); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CODEX_HOME", home)
	pages, _ := scanAllPages(t, NewPersistent(nil, nil), base.Cursor{})
	for _, page := range pages {
		if len(page.batch.Artifacts) > maxChunkPublishPage && len(page.batch.ArtifactManifests) == 0 {
			t.Fatalf("chunk publish page = %d, want <=%d", len(page.batch.Artifacts), maxChunkPublishPage)
		}
		if scanPageFacts(page.batch) > base.MaxScanPageFacts {
			t.Fatalf("scan page facts = %d", scanPageFacts(page.batch))
		}
	}
}

func scanAllPages(t *testing.T, collector *Collector, cursor base.Cursor) ([]capturedScanPage, base.Candidate) {
	t.Helper()
	candidates, err := collector.Discover(context.Background(), usage.DefaultSettings())
	if err != nil || len(candidates) == 0 {
		t.Fatalf("Discover() = %#v, %v", candidates, err)
	}
	prepared, err := collector.PrepareScan(context.Background(), candidates[0])
	if err != nil {
		t.Fatal(err)
	}
	var pages []capturedScanPage
	err = collector.ScanPages(context.Background(), base.ScanPageRequest{Candidate: prepared, Cursor: cursor}, func(batch usage.IngestBatch, report usage.CollectReport) error {
		if err := usage.ValidateIngestBatch(batch); err != nil {
			return err
		}
		pages = append(pages, capturedScanPage{batch: batch, report: report})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return pages, prepared
}

func capturedRawManifest(t *testing.T, pages []capturedScanPage) (usage.ArtifactManifest, usage.Artifact, map[string][]byte) {
	t.Helper()
	chunks := map[string][]byte{}
	var manifest usage.ArtifactManifest
	var root usage.Artifact
	for _, page := range pages {
		for _, artifact := range page.batch.Artifacts {
			if artifact.Content != nil {
				chunks[artifact.ID] = append([]byte(nil), artifact.Content...)
			} else {
				root = artifact
			}
		}
		if len(page.batch.ArtifactManifests) > 0 {
			manifest = page.batch.ArtifactManifests[0]
		}
	}
	if manifest.RootID == "" || root.ID == "" {
		t.Fatalf("raw manifest/root missing from %d pages", len(pages))
	}
	return manifest, root, chunks
}

func joinManifestChunks(t *testing.T, manifest usage.ArtifactManifest, chunks map[string][]byte) []byte {
	t.Helper()
	var result []byte
	for _, segment := range manifest.Segments {
		content := chunks[segment.ID]
		if int64(len(content)) != segment.ByteLength {
			t.Fatalf("chunk %s bytes = %d, want %d", segment.ID, len(content), segment.ByteLength)
		}
		result = append(result, content...)
	}
	return result
}

func scanPageFacts(batch usage.IngestBatch) int {
	return len(batch.Sessions) + len(batch.Requests) + len(batch.Attempts) + len(batch.Events) +
		len(batch.Artifacts) + len(batch.ArtifactManifests) + len(batch.Observations) +
		len(batch.LegacyDaily) + len(batch.PricingSnapshots)
}
