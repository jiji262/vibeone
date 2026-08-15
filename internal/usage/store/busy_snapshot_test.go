package store

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
)

// 真机 scan_runs 里 codex 那一轮是 state=failed、completed=1405/7440, 错误成片是
// "database is locked (517)"。517 是 SQLITE_BUSY_SNAPSHOT: 延迟事务先读取快照、之后
// 想升级为写时发现别人已经提交过, SQLite 立即失败 —— busy_timeout 对它完全无效。
//
// 触发者是 RecordScanProgress: 它刻意不拿 usageMutationMu(注释还写着"busy timeout
// 会序列化写入", 这句是错的), 于是能在 ingest 事务「读」与「写」之间提交, 让 ingest
// 拿到 517。扫描随即失败并停在 1405, 每次重启同样失败, 进度条因此长期冻在同一个数。
//
// 修法是让写事务 BEGIN IMMEDIATE(DSN 的 _txlock=immediate): 开事务即取写锁, 不存在
// 升级窗口, 冲突退化成 busy_timeout 等待。读路径已显式声明 ReadOnly, 驱动会跳过
// immediate(modernc tx.go:23 的 !opts.ReadOnly), 仍走 WAL 快照读, 不被写者阻塞。
func TestIngestSurvivesConcurrentUnlockedWriters(t *testing.T) {
	database := openTestStore(t)
	seedQueryFacts(t, database)
	ctx := context.Background()

	stop := make(chan struct{})
	var writers sync.WaitGroup
	writers.Add(1)
	go func() {
		defer writers.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			// 与生产同一条路径: 不持 usageMutationMu 的短事务写入。
			// 生产里该写入被节流到 1s 一次;这里 5ms 已是百倍强度,
			// 不加间歇的死循环会在全量测试的 CPU 竞争下把 busy_timeout
			// 也耗尽,那是超时(5)而非本测试要挡的升级失败(517)。
			_ = database.RecordScanProgress(ctx, usage.CollectReport{
				SourceID: "codex", Status: usage.CollectStatusComplete,
				Discovered: 7440, CompletedCandidates: 1405,
			})
			time.Sleep(5 * time.Millisecond)
		}
	}()
	t.Cleanup(func() { close(stop); writers.Wait() })

	deadline := time.Now().Add(5 * time.Second)
	for attempt := 0; time.Now().Before(deadline); attempt++ {
		artifact := incrementalArtifact(strings.Repeat("busy", attempt%7+1), time.Unix(int64(1000+attempt), 0).UTC())
		err := database.Ingest(ctx, usage.IngestBatch{Status: usage.CollectStatusComplete,
			Artifacts:    []usage.Artifact{artifact},
			Observations: []usage.Observation{incrementalObservation("busy-obs", artifact.ID)}})
		if err == nil {
			continue
		}
		// 回归目标是 SQLITE_BUSY_SNAPSHOT(517): 延迟事务升级为写失败,busy_timeout
		// 对它无效,_txlock=immediate 根治。锁等待超时(5)只是负载现象,不算回归。
		if strings.Contains(err.Error(), "(517)") {
			t.Fatalf("ingest 第 %d 次拿到 SQLITE_BUSY_SNAPSHOT: %v", attempt, err)
		}
		if !strings.Contains(err.Error(), "database is locked") {
			t.Fatalf("ingest failed: %v", err)
		}
	}
}
