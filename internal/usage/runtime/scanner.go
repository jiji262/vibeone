// Package runtime connects usage collection, scheduling, and service controls.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector"
	usageService "cursor/internal/usage/service"
)

// ScanSettingsLoader is the read boundary used for each scan.
type ScanSettingsLoader interface {
	Load(context.Context) (usageService.SettingsSnapshot, error)
}

// Coordinator executes selected collectors through one persistence writer.
type Coordinator interface {
	Run(context.Context, usage.Settings, []collector.Collector) ([]usage.CollectReport, error)
}

// IndexRebuilder owns reconstruction of both fact and extracted evidence rows.
type IndexRebuilder interface {
	RebuildIndex(context.Context) error
}

type IndexRebuilderFunc func(context.Context) error

func (rebuild IndexRebuilderFunc) RebuildIndex(ctx context.Context) error {
	return rebuild(ctx)
}

// CollectorCoordinator adapts collector.Coordinator without widening its API.
type CollectorCoordinator struct {
	Store              collector.IngestStore
	BackfillSpaceGuard *collector.BackfillSpaceGuard
}

// DrainSearchIndex 把扫描期间入队的搜索索引 job 交给 store 侧消费。
func (coordinator CollectorCoordinator) DrainSearchIndex(ctx context.Context) error {
	drainer, ok := coordinator.Store.(SearchIndexDrainer)
	if !ok {
		return nil
	}
	return drainer.DrainSearchIndex(ctx)
}

func (coordinator CollectorCoordinator) Run(ctx context.Context, settings usage.Settings, sources []collector.Collector) ([]usage.CollectReport, error) {
	if coordinator.Store == nil {
		return nil, errors.New("usage collector coordinator requires a store")
	}
	if coordinator.BackfillSpaceGuard == nil {
		return nil, errors.New("usage collector coordinator requires a backfill space guard")
	}
	runner := collector.NewCoordinator(coordinator.Store, sources...)
	if err := runner.ConfigureBackfillSpaceGuard(*coordinator.BackfillSpaceGuard); err != nil {
		return nil, err
	}
	return runner.Run(ctx, settings)
}

// QuickTallySink 接收快速通道(vibe-usage 式轻解析)的桶行;store 侧按 checkpoint
// 排除已被完整管线消化的文件,数字逐文件从估计收敛为台账。
type QuickTallySink interface {
	ReplaceQuickTally(ctx context.Context, sourceTool string, rows []usage.QuickTallyRow) error
	// ListCheckpointPaths 给出已被完整管线消化的文件集合,快速通道整体跳过。
	ListCheckpointPaths(ctx context.Context) (map[string]struct{}, error)
}

type ScannerConfig struct {
	Settings       ScanSettingsLoader
	Coordinator    Coordinator
	Collectors     []collector.Collector
	IndexRebuilder IndexRebuilder
	QuickTally     QuickTallySink
	QuickCollect   func(context.Context, map[string]struct{}) []usage.QuickTallyRow
	Now            func() time.Time
}

// Scanner is the production agent.Scanner implementation.
type Scanner struct {
	settings     ScanSettingsLoader
	coordinator  Coordinator
	collectors   []collector.Collector
	rebuilder    IndexRebuilder
	quickTally   QuickTallySink
	quickCollect func(context.Context, map[string]struct{}) []usage.QuickTallyRow
	now          func() time.Time
}

