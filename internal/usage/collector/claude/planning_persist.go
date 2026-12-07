package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

const persistedInspectionVersion = 2

type persistedInspection struct {
	Version   int    `json:"v"`
	Snapshot  string `json:"s"`
	FileStamp string `json:"t,omitempty"`
	Head      string `json:"h"`
	Tail      string `json:"l"`
	Partial   bool   `json:"p,omitempty"`
}

type plannedInspection struct {
	inspection fileInspection
	commit     *base.DiscoveryRecordCommit
}

type planBulkCache struct {
	index   map[string]base.DiscoveryIndexEntry
	active  map[string]base.DiscoveryIndexMetadata
	onStage func()
}

type inspectionPlanInput struct {
	candidate base.Candidate
	source    sourceFile
	bulk      planBulkCache
}

func (collector *Collector) preloadPlanBulkCache(ctx context.Context, candidateCount int) planBulkCache {
	if candidateCount <= 1 {
		return planBulkCache{}
	}
	var bulk planBulkCache
	scope := claudeDiscoveryScope()
	if lister, ok := collector.options.DiscoveryIndex.(base.DiscoveryIndexBulkLister); ok {
		if entries, err := lister.ListScope(ctx, scope); err == nil && entries != nil {
			bulk.index = entries
		}
	}
	if lister, ok := collector.records.(base.ActiveRecordGenerationBulkLister); ok {
		if active, err := lister.ListActiveGenerations(ctx, scope); err == nil && active != nil {
			bulk.active = active
		}
	}
	return bulk
}

func (collector *Collector) loadInspectionPlan(ctx context.Context, candidate base.Candidate,
	source sourceFile,
) (plannedInspection, error) {
	return collector.loadInspectionPlanWithCache(ctx, inspectionPlanInput{
		candidate: candidate, source: source,
	})
}

func (collector *Collector) loadInspectionPlanWithCache(ctx context.Context,
	input inspectionPlanInput,
) (plannedInspection, error) {
	candidate, source, bulk := input.candidate, input.source, input.bulk
	// 元数据全部匹配(path/size/mtime/fileID/fileStamp/parser)即直接信任,不再
	// 重读文件头尾验证 SHA。此前每个"跳过"都要 open+读头尾+散列(~1s/个),
	// 5800 个文件 = 每次启动 1.6 小时的"验证式跳过",观感就是「每次打开都重新
	// 同步」。vibe-usage 同语义:size+mtime 未变即信任。被放弃的防护是
	// 「同尺寸+同 mtime+同 inode 的原地改写」——编辑器和日志追加都会改 mtime,
	// 该场景实际不存在;真发生时 ingest 阶段的游标尾校验仍会兜底重扫。
	if cached, found := collector.cachedInspection(candidate.Path); found && inspectionMatches(cached, candidate, source) {
		return plannedInspection{inspection: cached}, nil
	}
	persisted, found, err := collector.loadPersistentInspectionWithCache(ctx, candidate, bulk.index)
	if err != nil {
		return plannedInspection{}, err
	}
	if found && inspectionMatches(persisted, candidate, source) {
		active, activeErr := collector.hasActiveRecordGenerationWithCache(ctx, candidate, bulk.active)
		if activeErr != nil {
			return plannedInspection{}, activeErr
		}
		if active {
			return plannedInspection{inspection: persisted}, nil
		}
	}
	if bulk.onStage != nil {
		bulk.onStage()
	}
	return collector.stageInspection(ctx, candidate, source)
}

func (collector *Collector) loadPersistentInspectionWithCache(ctx context.Context,
	candidate base.Candidate, bulk map[string]base.DiscoveryIndexEntry,
) (fileInspection, bool, error) {
	if bulk == nil {
		return collector.loadPersistentInspection(ctx, candidate)
	}
	meta := discoveryMetadata(candidate)
	entry, found := bulk[candidate.Path]
	if !found || !discoveryMetaMatches(entry.Metadata, meta) {
		return fileInspection{}, false, nil
	}
	inspection, err := decodeInspection(candidate, entry.Payload)
	if err == nil {
		return inspection, true, nil
	}
	if repository := collector.options.DiscoveryIndex; repository != nil {
		_ = repository.Invalidate(ctx, []base.DiscoveryIndexKey{entry.Metadata.Key()})
	}
	return fileInspection{}, false, nil
}

func (collector *Collector) hasActiveRecordGenerationWithCache(ctx context.Context,
	candidate base.Candidate, bulk map[string]base.DiscoveryIndexMetadata,
) (bool, error) {
	meta := discoveryMetadata(candidate)
	if bulk == nil {
		return collector.records.HasActiveRecordGeneration(ctx, meta)
	}
	active, found := bulk[candidate.Path]
	return found && discoveryMetaMatches(active, meta), nil
}

func discoveryMetaMatches(stored, requested base.DiscoveryIndexMetadata) bool {
	return stored.SourceID == requested.SourceID && stored.IndexVersion == requested.IndexVersion &&
		stored.ParserVersion == requested.ParserVersion && stored.Path == requested.Path &&
		stored.FileID == requested.FileID && stored.Size == requested.Size &&
		stored.ModifiedAt.Equal(requested.ModifiedAt.UTC()) && stored.ChangeToken == requested.ChangeToken
}

