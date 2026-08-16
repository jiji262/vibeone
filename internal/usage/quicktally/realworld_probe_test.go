package quicktally

import (
	"context"
	"os"
	"testing"
	"time"
)

// Manual probe: 真机全量轻扫计时。快速通道的存在意义就是分钟级出数,超过 5 分钟
// 就失去意义——这条探针给出真实数字。
//
//	CURSORHUB_PROBE_QUICKTALLY=1 go test ./internal/usage/quicktally/ -run Probe -v
func TestProbeRealQuickTally(t *testing.T) {
	if os.Getenv("CURSORHUB_PROBE_QUICKTALLY") == "" {
		t.Skip("set CURSORHUB_PROBE_QUICKTALLY=1 to time a real quick scan")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	rows := Collect(context.Background(), home, nil)
	elapsed := time.Since(started)
	var tokens int64
	sources := map[string]int{}
	for _, row := range rows {
		tokens += row.InputTokens + row.CacheReadTokens + row.CacheWriteTokens + row.OutputTokens + row.ReasoningTokens
		sources[row.SourceTool]++
	}
	t.Logf("QUICK elapsed=%s rows=%d tokens=%d sources=%v", elapsed, len(rows), tokens, sources)
}
