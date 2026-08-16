package codex

import (
	"testing"

	"cursor/internal/usage"
)

// 与 claude 侧同一事故的孪生洞:facts-only 下 codex 分页收尾也按全长构建
// raw manifest,segments 为空必然校验失败。契约:不发 artifact/manifest/观察,
// 只发 session + checkpoint。
func TestCodexPagedFinalFactsOnlyEmitsNoRawEvidence(t *testing.T) {
	home, _ := writeHomeSession(t, baseRollout("factsonly"))
	t.Setenv("CODEX_HOME", home)
	collector := NewPersistent(nil, nil)

	pages, _ := scanAllPages(t, collector, usage.CollectorCheckpoint{})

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
}
