package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/collector/claude"
	"cursor/internal/usage/collector/codex"
	"cursor/internal/usage/store"
)

// historyChain 是生产里的整条采集链路:扫描器 → 协调器 → 采集器 → 定价 → 账本,日志放在临时主目录里。
type historyChain struct {
	t       *testing.T
	home    string
	db      *store.Store
	scanner *Scanner
}

func newHistoryChain(t *testing.T) *historyChain {
	t.Helper()
	home := t.TempDir()
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "usage.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	projector, err := NewPricing(&catalogRuntimeStub{catalog: pricedIngestCatalog("1")})
	if err != nil {
		t.Fatal(err)
	}
	ingest, err := NewPricedIngest(db, projector)
	if err != nil {
		t.Fatal(err)
	}
	free, discovery := uint64(1<<30), store.NewDiscoveryIndexRepository(db)
	scanner := mustScanner(t, ScannerConfig{
		Settings:    &fixedSettings{settings: usage.DefaultSettings()},
		Coordinator: CollectorCoordinator{Store: ingest, BackfillSpaceGuard: testSpaceGuard(&free)},
		Collectors: []collector.Collector{
			claude.New(claude.Options{HomeDir: home, SummaryOnly: true, DiscoveryIndex: discovery, DiscoveryRecords: discovery}),
			codex.NewPersistent(discovery, nil),
		},
		IndexRebuilder: &recordingRebuilder{}, Now: time.Now,
	})
	return &historyChain{t: t, home: home, db: db, scanner: scanner}
}

func (chain *historyChain) write(path, content string) {
	chain.t.Helper()
	path = filepath.Join(chain.home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		chain.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		chain.t.Fatal(err)
	}
}

func (chain *historyChain) remove(path string) {
	chain.t.Helper()
	if err := os.Remove(filepath.Join(chain.home, path)); err != nil {
		chain.t.Fatal(err)
	}
}

func (chain *historyChain) scan() {
	chain.t.Helper()
	_, err := chain.scanner.Scan(context.Background(), agent.ScanJob{
		Request: usage.ScanRequest{Mode: usage.ScanModeScan}, Metadata: agent.ScanMetadata{
			Trigger: agent.TriggerScheduled, History: agent.HistoryRecent, BackfillDays: 90},
	})
	if err != nil {
		chain.t.Fatal(err)
	}
}

// requireCalls 核对账本里的全部调用,每次写成「时刻=输入/缓存读/输出」;请求和它的 attempt 必须是同一组数字。
func (chain *historyChain) requireCalls(want ...string) {
	chain.t.Helper()
	day := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	list, err := chain.db.ListRequests(context.Background(), usage.ListRequestsQuery{Limit: 100,
		Filter: usage.DashboardFilter{FromUTC: day, ToUTC: day.AddDate(0, 0, 1), Timezone: "UTC",
			PricingMode: usage.PricingModeSnapshot}}, nil)
	if err != nil {
		chain.t.Fatal(err)
	}
	var got []string
	for _, item := range list.Items {
		detail, err := chain.db.GetRequest(context.Background(), item.Request.ID, nil)
		if err != nil {
			chain.t.Fatal(err)
		}
		counts := tokenText(item.Request.TokenUsage)
		if len(detail.Attempts) != 1 || tokenText(detail.Attempts[0].TokenUsage) != counts {
			chain.t.Fatalf("call %s has attempts %#v", counts, detail.Attempts)
		}
		got = append(got, item.Request.StartedAt.Format("15:04:05")+"="+counts)
	}
	sort.Strings(got)
	if strings.Join(got, " ") != strings.Join(want, " ") {
		chain.t.Fatalf("stored calls\n got %v\nwant %v", got, want)
	}
}

func tokenText(tokens usage.TokenUsage) string {
	parts := make([]string, 0, 3)
	for _, value := range []*int64{tokens.InputNonCached, tokens.InputCacheRead, tokens.OutputNonReasoning} {
		if value == nil {
			parts = append(parts, "-")
		} else {
			parts = append(parts, fmt.Sprint(*value))
		}
	}
	return strings.Join(parts, "/")
}

const (
	resumedCodexSession = "01990000-0000-7000-8000-000000000001"
	firstCodexLog       = ".codex/sessions/rollout-2026-12-09T10-00-00-" + resumedCodexSession + ".jsonl"
	secondCodexLog      = ".codex/sessions/rollout-2026-12-09T11-00-00-" + resumedCodexSession +
		"_01990000-0000-7000-8000-00000000000a.jsonl"
)

// codexCount 是界面计数那一行:last 是最近一次调用的总数,total 是累计值。
func codexCount(at string, last, total int) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-09T%sZ","type":"event_msg","payload":{"type":"token_count","info":{`+
		`"last_token_usage":{"input_tokens":%d,"output_tokens":1,"total_tokens":%d},"total_token_usage":{"total_tokens":%d}}}}`,
		at, last-1, last, total)
}