func NewScanner(config ScannerConfig) (*Scanner, error) {
	if config.Settings == nil || config.Coordinator == nil || config.IndexRebuilder == nil {
		return nil, errors.New("usage scanner dependencies are required")
	}
	for _, source := range config.Collectors {
		if source == nil {
			return nil, errors.New("usage scanner collector is nil")
		}
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &Scanner{
		settings: config.Settings, coordinator: config.Coordinator,
		quickTally: config.QuickTally, quickCollect: config.QuickCollect,
		collectors: append([]collector.Collector(nil), config.Collectors...),
		rebuilder:  config.IndexRebuilder, now: config.Now,
	}, nil
}

func (scanner *Scanner) Scan(ctx context.Context, job agent.ScanJob) ([]usage.CollectReport, error) {
	if ctx == nil {
		return nil, errors.New("usage scan context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := usage.ValidateScanRequest(job.Request); err != nil {
		return nil, err
	}
	if job.Request.Mode == usage.ScanModeRebuildIndex {
		return nil, scanner.rebuilder.RebuildIndex(ctx)
	}
	return scanner.collect(ctx, job)
}

func (scanner *Scanner) collect(ctx context.Context, job agent.ScanJob) ([]usage.CollectReport, error) {
	snapshot, err := scanner.settings.Load(ctx)
	if err != nil {
		return nil, err
	}
	settings := snapshot.Settings
	if !snapshot.Exists {
		settings = usage.DefaultSettings()
	}
	if err := usage.ValidateSettings(settings); err != nil {
		return nil, fmt.Errorf("invalid usage scan settings: %w", err)
	}
	sources, err := scanner.selectCollectors(job)
	if err != nil {
		return nil, err
	}
	// 快速通道与完整扫描并行:轻解析几分钟内让 KPI/趋势/分布先出数。
	// 已 checkpoint 的文件整体排除——收敛后这条通道只剩零星新文件,
	// 不再每次扫描重读整个语料库。尽力而为——失败只意味着排除集为空
	// 退化为全量轻扫,或首扫期间少了估计值,不影响扫描本身。
	if scanner.quickTally != nil && scanner.quickCollect != nil {
		go func() {
			exclude, excludeErr := scanner.quickTally.ListCheckpointPaths(ctx)
			if excludeErr != nil {
				exclude = nil
			}
			rows := scanner.quickCollect(ctx, exclude)
			bySource := map[string][]usage.QuickTallyRow{"claude-code": {}, "codex": {}}
			for _, row := range rows {
				bySource[row.SourceTool] = append(bySource[row.SourceTool], row)
			}
			for sourceTool, sourceRows := range bySource {
				_ = scanner.quickTally.ReplaceQuickTally(ctx, sourceTool, sourceRows)
			}
		}()
	}
	reports, err := scanner.coordinator.Run(ctx, settings, sources)
	if err != nil {
		return reports, err
	}
	// 扫描完成后统一消费搜索索引 job:索引不再挡在扫描关键路径上,搜索晚一步
	// 可用。索引失败不改变扫描结果——job 是持久的,下次扫描或启动恢复会重试。
	if drainer, ok := scanner.coordinator.(interface {
		DrainSearchIndex(context.Context) error
	}); ok {
		if drainErr := drainer.DrainSearchIndex(ctx); drainErr != nil {
			return reports, nil
		}
	}
	return reports, nil
}

func (scanner *Scanner) selectCollectors(job agent.ScanJob) ([]collector.Collector, error) {
	if job.Metadata.BackfillDays < 0 {
		return nil, errors.New("usage scan backfill days cannot be negative")
	}
	if job.Metadata.History != "" && job.Metadata.History != agent.HistoryRecent && job.Metadata.History != agent.HistoryBackfill {
		return nil, fmt.Errorf("invalid usage scan history %q", job.Metadata.History)
	}
	selected := make([]collector.Collector, 0, len(scanner.collectors))
	boundaryNow := scanner.now()
	for _, source := range scanner.collectors {
		if !selectedSource(source.ID(), job.Request.SourceIDs) {
			continue
		}
		selected = append(selected, historyCollector(source, job.Metadata, boundaryNow))
	}
	return selected, nil
}

func historyCollector(source collector.Collector, metadata agent.ScanMetadata, now time.Time) collector.Collector {
	if metadata.History == "" {
		return source
	}
	filtered := &filteredCollector{Collector: source, history: metadata.History, include: func(modifiedAt time.Time) bool {
		return metadata.IncludesModifiedAt(modifiedAt, now)
	}}
	return preserveOptionalCollector(filtered)
}

func selectedSource(sourceID string, requested []string) bool {
	if len(requested) == 0 {
		return true
	}
	for _, candidate := range requested {
		if candidate == sourceID {
			return true
		}
	}
	return false
}

type filteredCollector struct {
	collector.Collector
	history agent.HistoryPhase
	include func(time.Time) bool
}

func (source *filteredCollector) IsBackfillCandidate(collector.Candidate) bool {
	return source.history == agent.HistoryBackfill
}

func (source *filteredCollector) TakeDiscoveryDiagnostics() []collector.DiscoveryDiagnostic {
	provider, ok := source.Collector.(collector.DiscoveryDiagnosticsProvider)
	if !ok {
		return nil
	}
	return provider.TakeDiscoveryDiagnostics()
}

func (source *filteredCollector) Discover(ctx context.Context, settings usage.Settings) ([]collector.Candidate, error) {
	candidates, err := source.Collector.Discover(ctx, settings)
	if err != nil {
		return nil, err
	}
	filtered := make([]collector.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if source.include(candidate.ModifiedAt) {
			filtered = append(filtered, candidate)
		}
	}
	return filtered, nil
}

var _ agent.Scanner = (*Scanner)(nil)
