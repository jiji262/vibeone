package runtime

import (
	"context"

	"cursor/internal/usage"
)

// QuickCollectFunc 轻扫 sources 中开启的来源;未开启的来源一个文件都不读。
type QuickCollectFunc func(ctx context.Context, exclude map[string]struct{}, sources map[string]bool) []usage.QuickTallyRow

// refreshQuickTally 只轻扫并替换设置里开启的来源。关闭的来源既不读文件,也不替换
// 它已有的快速行——与完整管线(coordinator 按 sourceEnabled 跳过)同一口径,已统计的数据保留。
func (scanner *Scanner) refreshQuickTally(ctx context.Context, settings usage.Settings) {
	exclude, err := scanner.quickTally.ListCheckpointPaths(ctx)
	if err != nil {
		exclude = nil
	}
	sources := quickTallySources(settings)
	bySource := make(map[string][]usage.QuickTallyRow, len(sources))
	for sourceTool, enabled := range sources {
		if enabled {
			bySource[sourceTool] = []usage.QuickTallyRow{}
		}
	}
	for _, row := range scanner.quickCollect(ctx, exclude, sources) {
		if rows, ok := bySource[row.SourceTool]; ok {
			bySource[row.SourceTool] = append(rows, row)
		}
	}
	for sourceTool, rows := range bySource {
		_ = scanner.quickTally.ReplaceQuickTally(ctx, sourceTool, rows)
	}
}

func quickTallySources(settings usage.Settings) map[string]bool {
	return map[string]bool{
		usage.SourceClaude: settings.Sources.ClaudeCode.Enabled,
		usage.SourceCodex:  settings.Sources.Codex.Enabled,
	}
}
