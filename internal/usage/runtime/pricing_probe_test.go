package runtime

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
	"cursor/internal/usage/store"
)

// pricingProbeEnv 指向一个目录,里面是按 live 库探测协议用 cp 拷出的 ledger.db 三件套。
// 探针把它们再拷进自己的临时目录后才打开,原副本保持不动,可以反复运行。
const pricingProbeEnv = "VIBEONE_PROBE_PRICING_DB"

const (
	probeRecentWindow   = 24 * time.Hour
	probeWindowSlack    = time.Hour
	probeMicroUSDPerUSD = 1_000_000
	// 只读旁路连接:读事实表的成本列,不经 store 的桶缓存。busy_timeout 防后台写事务的瞬时锁。
	probeReaderQuery = "mode=ro&_pragma=busy_timeout(5000)"
)

// probeHistoryStart 早于任何用量记录,作「全部历史」的起点。
var probeHistoryStart = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)

const probeCommunitySource = string(pricing.CostSourceCommunity)

const probeFactsSQL = `SELECT COUNT(*),
	COALESCE(SUM(CASE WHEN cost_covered=1 THEN 1 ELSE 0 END),0),
	COALESCE(SUM(CASE WHEN cost_covered=1 AND cost_micro_usd IS NOT NULL THEN cost_micro_usd ELSE 0 END),0),
	COALESCE(SUM(CASE WHEN cost_covered=1 AND cost_source='` + probeCommunitySource + `' THEN 1 ELSE 0 END),0),
	COALESCE(SUM(CASE WHEN cost_covered=1 AND cost_source='` + probeCommunitySource + `'
		AND cost_micro_usd IS NOT NULL THEN cost_micro_usd ELSE 0 END),0)
	FROM network_attempts WHERE started_at>=? AND started_at<?`

const probeUnpricedSQL = `SELECT model, COUNT(*) FROM network_attempts
	WHERE cost_covered=0 AND started_at>=? AND started_at<? GROUP BY model`

type probeWindow struct {
	name     string
	from, to time.Time
}

// probeFacts 直接读事实表的成本列;修复前的那次读数就是库里原样存着的值。
type probeFacts struct {
	total, priced, approximate        int64
	costMicroUSD, approximateMicroUSD int64
	unpricedByModel                   map[string]int64
}

// probeResult 是一个时间窗的一次读数:事实表一份,用量页同源的看板(桶缓存)一份。
type probeResult struct {
	window probeWindow
	facts  probeFacts
	board  usage.Dashboard
}

type probeTarget struct {
	db      *store.Store
	reader  *sql.DB
	windows []probeWindow
}

// 默认跳过;只能用 -run '^TestProbePricingBeforeAfterRealCopy$' 单独运行,需要用户同意拷贝用量库。
func TestProbePricingBeforeAfterRealCopy(t *testing.T) {
	source := os.Getenv(pricingProbeEnv)
	if source == "" {
		t.Skip("设置 " + pricingProbeEnv + "=<ledger.db 三件套副本所在目录> 才运行")
	}
	ctx := context.Background()
	adapter := probePricing(ctx, t)
	target := openProbeTarget(ctx, t, copyProbeDatabase(t, source))
	before := measureProbe(ctx, t, target)
	started := time.Now()
	count, err := adapter.RepriceStored(ctx, target.db, RepriceScope{Corrections: true, Community: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("RepriceStored 写回 %d 行,用时 %s", count, time.Since(started).Round(time.Millisecond))
	after := measureProbe(ctx, t, target)
	for index := range before {
		logProbeComparison(t, before[index], after[index])
		checkProbeInvariants(t, before[index], after[index])
	}
}

// probePricing 换一个全新的临时 HOME:精选表取随应用内置的版本,社区价格表取随应用附带的子集,
// 与新装用户一致;生产拉取在测试进程里本来就被禁止,这里也不会联网。
func probePricing(ctx context.Context, t *testing.T) *Pricing {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	fetcher, err := pricing.NewCommunityFetcher(pricing.CommunityFetcherConfig{})
	if err != nil {
		t.Fatal(err)
	}
	updater, err := pricing.NewUpdater(pricing.UpdateConfig{CatalogPath: appdata.UsagePriceCatalogPath(), Community: fetcher})
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := updater.CurrentCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	status, err := updater.CommunityStatus(ctx)
	if err != nil || !status.Bundled {
		t.Fatalf("社区价格表应是随应用附带的副本: %#v, %v", status, err)
	}
	t.Logf("精选表 %s;社区价格表内置副本 %s,%d 个模型", catalog.Version, status.Version, status.Entries)
	adapter, err := NewPricing(updater)
	if err != nil {
		t.Fatal(err)
	}
	return adapter
}

func openProbeTarget(ctx context.Context, t *testing.T, path string) probeTarget {
	t.Helper()
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	// 启动对账在后台跑,读数前必须等它结束(common-mistakes「启动维护」)。
	db.AwaitStartupMaintenance()
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: probeReaderQuery}).String()
	reader, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	return probeTarget{db: db, reader: reader, windows: probeWindows(time.Now().UTC())}
}

