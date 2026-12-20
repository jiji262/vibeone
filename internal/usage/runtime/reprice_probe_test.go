package runtime

import (
	"context"
	"fmt"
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

// repriceProbeEnv 指向一个临时目录,里面是按 live 库探测协议拷出的 ledger.db、ledger.db-wal、ledger.db-shm。
// 绝不能指向 ~/.vibeone 下的 live 库:外部连接会让正在运行的应用 SIGBUS。
const repriceProbeEnv = "VIBEONE_PROBE_REPRICE_DB"

// 默认跳过;只能用 -run '^TestProbeRepriceRealCopy$' 单独运行。
// 测试 HOME 是 testhome 的临时目录,价格表因此取内置的 2026-10-09 版,与新装用户一致。
func TestProbeRepriceRealCopy(t *testing.T) {
	dir := os.Getenv(repriceProbeEnv)
	if dir == "" {
		t.Skip("设置 " + repriceProbeEnv + "=<ledger.db 副本所在目录> 才运行")
	}
	ctx := context.Background()
	path := repriceProbeCopyPath(t, dir)
	// 目录里没有 ledger.db 时 store.Open 会新建空库,探针会在空库上假通过。
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s=%s 里没有 ledger.db 副本: %v", repriceProbeEnv, dir, err)
	}
	db, err := store.Open(ctx, path)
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
	for _, failure := range repriceProbeFailures(after) {
		t.Error(failure)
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
	return filepath.Join(resolved, "ledger.db")
}

// repriceProbeUnderLiveData 判断路径里是否有一段是 live 数据目录 .vibeone。
// 不区分大小写:macOS 默认的 APFS 上 .VIBEONE、.VibeOne 就是 live 目录,EvalSymlinks 也不会把大小写规范化。
func repriceProbeUnderLiveData(path string) bool {
	return slices.ContainsFunc(strings.Split(filepath.ToSlash(path), "/"), func(segment string) bool {
		return strings.EqualFold(segment, ".vibeone")
	})
}

// repriceProbeOwnVendorModels 是补价后必须全部定出价的「厂商/模型」,只认模型所属厂商自己的调用。
// 经本机中继转到其他厂商模型的调用(如 provider=anthropic 的 chatgpt/gpt-5.6-sol)按 spec §2 非目标不定价,
// 只在日志里出现,不断言。
var repriceProbeOwnVendorModels = []string{
	"anthropic/claude-opus-5-5", "anthropic/claude-sonnet-5-5", "anthropic/claude-fable-5-1",
	"openai/gpt-6-astra", "openai/gpt-6-sol", "openai/gpt-6.1-sol", "openai/chatgpt/gpt-5.6-sol",
}

// repriceProbeKey 按「provider/原始模型名」计数:同一模型名下,厂商自己的调用与跨厂商调用分开统计。
func repriceProbeKey(attempt usage.NetworkAttempt) string {
	return attempt.Provider + "/" + attempt.Model
}

// repriceProbeFailures 列出补价后仍有未定价调用的「厂商/模型」。
func repriceProbeFailures(after map[string]int) []string {
	var failures []string
	for _, key := range repriceProbeOwnVendorModels {
		if after[key] != 0 {
			failures = append(failures, fmt.Sprintf("%s 仍有 %d 次未定价", key, after[key]))
		}
	}
	return failures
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
			counts[repriceProbeKey(attempt)]++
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

// 真机副本上 provider=anthropic 的 chatgpt/gpt-5.6-sol 是 Claude Code 经本机中继转到 OpenAI 模型的调用,
// 按 spec §2 非目标保持未定价,不能让探针失败;openai 自己的同名调用仍未定价才是回归。
func TestRepriceProbeAssertsOnlyOwnVendorCalls(t *testing.T) {
	after := map[string]int{}
	for _, attempt := range []usage.NetworkAttempt{
		{Provider: "anthropic", Model: "chatgpt/gpt-5.6-sol"},
		{Provider: "openai", Model: "codex-auto-review"},
	} {
		after[repriceProbeKey(attempt)]++
	}
	if failures := repriceProbeFailures(after); len(failures) != 0 {
		t.Fatalf("cross-vendor calls must not fail the probe: %v", failures)
	}
	after[repriceProbeKey(usage.NetworkAttempt{Provider: "openai", Model: "chatgpt/gpt-5.6-sol"})]++
	want := []string{"openai/chatgpt/gpt-5.6-sol 仍有 1 次未定价"}
	if failures := repriceProbeFailures(after); !slices.Equal(failures, want) {
		t.Fatalf("failures = %v, want %v", failures, want)
	}
}
