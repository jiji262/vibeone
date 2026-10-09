package runtime

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

// repriceProbeEnv 指向一个临时目录,里面是按 live 库探测协议拷出的 usage.db、usage.db-wal、usage.db-shm。
// 绝不能指向 ~/.vibeone 下的 live 库:外部连接会让正在运行的应用 SIGBUS。
const repriceProbeEnv = "VIBEONE_PROBE_REPRICE_DB"

// 默认跳过;只能用 -run '^TestProbeRepriceRealCopy$' 单独运行。
// 测试 HOME 是 testhome 的临时目录,价格表因此取内置的 2026-10-09 版,与新装用户一致。
func TestProbeRepriceRealCopy(t *testing.T) {
	dir := os.Getenv(repriceProbeEnv)
	if dir == "" {
		t.Skip("设置 " + repriceProbeEnv + "=<usage.db 副本所在目录> 才运行")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, repriceProbeCopyPath(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	db.AwaitStartupMaintenance()
	before := repriceProbeUnpriced(t, db)
	updater, err := pricing.NewUpdater(pricing.UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath()})
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := NewPricing(updater)
	if err != nil {
		t.Fatal(err)
	}
	count, err := adapter.RepriceStored(ctx, db, RepriceScope{Corrections: true})
	if err != nil {
		t.Fatal(err)
	}
	after := repriceProbeUnpriced(t, db)
	t.Logf("repriced=%d\nunpriced before=%v\nunpriced after=%v", count, before, after)
	for _, model := range []string{"claude-opus-5-5", "claude-sonnet-5-5", "claude-fable-5-1",
		"gpt-6-astra", "gpt-6-sol", "gpt-6.1-sol", "chatgpt/gpt-5.6-sol"} {
		if after[model] != 0 {
			t.Errorf("%s 仍有 %d 次未定价", model, after[model])
		}
	}
}

// repriceProbeCopyPath 只接受副本目录:路径(含解析符号链接后的真实路径)里任何一段是 .vibeone 就拒绝。
func repriceProbeCopyPath(t *testing.T, dir string) string {
	t.Helper()
	absolute, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{absolute, resolved} {
		if repriceProbeUnderLiveData(candidate) {
			t.Fatalf("%s=%s 指向 .vibeone 下的 live 数据,只能指向拷出来的副本目录", repriceProbeEnv, dir)
		}
	}
	return filepath.Join(resolved, "usage.db")
}

// repriceProbeUnderLiveData 判断路径里是否有一段是 live 数据目录 .vibeone。
// 不区分大小写:macOS 默认的 APFS 上 .VIBEONE、.VibeOne 就是 live 目录,EvalSymlinks 也不会把大小写规范化。
func repriceProbeUnderLiveData(path string) bool {
	return slices.ContainsFunc(strings.Split(filepath.ToSlash(path), "/"), func(segment string) bool {
		return strings.EqualFold(segment, ".vibeone")
	})
}

func repriceProbeUnpriced(t *testing.T, db *store.Store) map[string]int {
	t.Helper()
	counts := map[string]int{}
	selector := usage.RepriceSelector{Unpriced: true}
	for afterID := ""; ; {
		page, err := db.ListRepriceCandidates(context.Background(), selector, afterID, repriceListPageSize)
		if err != nil {
			t.Fatal(err)
		}
		for _, attempt := range page {
			counts[attempt.Model]++
		}
		if len(page) < repriceListPageSize {
			return counts
		}
		afterID = page[len(page)-1].ID
	}
}

// macOS 默认的 APFS 不区分大小写,.VIBEONE、.VibeOne 指向的就是 live 目录,
// EvalSymlinks 又不会把大小写规范化,所以守卫必须按不区分大小写比对路径段。
func TestRepriceProbeGuardMatchesLiveDataCaseInsensitively(t *testing.T) {
	for _, path := range []string{
		"/Users/u/.vibeone/data/usage",
		"/Users/u/.VIBEONE/data/usage",
		"/Users/u/.VibeOne/data/usage",
		"/Users/u/.vibeone",
	} {
		if !repriceProbeUnderLiveData(path) {
			t.Errorf("%s 在 live 数据目录下,应被拒绝", path)
		}
	}
	for _, path := range []string{
		"/tmp/probe-copy",
		"/Users/u/vibeone/data/usage",
		"/Users/u/.vibeone-copy/usage",
		"/Users/u/backup.vibeone/usage",
	} {
		if repriceProbeUnderLiveData(path) {
			t.Errorf("%s 不在 live 数据目录下,不应被拒绝", path)
		}
	}
}
