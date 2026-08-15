package claude

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

type earlyUpsertProbe struct {
	*memoryDiscoveryIndex
	mu        sync.Mutex
	committed bool
	early     int
}

func (probe *earlyUpsertProbe) CommitRecordStages(ctx context.Context,
	commits []usagecollector.DiscoveryRecordCommit,
) error {
	probe.mu.Lock()
	probe.committed = true
	probe.mu.Unlock()
	return probe.memoryDiscoveryIndex.CommitRecordStages(ctx, commits)
}

func (probe *earlyUpsertProbe) Upsert(ctx context.Context, entries []usagecollector.DiscoveryIndexEntry) error {
	probe.mu.Lock()
	if !probe.committed {
		probe.early += len(entries)
	}
	probe.mu.Unlock()
	return probe.memoryDiscoveryIndex.Upsert(ctx, entries)
}

// 真机教训:预检结果(全文读+SHA256+逐行解码的产物)攒到批量 CommitRecordStages
// 才持久化,而首扫的 prepare 阶段要一两个小时——中途被打断(装包重启/暂停)就
// 全部作废,下次启动几千个文件的预检从零重来,观感「每次打开都从头扫」。
// 每个候选的 inspection 完成后必须立即 upsert 进 discovery index(单行幂等写),
// loadPersistentInspection 靠它复用;staging/winner 的批量生命周期保持不变。
func TestInspectionPersistsPerCandidateBeforeBatchCommit(t *testing.T) {
	root := t.TempDir()
	writeJSONL(t, filepath.Join(root, "projects", "p", "one.jsonl"), usageLine("early-one", 3))
	writeJSONL(t, filepath.Join(root, "projects", "p", "two.jsonl"), usageLine("early-two", 4))
	probe := &earlyUpsertProbe{memoryDiscoveryIndex: newMemoryDiscoveryIndex()}
	instance := New(Options{HomeDir: filepath.Join(t.TempDir(), "empty"), Env: map[string]string{},
		DesktopDataDirs: []string{}, DiscoveryIndex: probe, DiscoveryRecords: probe,
		Now: func() time.Time { return testTime(9) }})

	settings := usageSettingsWithRoot(root)
	candidates, err := instance.Discover(context.Background(), settings)
	if err != nil || len(candidates) != 2 {
		t.Fatalf("discovery = %d candidates, err=%v", len(candidates), err)
	}
	if err := instance.PrepareScanRun(context.Background(), candidates); err != nil {
		t.Fatal(err)
	}
	probe.mu.Lock()
	defer probe.mu.Unlock()
	if probe.early != len(candidates) {
		t.Fatalf("inspections persisted before batch commit = %d, want %d:"+
			" 中断时未 commit 的预检会全部作废", probe.early, len(candidates))
	}
}

func usageSettingsWithRoot(root string) usage.Settings {
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{root}
	return settings
}