func probeWindows(now time.Time) []probeWindow {
	end := now.Add(probeWindowSlack)
	return []probeWindow{
		{name: "最近 24 小时", from: now.Add(-probeRecentWindow), to: end},
		{name: "全部历史", from: probeHistoryStart, to: end},
	}
}

// measureProbe 第一次调用时看板会为 UTC 建桶缓存;之后补价的增量桶重建就作用在这份缓存上。
func measureProbe(ctx context.Context, t *testing.T, target probeTarget) []probeResult {
	t.Helper()
	results := make([]probeResult, 0, len(target.windows))
	for _, window := range target.windows {
		facts, err := readProbeFacts(ctx, target.reader, window)
		if err != nil {
			t.Fatal(err)
		}
		filter := usage.DashboardFilter{FromUTC: window.from, ToUTC: window.to,
			Timezone: "UTC", PricingMode: usage.PricingModeSnapshot}
		board, err := target.db.GetDashboard(ctx, filter, store.QueryOptions{})
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, probeResult{window: window, facts: facts, board: board})
	}
	return results
}

func readProbeFacts(ctx context.Context, reader *sql.DB, window probeWindow) (probeFacts, error) {
	from, to := window.from.UnixMicro(), window.to.UnixMicro()
	facts := probeFacts{unpricedByModel: map[string]int64{}}
	err := reader.QueryRowContext(ctx, probeFactsSQL, from, to).Scan(&facts.total, &facts.priced,
		&facts.costMicroUSD, &facts.approximate, &facts.approximateMicroUSD)
	if err != nil {
		return probeFacts{}, err
	}
	rows, err := reader.QueryContext(ctx, probeUnpricedSQL, from, to)
	if err != nil {
		return probeFacts{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var model string
		var count int64
		if err := rows.Scan(&model, &count); err != nil {
			return probeFacts{}, err
		}
		facts.unpricedByModel[model] = count
	}
	return facts, rows.Err()
}

func logProbeComparison(t *testing.T, before, after probeResult) {
	t.Helper()
	b, a := before.facts, after.facts
	t.Logf("[%s] 调用 %d 次", before.window.name, a.total)
	t.Logf("  费用合计       %s → %s", probeUSD(b.costMicroUSD), probeUSD(a.costMicroUSD))
	t.Logf("  已定价         %d → %d", b.priced, a.priced)
	t.Logf("  近似(社区价)   %d → %d,金额 %s → %s", b.approximate, a.approximate,
		probeUSD(b.approximateMicroUSD), probeUSD(a.approximateMicroUSD))
	t.Logf("  未定价         %d → %d", b.total-b.priced, a.total-a.priced)
	bc, ac := before.board.PriceCoverage, after.board.PriceCoverage
	t.Logf("  用量页看板     费用 %s → %s,已定价 %d/%d → %d/%d,近似 %d → %d",
		probeUSD(before.board.KnownCostMicroUSD), probeUSD(after.board.KnownCostMicroUSD),
		bc.PricedAttempts, bc.TotalAttempts, ac.PricedAttempts, ac.TotalAttempts,
		bc.ApproximateAttempts, ac.ApproximateAttempts)
	for _, model := range probeUnpricedModels(b, a) {
		label := model
		if label == "" {
			label = "(空模型名)"
		}
		t.Logf("  未定价 %-40s %d → %d", label, b.unpricedByModel[model], a.unpricedByModel[model])
	}
}

// probeUnpricedModels 按修复前的未定价次数从多到少,列出两次读数里出现过的模型。
func probeUnpricedModels(before, after probeFacts) []string {
	models := make([]string, 0, len(before.unpricedByModel)+len(after.unpricedByModel))
	for model := range before.unpricedByModel {
		models = append(models, model)
	}
	for model := range after.unpricedByModel {
		if _, seen := before.unpricedByModel[model]; !seen {
			models = append(models, model)
		}
	}
	slices.SortFunc(models, func(left, right string) int {
		return cmp.Or(cmp.Compare(before.unpricedByModel[right], before.unpricedByModel[left]), strings.Compare(left, right))
	})
	return models
}

// checkProbeInvariants:补价只改成本列,不增删调用;写回只认「新结果已定价」,所以已定价只增不减;
// 全部历史窗口里,看板(桶缓存,增量重建)与事实表的费用变化必须相同,否则增量桶重建漏了行。
func checkProbeInvariants(t *testing.T, before, after probeResult) {
	t.Helper()
	name := before.window.name
	if after.facts.total != before.facts.total {
		t.Errorf("[%s] 调用总数变了: %d → %d", name, before.facts.total, after.facts.total)
	}
	if after.facts.priced < before.facts.priced {
		t.Errorf("[%s] 已定价变少: %d → %d", name, before.facts.priced, after.facts.priced)
	}
	if !before.window.from.Equal(probeHistoryStart) {
		return
	}
	factsDelta := after.facts.costMicroUSD - before.facts.costMicroUSD
	boardDelta := after.board.KnownCostMicroUSD - before.board.KnownCostMicroUSD
	if factsDelta != boardDelta {
		t.Errorf("[%s] 看板费用变化 %s 与事实表 %s 不一致", name, probeUSD(boardDelta), probeUSD(factsDelta))
	}
}

func probeUSD(microUSD int64) string {
	return fmt.Sprintf("$%.2f", float64(microUSD)/probeMicroUSDPerUSD)
}
