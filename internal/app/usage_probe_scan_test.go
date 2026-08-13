package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime/pprof"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/store"
)

// Manual probe: 用真实的 ~/.claude / ~/.codex 历史跑真实扫描管线, 但写进临时库,
// 所以不碰用户库、不需要 leader 锁, 可以和正在运行的应用并存。
// 带 CPU profile, 用来回答「每个候选文件的时间到底花在哪」而不是靠读代码猜。
//
//	CURSORHUB_PROBE_SCAN=1 go test ./internal/app/ -run ProbeRealScanHotPath -v -timeout 20m
//	go tool pprof -top -nodecount=30 /tmp/cursorhub-scan-cpu.prof
func TestProbeRealScanHotPath(t *testing.T) {
	if os.Getenv("CURSORHUB_PROBE_SCAN") == "" {
		t.Skip("set CURSORHUB_PROBE_SCAN=1 to profile a real scan into a temp database")
	}
	budget := 120 * time.Second
	if raw := os.Getenv("CURSORHUB_PROBE_SCAN_SECONDS"); raw != "" {
		parsed, err := time.ParseDuration(raw + "s")
		if err != nil {
			t.Fatal(err)
		}
		budget = parsed
	}

	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	// 库必须落在用户自有目录下:store.Open 会 chmod 父目录,/tmp 归 root 会 EPERM。
	dbPath := filepath.Join(t.TempDir(), "usage.db")
	database, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	database.AwaitStartupMaintenance()

	indexedIngest, _, err := buildUsageIndexAdapters(database)
	if err != nil {
		t.Fatal(err)
	}
	_, pricedIngest, _, err := buildUsagePricingAdapters(database, indexedIngest)
	if err != nil {
		t.Fatal(err)
	}

	profile, err := os.Create("/tmp/cursorhub-scan-cpu.prof")
	if err != nil {
		t.Fatal(err)
	}
	defer profile.Close()
	if err := pprof.StartCPUProfile(profile); err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	runner := collector.NewCoordinator(pricedIngest, newUsageCollectors(database)...)
	reports, runErr := runner.Run(ctx, usage.DefaultSettings())
	pprof.StopCPUProfile()
	elapsed := time.Since(started)

	var discovered, completed, imported int
	for _, report := range reports {
		discovered += report.Discovered
		completed += report.CompletedCandidates
		imported += int(report.Imported)
	}
	t.Logf("SCAN elapsed=%s discovered=%d completed=%d imported=%d err=%v",
		elapsed, discovered, completed, imported, runErr)
	if completed > 0 {
		t.Logf("PER-CANDIDATE %s (%.1f files/min)",
			elapsed/time.Duration(completed), float64(completed)/elapsed.Minutes())
	}
	t.Log("profile: go tool pprof -top -nodecount=30 /tmp/cursorhub-scan-cpu.prof")

	// 扫完把库拷出来,好在 t.TempDir() 清理前查表大小与字段分布。
	if keep := os.Getenv("CURSORHUB_PROBE_SCAN_DB"); keep != "" {
		if err := database.Close(); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keep, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Logf("probe database copied to %s (%d bytes)", keep, len(raw))
	}
}
