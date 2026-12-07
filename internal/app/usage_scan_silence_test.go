package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/store"
)

const (
	silenceClaudeLine = `{"type":"assistant","uuid":"u-%[1]s","requestId":"r-%[1]s","sessionId":"%[2]s","timestamp":"2026-11-01T00:00:00Z","cwd":"/x","message":{"id":"m-%[1]s","role":"assistant","model":"claude-sonnet-4-5","usage":{"input_tokens":3,"output_tokens":4}}}` + "\n"
	silenceCodexHead  = `{"timestamp":"2026-11-01T00:00:00Z","type":"session_meta","payload":{"id":"%s","timestamp":"2026-11-01T00:00:00Z","cwd":"/x"}}` + "\n" +
		`{"timestamp":"2026-11-01T00:00:01Z","type":"turn_context","payload":{"model":"gpt-5"}}` + "\n"
	silenceCodexUsage = `{"timestamp":"2026-11-01T00:00:%02dZ","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%[2]d,"cached_input_tokens":0,"output_tokens":5,"reasoning_output_tokens":0,"total_tokens":%[3]d},"last_token_usage":{"input_tokens":10,"cached_input_tokens":0,"output_tokens":5,"reasoning_output_tokens":0,"total_tokens":15}}}}` + "\n"
)

// 纯跳过的后台扫描必须静默;有新增或变化的文件时,预检一开始就要报 pendingWork。
// 必须走真实采集器 + 真实库:发现期候选没有 Scope,checkpoint 按会话 ID 落库,
// 手工给夹具填好 Scope 会把两者的错配测没。
func TestRealCollectorsStaySilentWhenNothingChanged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	ctx, database, adapters := productionUsageTest(t)
	claudeRoot, codexRoot := filepath.Join(home, ".claude"), filepath.Join(home, ".codex")
	t.Setenv("CODEX_HOME", codexRoot)
	claudeFile := filepath.Join(claudeRoot, "projects", "p", "sess-a.jsonl")
	codexFile := filepath.Join(codexRoot, "sessions", "2026", "11", "01", "rollout-a.jsonl")
	codexContent := fmt.Sprintf(silenceCodexHead, "cx-a") + fmt.Sprintf(silenceCodexUsage, 2, 10, 15)
	writeSilenceFile(t, claudeFile, fmt.Sprintf(silenceClaudeLine, "1", "sess-a"))
	// 没有用量的会话、同一会话的重复副本:都不会有「自己路径」的 checkpoint 之外的活要干。
	writeSilenceFile(t, filepath.Join(claudeRoot, "projects", "p", "sess-empty.jsonl"),
		`{"type":"summary","summary":"x","leafUuid":"l"}`+"\n")
	writeSilenceFile(t, codexFile, codexContent)
	writeSilenceFile(t, filepath.Join(codexRoot, "archived_sessions", "rollout-a.jsonl"), codexContent)
	writeSilenceFile(t, filepath.Join(codexRoot, "sessions", "2026", "11", "01", "rollout-b.jsonl"),
		fmt.Sprintf(silenceCodexHead, "cx-b"))
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Roots = []string{claudeRoot}
	settings.Sources.Codex.Roots = []string{codexRoot}
	scan := silenceScanner{database: database, settings: settings, ingest: adapters.ingest}

	if got := scan.pendingSources(t, ctx); !got[usage.SourceClaude] || !got[usage.SourceCodex] {
		t.Fatalf("首扫应立刻上报待处理,got %v", got)
	}
	for pass := 2; pass <= 3; pass++ {
		if got := scan.pendingSources(t, ctx); len(got) != 0 {
			t.Fatalf("第 %d 轮没有任何变化,却上报了待处理: %v", pass, got)
		}
	}

	writeSilenceFile(t, claudeFile, fmt.Sprintf(silenceClaudeLine, "1", "sess-a")+fmt.Sprintf(silenceClaudeLine, "2", "sess-a"))
	writeSilenceFile(t, codexFile, codexContent+fmt.Sprintf(silenceCodexUsage, 3, 20, 25))
	if got := scan.pendingSources(t, ctx); !got[usage.SourceClaude] || !got[usage.SourceCodex] {
		t.Fatalf("文件追加后应立刻上报待处理,got %v", got)
	}
}

type silenceScanner struct {
	database *store.Store
	settings usage.Settings
	ingest   collector.IngestStore
	after    int64
}

// pendingSources 跑一轮扫描(每轮新建采集器,等同重启),返回本轮报过 pendingWork 或 preparing 的来源。
func (scanner *silenceScanner) pendingSources(t *testing.T, ctx context.Context) map[string]bool {
	t.Helper()
	coordinator := collector.NewCoordinator(scanner.ingest, newUsageCollectors(scanner.database)...)
	if _, err := coordinator.Run(ctx, scanner.settings); err != nil {
		t.Fatal(err)
	}
	events, err := scanner.database.ListUsageEvents(ctx, scanner.after, 256)
	if err != nil {
		t.Fatal(err)
	}
	pending := map[string]bool{}
	for _, event := range events {
		scanner.after = event.Cursor
		var payload struct {
			SourceID    string `json:"sourceId"`
			Phase       string `json:"phase"`
			PendingWork bool   `json:"pendingWork"`
		}
		if json.Unmarshal([]byte(event.Payload), &payload) == nil && (payload.PendingWork || payload.Phase == "preparing") {
			pending[payload.SourceID] = true
		}
	}
	return pending
}

func writeSilenceFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}
