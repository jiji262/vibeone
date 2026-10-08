package runtime

import (
	"context"
	"reflect"
	"sort"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
)

// quickTallyRecorder 记录快速通道的替换调用;ListCheckpointPaths 返回固定排除集。
type quickTallyRecorder struct {
	replaced map[string][]usage.QuickTallyRow
	exclude  map[string]struct{}
}

func (sink *quickTallyRecorder) ReplaceQuickTally(_ context.Context, sourceTool string, rows []usage.QuickTallyRow) error {
	if sink.replaced == nil {
		sink.replaced = map[string][]usage.QuickTallyRow{}
	}
	sink.replaced[sourceTool] = rows
	return nil
}

func (sink *quickTallyRecorder) ListCheckpointPaths(context.Context) (map[string]struct{}, error) {
	return sink.exclude, nil
}

// quickCollectRecorder 记录收到的来源集合,并按集合返回每个来源一行。
type quickCollectRecorder struct {
	sources map[string]bool
	exclude map[string]struct{}
}

func (recorder *quickCollectRecorder) collect(_ context.Context, exclude map[string]struct{}, sources map[string]bool) []usage.QuickTallyRow {
	recorder.sources, recorder.exclude = sources, exclude
	var rows []usage.QuickTallyRow
	for _, tool := range []string{usage.SourceClaude, usage.SourceCodex} {
		if sources[tool] {
			rows = append(rows, usage.QuickTallyRow{Path: tool + ".jsonl", SourceTool: tool, InputTokens: 1})
		}
	}
	return rows
}

func newQuickTallyScanner(t *testing.T, sink *quickTallyRecorder, recorder *quickCollectRecorder) *Scanner {
	t.Helper()
	return mustScanner(t, ScannerConfig{
		Settings: &fixedSettings{settings: usage.DefaultSettings()}, Coordinator: &recordingCoordinator{},
		Collectors:     []collector.Collector{&candidateCollector{id: usage.SourceCodex}},
		IndexRebuilder: &recordingRebuilder{}, QuickTally: sink, QuickCollect: recorder.collect,
	})
}

func replacedTools(sink *quickTallyRecorder) []string {
	tools := make([]string, 0, len(sink.replaced))
	for tool := range sink.replaced {
		tools = append(tools, tool)
	}
	sort.Strings(tools)
	return tools
}

// 默认两个来源都开启:两个来源都轻扫、都替换,排除集原样透传(与改动前一致)。
func TestQuickTallyDefaultSettingsRefreshesBothSources(t *testing.T) {
	sink := &quickTallyRecorder{exclude: map[string]struct{}{"done.jsonl": {}}}
	recorder := &quickCollectRecorder{}
	scanner := newQuickTallyScanner(t, sink, recorder)
	scanner.refreshQuickTally(context.Background(), usage.DefaultSettings())
	want := map[string]bool{usage.SourceClaude: true, usage.SourceCodex: true}
	if !reflect.DeepEqual(recorder.sources, want) || !reflect.DeepEqual(recorder.exclude, sink.exclude) {
		t.Fatalf("轻扫来源=%v 排除集=%v", recorder.sources, recorder.exclude)
	}
	if got := replacedTools(sink); !reflect.DeepEqual(got, []string{usage.SourceClaude, usage.SourceCodex}) {
		t.Fatalf("替换的来源 = %v", got)
	}
	for tool, rows := range sink.replaced {
		if len(rows) != 1 || rows[0].SourceTool != tool {
			t.Fatalf("%s 的快速行 = %#v", tool, rows)
		}
	}
}

// 开启的来源本轮没有新行时仍替换成空集(与改动前一致:过期的快速行随之清掉)。
func TestQuickTallyEnabledSourceWithoutRowsIsStillReplaced(t *testing.T) {
	sink := &quickTallyRecorder{}
	scanner := mustScanner(t, ScannerConfig{
		Settings: &fixedSettings{settings: usage.DefaultSettings()}, Coordinator: &recordingCoordinator{},
		IndexRebuilder: &recordingRebuilder{}, QuickTally: sink,
		QuickCollect: func(context.Context, map[string]struct{}, map[string]bool) []usage.QuickTallyRow { return nil },
	})
	scanner.refreshQuickTally(context.Background(), usage.DefaultSettings())
	if got := replacedTools(sink); !reflect.DeepEqual(got, []string{usage.SourceClaude, usage.SourceCodex}) {
		t.Fatalf("替换的来源 = %v", got)
	}
}

// 关闭的来源:快速通道一个文件都不读,也不替换它已有的快速行(已统计的数据保留)。
func TestQuickTallySkipsDisabledSources(t *testing.T) {
	settings := usage.DefaultSettings()
	settings.Sources.ClaudeCode.Enabled = false
	sink := &quickTallyRecorder{}
	recorder := &quickCollectRecorder{}
	scanner := newQuickTallyScanner(t, sink, recorder)
	scanner.refreshQuickTally(context.Background(), settings)
	if recorder.sources[usage.SourceClaude] || !recorder.sources[usage.SourceCodex] {
		t.Fatalf("轻扫来源 = %v; 关闭的 Claude Code 不应被读取", recorder.sources)
	}
	if got := replacedTools(sink); !reflect.DeepEqual(got, []string{usage.SourceCodex}) {
		t.Fatalf("替换的来源 = %v; 关闭的来源不应被替换", got)
	}
}