// codexLog 按真实写法拼一份 Codex 日志:每次调用先有模型输出,再有落盘记录和界面计数,输入 input、输出 1。
// opening 是开头就显示的那几行,续写的文件可能先把前一个文件的最后一次计数再显示一遍。
func codexLog(opening string, input int, times ...string) string {
	lines := []string{
		`{"timestamp":"2026-12-09T10:00:00Z","type":"session_meta","payload":{"id":"` + resumedCodexSession + `","cwd":"/w"}}`,
		`{"timestamp":"2026-12-09T10:00:00Z","type":"turn_context","payload":{"model":"gpt-5.6"}}`}
	if opening != "" {
		lines = append(lines, opening)
	}
	for index, at := range times {
		total := 1000 + (index+1)*(input+1)
		lines = append(lines, `{"timestamp":"2026-12-09T`+at+`Z","type":"response_item","payload":{"type":"function_call"}}`,
			fmt.Sprintf(`{"timestamp":"2026-12-09T%sZ","type":"token_usage_record","payload":{"usage":{"input_tokens":%d,`+
				`"output_tokens":1,"total_tokens":%d},"thread_token_usage":{"total_tokens":%d}}}`, at, input, input+1, total),
			codexCount(at, input+1, total))
	}
	return strings.Join(lines, "\n") + "\n"
}

// 真机事故(2026-12-20):Codex 续写会话时另开一个文件,会话编号不变、计数从头编号。采集器把它当成原日志的副本,
// 只读记录多的那个,又按编号盖掉了先前记下的 295 次调用。
func TestScanningAResumedCodexSessionKeepsEveryCall(t *testing.T) {
	chain := newHistoryChain(t)
	chain.write(firstCodexLog, codexLog("", 100, "10:00:01", "10:00:02"))
	chain.scan()
	chain.requireCalls("10:00:01=100/0/1", "10:00:02=100/0/1")

	repeated := codexCount("11:00:00", 101, 1202)
	chain.write(secondCodexLog, codexLog(repeated, 7, "11:00:01", "11:00:02", "11:00:03"))
	kept := []string{"10:00:01=100/0/1", "10:00:02=100/0/1", "11:00:01=7/0/1", "11:00:02=7/0/1", "11:00:03=7/0/1"}
	for range 2 {
		chain.scan()
		chain.requireCalls(kept...)
	}

	chain.remove(firstCodexLog)
	chain.write(secondCodexLog, codexLog(repeated, 7, "11:00:01", "11:00:02", "11:00:03", "11:00:04"))
	chain.scan()
	chain.requireCalls(append(kept, "11:00:04=7/0/1")...)
}

// 第一次扫描时几个文件都在,不管哪个更长,都要读。旧版把最长的那个当成整个会话的日志,读取位置记的是它,
// 换成新版后前面的文件要从头读起,已经入账的不能再记一遍。
func TestScanningReadsEveryFileOfAResumedSession(t *testing.T) {
	long, short := codexLog("", 100, "10:00:01", "10:00:02", "10:00:03"), codexLog("", 7, "11:00:01")
	for name, scenario := range map[string]struct{ first, second, readBefore string }{
		"first file longer":             {first: long, second: short},
		"first file shorter":            {first: short, second: long},
		"longest file read before":      {first: short, second: long, readBefore: long},
		"longest is the first one read": {first: long, second: short, readBefore: long},
	} {
		t.Run(name, func(t *testing.T) {
			chain := newHistoryChain(t)
			if scenario.readBefore != "" {
				chain.write(firstCodexLog, scenario.readBefore)
				chain.scan()
			}
			chain.write(firstCodexLog, scenario.first)
			chain.write(secondCodexLog, scenario.second)
			for range 2 {
				chain.scan()
				chain.requireCalls("10:00:01=100/0/1", "10:00:02=100/0/1", "10:00:03=100/0/1", "11:00:01=7/0/1")
			}
		})
	}
}

// 真机事故(2026-12-20):压缩历史后新日志里留着旧消息的副本,用量清零。原始日志没了以后重扫,
// 两次调用的数字被 0 盖掉。
func TestScanningACompactedClaudeLogKeepsTheOriginalCounts(t *testing.T) {
	line := func(id, at, counts string) string {
		return `{"type":"assistant","timestamp":"2026-12-09T` + at + `Z","uuid":"` + id + `","requestId":"req_` + id +
			`","message":{"id":"msg_` + id + `","model":"claude-test","usage":{` + counts + `}}}` + "\n"
	}
	const counts = `"input_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":%d,"output_tokens":%d,` +
		`"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":855}`
	const original, compacted = ".claude/projects/p/original.jsonl", ".claude/projects/p/compacted.jsonl"
	chain := newHistoryChain(t)
	chain.write(original, line("kept", "10:00:01", fmt.Sprintf(counts, 2, 787091, 855, 1075)))
	chain.scan()
	chain.requireCalls("10:00:01=2/787091/1075")

	chain.remove(original)
	chain.write(compacted, line("kept", "10:00:01", fmt.Sprintf(counts, 0, 0, 0, 0))+
		line("next", "11:00:01", fmt.Sprintf(counts, 3, 5, 855, 4)))
	chain.scan()
	chain.requireCalls("10:00:01=2/787091/1075", "11:00:01=3/5/4")
}
