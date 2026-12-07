package claude

import (
	"context"
	"errors"
	"runtime"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

type plannedFile struct {
	source     sourceFile
	inspection fileInspection
	candidate  base.Candidate
	commit     *base.DiscoveryRecordCommit
}

func metadataCandidates(files []sourceFile) []base.Candidate {
	candidates := make([]base.Candidate, 0, len(files))
	for _, file := range files {
		candidates = append(candidates, metadataCandidateFor(file))
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Path < candidates[j].Path })
	return candidates
}

func metadataCandidateFor(file sourceFile) base.Candidate {
	return base.Candidate{Path: file.path, FileID: file.fileID, ChangeToken: file.changeToken,
		ParserVersion: parserVersion, Size: file.fingerprint.Size, ModifiedAt: file.fingerprint.ModifiedAt}
}

func (collector *Collector) prunePersistentIndex(ctx context.Context, candidates []base.Candidate) error {
	repository := collector.options.DiscoveryIndex
	if repository == nil {
		return nil
	}
	paths := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		paths = append(paths, candidate.Path)
	}
	scope := base.DiscoveryIndexScope{SourceID: usage.SourceClaude,
		IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion}
	return repository.Prune(ctx, scope, paths)
}

// PrepareScan inspects the complete latest discovery for direct callers.
func (collector *Collector) PrepareScan(ctx context.Context, candidate base.Candidate) (base.Candidate, error) {
	if err := ctx.Err(); err != nil {
		return base.Candidate{}, err
	}
	collector.planMu.Lock()
	defer collector.planMu.Unlock()
	if prepared, found := collector.preparedCandidate(candidate); found {
		return prepared, nil
	}
	if err := collector.prepareScanRunLocked(ctx, collector.discoveredCandidates()); err != nil {
		return base.Candidate{}, err
	}
	prepared, found := collector.preparedCandidate(candidate)
	if !found {
		return base.Candidate{}, errors.New("Claude candidate was not part of the latest discovery")
	}
	return prepared, nil
}

// PrepareScanRun atomically activates every candidate that passed coordinator preflight.
func (collector *Collector) PrepareScanRun(ctx context.Context, candidates []base.Candidate) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	collector.planMu.Lock()
	defer collector.planMu.Unlock()
	if err := collector.prepareScanRunLocked(ctx, candidates); err != nil {
		return err
	}
	// 快照必须在 planning 提交(CommitRecordStages)之后拍:此后本轮只有
	// 「变化文件」的摄入会再改 winners,而那些文件在指纹核对之前就已因
	// size/mtime/snapshotID 不匹配走了重扫路径,不会消费这份快照。
	collector.preloadSkipDigests(ctx)
	return nil
}

// winnerDigestBulkLister 可选:一条 GROUP BY 算出整个 scope 全部路径的聚合指纹。
type winnerDigestBulkLister interface {
	WinnerDigests(ctx context.Context, scope base.DiscoveryIndexScope) (map[string]string, error)
}

// preloadSkipDigests 每轮扫描重建跳过判定用的指纹快照;失败回退逐文件查询。
func (collector *Collector) preloadSkipDigests(ctx context.Context) {
	collector.digestMu.Lock()
	collector.skipDigests, collector.skipDigestsOK = nil, false
	collector.digestMu.Unlock()
	lister, ok := collector.records.(winnerDigestBulkLister)
	if !ok {
		return
	}
	digests, err := lister.WinnerDigests(ctx, claudeDiscoveryScope())
	if err != nil {
		return
	}
	collector.digestMu.Lock()
	collector.skipDigests, collector.skipDigestsOK = digests, true
	collector.digestMu.Unlock()
}

// skipWinnerDigest 是 stateFromMetadata 专用的指纹读取:快照命中零 SQL;
// 快照里没有该路径 = 该文件没有任何 winner 行 = 空聚合指纹。
func (collector *Collector) skipWinnerDigest(ctx context.Context, path string, endOffset int64) (string, error) {
	collector.digestMu.RLock()
	digests, ok := collector.skipDigests, collector.skipDigestsOK
	collector.digestMu.RUnlock()
	if !ok {
		return collector.winnerDigest(ctx, path, endOffset)
	}
	digest, found := digests[path]
	if !found {
		return "agg1:0-0-0-0", nil
	}
	return digest, nil
}