func (collector *Collector) stageInspection(ctx context.Context, candidate base.Candidate,
	source sourceFile,
) (plannedInspection, error) {
	stage, err := collector.records.BeginRecordStage(ctx, discoveryMetadata(candidate))
	if err != nil {
		return plannedInspection{}, fmt.Errorf("begin Claude discovery records: %w", err)
	}
	writer := newDiscoveryRecordWriter(ctx, collector.records, stage)
	inspection, err := collector.inspectCandidate(ctx, inspectCandidateInput{
		candidate: candidate, source: source, records: writer,
	})
	if err != nil {
		collector.abortInspectionStage(ctx, stage)
		return plannedInspection{}, err
	}
	payload, err := encodeInspection(inspection)
	if err != nil {
		collector.abortInspectionStage(ctx, stage)
		return plannedInspection{}, err
	}
	commit := base.DiscoveryRecordCommit{Stage: stage,
		Entry: base.DiscoveryIndexEntry{Metadata: stage.Metadata, Payload: payload}}
	// inspection 完成即持久化(单行幂等写),不等批量 CommitRecordStages。首扫的
	// prepare 阶段要一两个小时,攒到最后才写的话,中途被打断(重启/暂停)就全部
	// 作废,下次几千个文件的全文预检从零重来——真机上这就是「每次打开都从头扫」。
	// 失败只降级为"这次没提前存",批量 commit 里的 upsert 仍是正确性锚点。
	if repository := collector.options.DiscoveryIndex; repository != nil {
		_ = repository.Upsert(ctx, []base.DiscoveryIndexEntry{commit.Entry})
	}
	return plannedInspection{inspection: inspection, commit: &commit}, nil
}

func (collector *Collector) abortInspectionStage(ctx context.Context, stage base.DiscoveryRecordStage) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = collector.records.AbortRecordStages(cleanup, []base.DiscoveryRecordStage{stage})
}

func (collector *Collector) cachedInspection(path string) (fileInspection, bool) {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	inspection, found := collector.cache[path]
	return inspection, found
}

func inspectionMatches(inspection fileInspection, candidate base.Candidate, source sourceFile) bool {
	fingerprint := inspection.fingerprint
	if fingerprint.Path != candidate.Path || fingerprint.Size != candidate.Size ||
		!fingerprint.ModifiedAt.Equal(candidate.ModifiedAt) || fingerprint.ParserVersion != parserVersion {
		return false
	}
	if inspection.fileID != candidate.FileID || inspection.snapshotID == "" ||
		fingerprint.HeadSHA256 == "" || fingerprint.TailSHA256 == "" {
		return false
	}
	return inspection.fileStamp == source.fileStamp
}

func (collector *Collector) loadPersistentInspection(ctx context.Context,
	candidate base.Candidate,
) (fileInspection, bool, error) {
	repository := collector.options.DiscoveryIndex
	if repository == nil {
		return fileInspection{}, false, nil
	}
	entry, found, err := repository.Load(ctx, discoveryMetadata(candidate))
	if err != nil || !found {
		return fileInspection{}, false, err
	}
	inspection, err := decodeInspection(candidate, entry.Payload)
	if err == nil {
		return inspection, true, nil
	}
	_ = repository.Invalidate(ctx, []base.DiscoveryIndexKey{entry.Metadata.Key()})
	return fileInspection{}, false, nil
}

func discoveryMetadata(candidate base.Candidate) base.DiscoveryIndexMetadata {
	return base.DiscoveryIndexMetadata{
		SourceID: usage.SourceClaude, IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion,
		Path: candidate.Path, FileID: candidate.FileID, Size: candidate.Size,
		ModifiedAt: candidate.ModifiedAt, ChangeToken: candidate.ChangeToken,
	}
}

func encodeInspection(inspection fileInspection) ([]byte, error) {
	return json.Marshal(persistedInspection{Version: persistedInspectionVersion,
		Snapshot: inspection.snapshotID, FileStamp: inspection.fileStamp,
		Head: inspection.fingerprint.HeadSHA256, Tail: inspection.fingerprint.TailSHA256,
		Partial: inspection.partial})
}

func decodeInspection(candidate base.Candidate, payload []byte) (fileInspection, error) {
	var persisted persistedInspection
	if json.Unmarshal(payload, &persisted) != nil || persisted.Version != persistedInspectionVersion {
		return fileInspection{}, errors.New("invalid Claude discovery payload")
	}
	if persisted.Snapshot == "" || persisted.Head == "" || persisted.Tail == "" {
		return fileInspection{}, errors.New("incomplete Claude discovery payload")
	}
	fingerprint := base.FileFingerprint{Path: candidate.Path, Size: candidate.Size,
		ModifiedAt: candidate.ModifiedAt, HeadSHA256: persisted.Head,
		TailSHA256: persisted.Tail, ParserVersion: parserVersion}
	return fileInspection{fingerprint: fingerprint, snapshotID: persisted.Snapshot,
		fileID: candidate.FileID, fileStamp: persisted.FileStamp, partial: persisted.Partial}, nil
}
