package claude

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"

	"cursor/internal/usage/usagetest"
)

func TestPagedScanRetainsOwnerAlignedRawManifest(t *testing.T) {
	usagetest.WithRawEvidence(t)
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "segmented.jsonl")
	content := `{"type":"user","timestamp":"2026-08-12T01:00:00Z","message":{"content":"prompt"}}` + "\n" +
		usageLine("segmented-response", 3) + "\n"
	writeClaudeFile(t, path, content)
	instance, candidate := pagedClaudeCollector(t, root)
	pages := captureClaudePages(t, instance, base.ScanPageRequest{Candidate: candidate})

	manifest, artifact := claudeManifestAndRoot(t, pages)
	if artifact.ID != usage.ComputeArtifactID([]byte(content)) || manifest.RootID != artifact.ID {
		t.Fatalf("segmented root = %q/%q", artifact.ID, manifest.RootID)
	}
	owners := map[string]bool{}
	for _, segment := range manifest.Segments {
		owners[segment.OwnerType+":"+segment.OwnerID] = true
	}
	sessionID := usage.CanonicalSessionID(usage.SourceClaude, "segmented")
	requestID := stableID("request", "segmented-response")
	if !owners[usage.LineSubjectSession+":"+sessionID] ||
		!owners[usage.LineSubjectRequest+":"+requestID] {
		t.Fatalf("segmented owners = %#v", owners)
	}
	assertClaudeSessionPrecedesFacts(t, pages)
}

func TestPagedScanRetainsSnapshotsAboveLegacyRawLimit(t *testing.T) {
	usagetest.WithRawEvidence(t)
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "large.jsonl")
	writeDenseClaudeJSONL(t, path, 65)
	instance, candidate := pagedClaudeCollector(t, root)
	if candidate.Size <= maxClaudeRawArtifactBytes {
		t.Fatalf("large candidate size = %d", candidate.Size)
	}
	pages := captureClaudePages(t, instance, base.ScanPageRequest{Candidate: candidate})
	manifest, artifact := claudeManifestAndRoot(t, pages)
	if manifest.TotalBytes != candidate.Size || artifact.SizeBytes != candidate.Size {
		t.Fatalf("large raw sizes = %d/%d, want %d", manifest.TotalBytes, artifact.SizeBytes, candidate.Size)
	}
	if len(manifest.Segments) < 65 {
		t.Fatalf("large raw segments = %d", len(manifest.Segments))
	}
	for _, page := range pages {
		if claudePageFacts(page.batch) > base.MaxScanPageFacts {
			t.Fatalf("large scan page facts = %d", claudePageFacts(page.batch))
		}
	}
}

type claudeCapturedPage struct {
	batch  usage.IngestBatch
	report usage.CollectReport
}

func pagedClaudeCollector(t *testing.T, root string) (*Collector, base.Candidate) {
	t.Helper()
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{},
		DesktopDataDirs: []string{}})
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("Discover() = %#v, %v", candidates, err)
	}
	prepared, err := instance.PrepareScan(context.Background(), candidates[0])
	if err != nil {
		t.Fatal(err)
	}
	return instance, prepared
}

func captureClaudePages(t *testing.T, instance *Collector, request base.ScanPageRequest) []claudeCapturedPage {
	t.Helper()
	var pages []claudeCapturedPage
	err := instance.ScanPages(context.Background(), request, func(batch usage.IngestBatch, report usage.CollectReport) error {
		if err := usage.ValidateIngestBatch(batch); err != nil {
			return err
		}
		pages = append(pages, claudeCapturedPage{batch: batch, report: report})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

func claudeManifestAndRoot(t *testing.T, pages []claudeCapturedPage) (usage.ArtifactManifest, usage.Artifact) {
	t.Helper()
	var manifest usage.ArtifactManifest
	var root usage.Artifact
	for _, page := range pages {
		for _, artifact := range page.batch.Artifacts {
			if artifact.Content == nil {
				root = artifact
			}
		}
		if len(page.batch.ArtifactManifests) != 0 {
			manifest = page.batch.ArtifactManifests[0]
		}
	}
	if manifest.RootID == "" || root.ID == "" {
		t.Fatalf("segmented manifest/root missing from %d pages", len(pages))
	}
	return manifest, root
}

func assertClaudeSessionPrecedesFacts(t *testing.T, pages []claudeCapturedPage) {
	t.Helper()
	seeded := false
	for _, page := range pages {
		seeded = seeded || len(page.batch.Sessions) != 0
		if (len(page.batch.Requests) != 0 || len(page.batch.Events) != 0) && !seeded {
			t.Fatal("Claude paged scan emitted child facts before their session")
		}
	}
}

func writeClaudeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeDenseClaudeJSONL(t *testing.T, path string, lines int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("x", 1<<20)
	for index := 0; index < lines; index++ {
		if _, err := file.WriteString(`{"type":"summary","content":"` + payload + `"}` + "\n"); err != nil {
			_ = file.Close()
			t.Fatal(err)
		}
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func claudePageFacts(batch usage.IngestBatch) int {
	return len(batch.Sessions) + len(batch.Requests) + len(batch.Attempts) + len(batch.Events) +
		len(batch.Artifacts) + len(batch.ArtifactManifests) + len(batch.Observations) +
		len(batch.LegacyDaily) + len(batch.PricingSnapshots)
}