func (collector *Collector) ensurePrepared(ctx context.Context,
	candidate base.Candidate,
) (base.Candidate, error) {
	if prepared, found := collector.preparedCandidate(candidate); found {
		return prepared, nil
	}
	return collector.PrepareScan(ctx, candidate)
}

func (collector *Collector) prepareScanRunLocked(ctx context.Context, candidates []base.Candidate) error {
	planned, err := collector.planCandidates(ctx, candidates)
	if err != nil {
		collector.abortPlannedStages(ctx, planned)
		return err
	}
	commits := discoveryRecordCommits(planned)
	if len(commits) > 0 {
		if err := collector.records.CommitRecordStages(ctx, commits); err != nil {
			collector.abortPlannedStages(ctx, planned)
			return err
		}
	} else if err := ctx.Err(); err != nil {
		return err
	}
	collector.commitPlan(planned)
	return nil
}

// planCandidates 并行做预检:大头是整文件读取+SHA256+逐行 JSON 解码(纯 CPU,
// 首扫实测约 35% 墙钟),worker 把它们摊到多核;discovery staging 的 SQL 写自带
// 全局互斥(store 的 usageMutationMu / 内存版的 mu),并发调用只是排队,不需要
// 额外协调。出错取消其余 worker,但已产出的 stage 必须全部返回——调用方靠返回值
// 做 abortPlannedStages,吞掉会泄漏 staging 行。
func (collector *Collector) planCandidates(ctx context.Context,
	candidates []base.Candidate,
) ([]plannedFile, error) {
	type slot struct {
		planned plannedFile
		filled  bool
	}
	bulk := collector.preloadPlanBulkCache(ctx, len(candidates))
	results := make([]slot, len(candidates))
	planCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	indexes := make(chan int)
	var wait sync.WaitGroup
	var errMu sync.Mutex
	var firstErr error
	var preparedCount, stagedCount atomic.Int64
	reportProgress := func() {
		base.ReportPrepareProgress(ctx, base.PrepareProgress{
			Prepared: int(preparedCount.Load()),
			Total:    len(candidates),
			Staged:   int(stagedCount.Load()),
		})
	}
	onStage := func() {
		stagedCount.Add(1)
		reportProgress()
	}
	bulk.onStage = onStage
	fail := func(err error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = err
		}
		errMu.Unlock()
		cancel()
	}
	workers := min(4, max(1, min(len(candidates), runtime.GOMAXPROCS(0))))
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for index := range indexes {
				planned, err := collector.planOneCandidateWithCache(planCtx, candidates[index], bulk)
				if err != nil {
					fail(err)
					return
				}
				results[index] = slot{planned: planned, filled: true}
				preparedCount.Add(1)
				reportProgress()
			}
		}()
	}
	dispatchPlanIndexes(planCtx, indexes, len(candidates))
	wait.Wait()
	planned := make([]plannedFile, 0, len(candidates))
	for _, result := range results {
		if result.filled {
			planned = append(planned, result.planned)
		}
	}
	if firstErr == nil {
		firstErr = ctx.Err()
	}
	return planned, firstErr
}

// dispatchPlanIndexes 逐个派发候选。worker 出错即退出,取消后可能一个接收者都不剩,
// 所以派发必须同时等取消,否则永久卡在发送上,占住 planMu 和扫描队列。
func dispatchPlanIndexes(ctx context.Context, indexes chan<- int, count int) {
	defer close(indexes)
	for index := range count {
		select {
		case indexes <- index:
		case <-ctx.Done():
			return
		}
	}
}

func (collector *Collector) planOneCandidate(ctx context.Context,
	candidate base.Candidate,
) (plannedFile, error) {
	return collector.planOneCandidateWithCache(ctx, candidate, planBulkCache{})
}

