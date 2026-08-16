package claude

import (
	"path/filepath"
	"testing"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

// 真机事故(2026-08-16):facts-only 上线后,分页收尾仍按全长构建 raw manifest,
// 但 retainRaw=false 时 segments 为空 → "ranges do not cover total bytes",
// 每个有新内容的文件都摄入失败,扫描永远 failed。契约:facts-only 的分页收尾
// 与非分页路径同构——只发 session/facts + checkpoint,不发 artifact/manifest/观察。
func TestPagedFinalFactsOnlyEmitsNoRawEvidence(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "projects", "p", "factsonly.jsonl")
	content := `{"type":"user","timestamp":"2026-08-12T01:00:00Z","message":{"content":"prompt"}}` + "\n" +
		usageLine("factsonly-response", 3) + "\n"
	writeClaudeFile(t, path, content)
	instance, candidate := pagedClaudeCollector(t, root)

	pages := captureClaudePages(t, instance, base.ScanPageRequest{Candidate: candidate})

	var checkpoint *usage.CollectorCheckpoint
	for _, page := range pages {
		if len(page.batch.Artifacts) != 0 || len(page.batch.ArtifactManifests) != 0 ||
			len(page.batch.Observations) != 0 {
			t.Fatalf("facts-only page carries raw evidence: %#v", page.batch)
		}
		if page.batch.Checkpoint != nil {
			checkpoint = page.batch.Checkpoint
		}
	}
	if checkpoint == nil {
		t.Fatal("facts-only paged scan must still emit the final checkpoint")
	}
	if checkpoint.Offset != candidate.Size {
		t.Fatalf("checkpoint offset = %d, want %d", checkpoint.Offset, candidate.Size)
	}
}
