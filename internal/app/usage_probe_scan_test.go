package app

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/testhome"
	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/store"
)

// Manual probe: 用真实的 ~/.claude / ~/.codex 历史跑真实扫描管线, 但写进临时库,
// 所以不碰用户库、不需要 leader 锁, 可以和正在运行的应用并存。
// 带 CPU profile, 用来回答「每个候选文件的时间到底花在哪」而不是靠读代码猜。
//
//	VIBEONE_PROBE_SCAN=1 go test ./internal/app/ -run '^TestProbeRealScanHotPath$' -v -timeout 20m
//	go tool pprof -top -nodecount=30 /tmp/vibeone-scan-cpu.prof
func TestProbeRealScanHotPath(t *testing.T) {
	testhome.RealHome(t, "VIBEONE_PROBE_SCAN", "set VIBEONE_PROBE_SCAN=1 to profile a real scan into a temp database")
	budget := 120 * time.Second
	if raw := os.Getenv("VIBEONE_PROBE_SCAN_SECONDS"); raw != "" {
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
	_, pricedIngest, _, err := buildUsagePricingAdapters(database, indexedIngest, nil)
	if err != nil {
		t.Fatal(err)
	}

	// CPU profile 只覆盖了总时长的 47%——一半以上时间在阻塞(syscall/锁/IO 等待),
	// on-CPU 采样看不到。这里加一个墙钟采样器: 每 10ms 抓全部 goroutine 栈,
	// 统计扫描 goroutine 阻塞在哪个函数上。
	// 采样器自身是 stop-the-world(runtime.Stack(all=true)),会把被测对象拖慢约 3 倍,
	// 只在定位阻塞点时开启;比较吞吐时必须关掉。
	wallEnabled := os.Getenv("VIBEONE_PROBE_SCAN_WALL") != ""
	wallStop := make(chan struct{})
	wallCounts := make(map[string]int)
	var wallMu sync.Mutex
	go func() {
		if !wallEnabled {
			return
		}
		buf := make([]byte, 1<<22)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-wallStop:
				return
			case <-ticker.C:
			}
			n := runtime.Stack(buf, true)
			for _, dump := range strings.Split(string(buf[:n]), "\n\n") {
				if !strings.Contains(dump, "cursor/internal/usage") {
					continue
				}
				lines := strings.Split(dump, "\n")
				leaf := ""
				for _, line := range lines[1:] {
					if strings.HasPrefix(line, "\t") || line == "" {
						continue
					}
					name := strings.SplitN(line, "(0x", 2)[0]
					name = strings.TrimSuffix(strings.TrimSpace(name), "(...)")
					if leaf == "" {
						leaf = name
					}
					if strings.Contains(name, "cursor/internal") {
						leaf = leaf + "  <=  " + name
						break
					}
				}
				wallMu.Lock()
				wallCounts[leaf]++
				wallMu.Unlock()
			}
		}
	}()

	profile, err := os.Create("/tmp/vibeone-scan-cpu.prof")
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
	close(wallStop)
	elapsed := time.Since(started)

	wallMu.Lock()
	type wallEntry struct {
		site  string
		count int
	}
	entries := make([]wallEntry, 0, len(wallCounts))
	for site, count := range wallCounts {
		entries = append(entries, wallEntry{site, count})
	}
	wallMu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].count > entries[j].count })
	for i, entry := range entries {
		if i >= 18 {
			break
		}
		t.Logf("WALL %5d  %s", entry.count, entry.site)
	}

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
	t.Log("profile: go tool pprof -top -nodecount=30 /tmp/vibeone-scan-cpu.prof")

	// 二遍扫描:同一个库立刻再 Run 一次,量增量路径(discovery index + checkpoint)
	// 是否生效。健康状态下第二遍应为秒级——所有候选被指纹/游标跳过。
	if os.Getenv("VIBEONE_PROBE_SCAN_SECOND_PASS") != "" && runErr == nil {
		secondStarted := time.Now()
		secondReports, secondErr := collector.NewCoordinator(pricedIngest, newUsageCollectors(database)...).
			Run(ctx, usage.DefaultSettings())
		secondElapsed := time.Since(secondStarted)
		var secondCompleted, secondImported int
		for _, report := range secondReports {
			secondCompleted += report.CompletedCandidates
			secondImported += int(report.Imported)
		}
		t.Logf("SECOND-PASS elapsed=%s completed=%d imported=%d err=%v",
			secondElapsed, secondCompleted, secondImported, secondErr)
	}

	// 扫完把库拷出来,好在 t.TempDir() 清理前查表大小与字段分布。
	if keep := os.Getenv("VIBEONE_PROBE_SCAN_DB"); keep != "" {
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
