package claude

import (
	"context"
	"cursor/internal/usage/collector"
	"reflect"
	"testing"

	"cursor/internal/usage"
)

// 生产默认是 facts-only:完整扫描只产事实(session/requests/events/checkpoint),
// 不落任何原文证据——不发 artifact、不发 observation、不发 manifest。
// 原始 session 数据的权威副本是 ~/.claude 自己,本应用不保存第二份。
func TestFactsOnlyScanEmitsNoRawEvidence(t *testing.T) {
	root := fixturePath("projects")
	batches, reports := scanRoots(t, []string{root})
	if len(batches) != 1 || len(reports) != 1 {
		t.Fatalf("batches/reports = %d/%d, want 1/1", len(batches), len(reports))
	}
	batch := batches[0]
	if err := usage.ValidateIngestBatch(batch); err != nil {
		t.Fatal(err)
	}
	if len(batch.Sessions) != 1 || len(batch.Requests) == 0 || batch.Checkpoint == nil {
		t.Fatalf("facts = sessions %d / requests %d / checkpoint %v",
			len(batch.Sessions), len(batch.Requests), batch.Checkpoint)
	}
	if len(batch.Artifacts) != 0 || len(batch.Observations) != 0 || len(batch.ArtifactManifests) != 0 {
		t.Fatalf("raw evidence leaked: artifacts %d / observations %d / manifests %d",
			len(batch.Artifacts), len(batch.Observations), len(batch.ArtifactManifests))
	}
	for _, event := range batch.Events {
		if event.ArtifactID != "" {
			t.Fatalf("event %q references artifact %q in facts-only mode", event.ID, event.ArtifactID)
		}
	}
}

func TestSummaryScanPreservesActivityAndUsage(t *testing.T) {
	roots := []string{fixturePath("projects")}
	baseline, _ := scanRoots(t, roots)
	instance, candidates := discoverInstance(t, roots)
	instance.options.SummaryOnly = true
	batch, _, err := instance.Scan(context.Background(), candidates[0], collector.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(baseline[0].Events) == 0 || len(batch.Events) != 0 {
		t.Fatal("summary scan retained message timestamps")
	}
	if !reflect.DeepEqual(batch.Sessions, baseline[0].Sessions) || !reflect.DeepEqual(batch.Requests, baseline[0].Requests) {
		t.Fatal("summary changed usage or session activity")
	}
}
