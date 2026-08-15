package collector

import (
	"context"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

type orderRecordingStore struct {
	*recordingStore
	mu     sync.Mutex
	order  []string
	scopes map[string]struct{}
}

func (store *orderRecordingStore) ListCheckpointScopes(context.Context, string) (map[string]struct{}, error) {
	return store.scopes, nil
}

// 真机复现:5812 个候选里 2494 个有 checkpoint(能秒跳),但排序按 mtime 新在前,
// 未扫的新文件永远插队,已扫的垫底——每轮启动都从最重的开始,进度条从 0 慢慢爬,
// 被打断时能秒跳的从没轮到(该轮 skipped=0),观感就是「每次打开都从头扫」。
// 有 checkpoint 的候选必须排在前面:先秒冲已扫部分,再啃新文件。
func TestCandidatesWithCheckpointsRunBeforeFreshFiles(t *testing.T) {
	store := &orderRecordingStore{recordingStore: newRecordingStore(),
		scopes: map[string]struct{}{"old-a": {}, "old-b": {}}}
	older := time.Unix(1000, 0).UTC()
	newest := time.Unix(9000, 0).UTC()
	candidates := []Candidate{
		{Path: "/new-big", Scope: "new-big", FileID: "new-big", Identity: testIdentity("new-big"),
			ParserVersion: "v1", Size: 1, ModifiedAt: newest},
		{Path: "/old-a", Scope: "old-a", FileID: "old-a", Identity: testIdentity("old-a"),
			ParserVersion: "v1", Size: 1, ModifiedAt: older},
		{Path: "/old-b", Scope: "old-b", FileID: "old-b", Identity: testIdentity("old-b"),
			ParserVersion: "v1", Size: 1, ModifiedAt: older.Add(time.Hour)},
	}
	source := &fakeCollector{id: "test", candidates: candidates,
		scan: func(_ context.Context, candidate Candidate, _ Cursor) (usage.IngestBatch, usage.CollectReport, error) {
			store.mu.Lock()
			store.order = append(store.order, candidate.Scope)
			store.mu.Unlock()
			return usage.IngestBatch{Status: usage.CollectStatusComplete},
				usage.CollectReport{Status: usage.CollectStatusComplete, Imported: 1}, nil
		}}

	if _, err := NewCoordinator(store, source).Run(context.Background(), usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if len(store.order) != 3 {
		t.Fatalf("processed = %v", store.order)
	}
	if store.order[2] != "new-big" {
		t.Fatalf("fresh file ran before checkpointed ones: %v", store.order)
	}
	// 已 checkpoint 的组内仍保持「新在前」的原有次序。
	if store.order[0] != "old-b" || store.order[1] != "old-a" {
		t.Fatalf("checkpointed order = %v, want [old-b old-a]", store.order)
	}
}