func (collector *Collector) planOneCandidateWithCache(ctx context.Context,
	candidate base.Candidate, bulk planBulkCache,
) (plannedFile, error) {
	source, found := collector.discoveredSource(candidate)
	if !found {
		return plannedFile{}, errors.New("Claude candidate was not part of the latest discovery")
	}
	if prepared, reusable := collector.preparedCandidate(candidate); reusable {
		return collector.reusePrepared(source, prepared), nil
	}
	inspection, err := collector.loadInspectionPlanWithCache(ctx, inspectionPlanInput{
		candidate: candidate, source: source, bulk: bulk,
	})
	if err != nil {
		return plannedFile{}, err
	}
	prepared, err := prepareCandidate(candidate, source, inspection.inspection)
	if err != nil {
		return plannedFile{}, err
	}
	return plannedFile{source: source, inspection: inspection.inspection,
		candidate: prepared, commit: inspection.commit}, nil
}

func prepareCandidate(candidate base.Candidate, source sourceFile,
	inspection fileInspection,
) (base.Candidate, error) {
	identity, err := base.NewCandidateIdentity(usage.SourceClaude, source.nativeID)
	if err != nil {
		return base.Candidate{}, err
	}
	candidate.Scope, candidate.Identity = source.nativeID, identity
	candidate.Fingerprint = inspection.fingerprint
	return candidate, nil
}

func (collector *Collector) reusePrepared(source sourceFile, prepared base.Candidate) plannedFile {
	collector.mu.RLock()
	inspection := collector.cache[source.path]
	collector.mu.RUnlock()
	return plannedFile{source: source, inspection: inspection, candidate: prepared}
}

func (collector *Collector) abortPlannedStages(ctx context.Context, planned []plannedFile) {
	stages := discoveryRecordStages(discoveryRecordCommits(planned))
	if len(stages) == 0 {
		return
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = collector.records.AbortRecordStages(cleanup, stages)
}

func (collector *Collector) commitPlan(planned []plannedFile) {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	for _, item := range planned {
		file := mergeInspection(item.source, item.inspection)
		collector.meta[file.path] = metadataFor(file)
		collector.prepared[file.path] = item.candidate
		collector.cache[file.path] = item.inspection
	}
}

func mergeInspection(source sourceFile, inspection fileInspection) sourceFile {
	source.fingerprint, source.snapshotID = inspection.fingerprint, inspection.snapshotID
	source.fileID, source.fileStamp = inspection.fileID, inspection.fileStamp
	source.partial = inspection.partial
	return source
}

func metadataFor(file sourceFile) fileMeta {
	return fileMeta{project: file.project, fallback: file.fallback, snapshotID: file.snapshotID,
		fileID: file.fileID, fileStamp: file.fileStamp, partial: file.partial}
}

func (collector *Collector) preparedCandidate(candidate base.Candidate) (base.Candidate, bool) {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	prepared, found := collector.prepared[candidate.Path]
	return prepared, found && sameDiscoveryMetadata(prepared, candidate)
}

func (collector *Collector) discoveredSource(candidate base.Candidate) (sourceFile, bool) {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	source, found := collector.discovered[candidate.Path]
	return source, found && sameDiscoveryMetadata(metadataCandidateFor(source), candidate)
}

func (collector *Collector) discoveredCandidates() []base.Candidate {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	result := make([]base.Candidate, 0, len(collector.discovered))
	for _, source := range collector.discovered {
		result = append(result, metadataCandidateFor(source))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Path < result[j].Path })
	return result
}

func sameDiscoveryMetadata(left, right base.Candidate) bool {
	return left.Path == right.Path && left.FileID == right.FileID && left.ChangeToken == right.ChangeToken &&
		left.Size == right.Size && left.ModifiedAt.Equal(right.ModifiedAt) && left.ParserVersion == right.ParserVersion
}

var _ base.ScanPlanner = (*Collector)(nil)
