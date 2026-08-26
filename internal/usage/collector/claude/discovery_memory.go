package claude

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	base "cursor/internal/usage/collector"
)

const maxEphemeralDiscoveryRecords = 65_536

type ephemeralDiscoveryRecords struct {
	mu      sync.Mutex
	next    uint64
	total   int
	stages  map[string]*ephemeralDiscoveryStage
	active  map[base.DiscoveryIndexKey]string
	winners map[base.DiscoveryIndexScope]map[string]ephemeralDiscoveryWinner
}

type ephemeralDiscoveryStage struct {
	metadata base.DiscoveryIndexMetadata
	records  []base.DiscoveryRecord
	complete bool
}

type ephemeralDiscoveryWinner struct {
	path   string
	record base.DiscoveryRecord
}

func resolveDiscoveryRecords(options Options) base.DiscoveryRecordRepository {
	if options.DiscoveryRecords != nil {
		return options.DiscoveryRecords
	}
	if repository, ok := options.DiscoveryIndex.(base.DiscoveryRecordRepository); ok {
		return repository
	}
	return &ephemeralDiscoveryRecords{stages: map[string]*ephemeralDiscoveryStage{},
		active:  map[base.DiscoveryIndexKey]string{},
		winners: map[base.DiscoveryIndexScope]map[string]ephemeralDiscoveryWinner{}}
}

func (repository *ephemeralDiscoveryRecords) BeginRecordStage(ctx context.Context,
	metadata base.DiscoveryIndexMetadata,
) (base.DiscoveryRecordStage, error) {
	if err := contextError(ctx); err != nil {
		return base.DiscoveryRecordStage{}, err
	}
	metadata.ModifiedAt = metadata.ModifiedAt.UTC()
	if err := base.ValidateDiscoveryIndexMetadata(metadata); err != nil {
		return base.DiscoveryRecordStage{}, err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	if err := contextError(ctx); err != nil {
		return base.DiscoveryRecordStage{}, err
	}
	repository.next++
	stage := base.DiscoveryRecordStage{ID: fmt.Sprintf("%032x", repository.next), Metadata: metadata}
	repository.stages[stage.ID] = &ephemeralDiscoveryStage{metadata: metadata}
	return stage, nil
}

func (repository *ephemeralDiscoveryRecords) AppendRecordPage(ctx context.Context,
	stage base.DiscoveryRecordStage, records []base.DiscoveryRecord,
) error {
	if err := contextError(ctx); err != nil {
		return err
	}
	if err := base.ValidateDiscoveryRecordStage(stage); err != nil {
		return err
	}
	if err := base.ValidateDiscoveryRecordPage(records); err != nil {
		return err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	stored, err := repository.staging(stage)
	if err != nil {
		return err
	}
	if len(stored.records) > 0 && !ephemeralRecordFollows(stored.records[len(stored.records)-1], records[0]) {
		return errors.New("ephemeral discovery page order is invalid")
	}
	if repository.total+len(records) > maxEphemeralDiscoveryRecords {
		return errors.New("persistent discovery record repository is required for dense history")
	}
	stored.records = append(stored.records, records...)
	repository.total += len(records)
	return contextError(ctx)
}

func (repository *ephemeralDiscoveryRecords) CommitRecordStages(ctx context.Context,
	commits []base.DiscoveryRecordCommit,
) error {
	if err := contextError(ctx); err != nil {
		return err
	}
	if len(commits) == 0 {
		return errors.New("ephemeral discovery commit is empty")
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	for _, commit := range commits {
		if _, err := repository.staging(commit.Stage); err != nil {
			return err
		}
		if !sameDiscoveryIndexMetadata(commit.Stage.Metadata, commit.Entry.Metadata) {
			return errors.New("ephemeral discovery commit metadata differs")
		}
	}
	if err := contextError(ctx); err != nil {
		return err
	}
	touched := map[base.DiscoveryIndexScope]struct{}{}
	for _, commit := range commits {
		repository.stages[commit.Stage.ID].complete = true
		repository.active[commit.Stage.Metadata.Key()] = commit.Stage.ID
		touched[commit.Stage.Metadata.Scope()] = struct{}{}
	}
	for scope := range touched {
		repository.rebuild(scope)
	}
	repository.collectInactive()
	return nil
}

func (repository *ephemeralDiscoveryRecords) AbortRecordStages(ctx context.Context,
	stages []base.DiscoveryRecordStage,
) error {
	if err := contextError(ctx); err != nil {
		return err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	for _, stage := range stages {
		stored, err := repository.staging(stage)
		if err != nil {
			return err
		}
		repository.total -= len(stored.records)
		delete(repository.stages, stage.ID)
	}
	return contextError(ctx)
}

func (repository *ephemeralDiscoveryRecords) HasActiveRecordGeneration(ctx context.Context,
	metadata base.DiscoveryIndexMetadata,
) (bool, error) {
	if err := contextError(ctx); err != nil {
		return false, err
	}
	metadata.ModifiedAt = metadata.ModifiedAt.UTC()
	if err := base.ValidateDiscoveryIndexMetadata(metadata); err != nil {
		return false, err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	generationID, found := repository.active[metadata.Key()]
	if !found {
		return false, contextError(ctx)
	}
	generation := repository.stages[generationID]
	active := generation != nil && generation.complete &&
		sameDiscoveryIndexMetadata(generation.metadata, metadata)
	return active, contextError(ctx)
}

func (repository *ephemeralDiscoveryRecords) LoadWinnerPage(ctx context.Context,
	query base.DiscoveryWinnerQuery,
) ([]base.DiscoveryRecord, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	if err := base.ValidateDiscoveryWinnerQuery(query); err != nil {
		return nil, err
	}
	repository.mu.Lock()
	defer repository.mu.Unlock()
	var result []base.DiscoveryRecord
	for _, winner := range repository.winners[query.DiscoveryIndexScope] {
		record := winner.record
		if winner.path != query.Path || record.LineNumber <= query.AfterLine ||
			(query.EndOffset > 0 && record.EndOffset > query.EndOffset) {
			continue
		}
		result = append(result, record)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].LineNumber < result[j].LineNumber })
	if len(result) > query.Limit {
		result = result[:query.Limit]
	}
	return result, contextError(ctx)
}

func (repository *ephemeralDiscoveryRecords) WinnerDigest(ctx context.Context,
	query base.DiscoveryWinnerQuery,
) (string, error) {
	// 与 store 实现同构:O(1) 语义的聚合指纹(内存版仍遍历,但无 IO)。
	var count, sumLine, sumOffset, sumScore int64
	for {
		page, err := repository.LoadWinnerPage(ctx, query)
		if err != nil {
			return "", err
		}
		for _, record := range page {
			count++
			sumLine += record.LineNumber
			sumOffset += record.EndOffset
			sumScore += record.Score
		}
		if len(page) < query.Limit {
			return fmt.Sprintf("agg1:%d-%d-%d-%d", count, sumLine, sumOffset, sumScore), nil
		}
		query.AfterLine = page[len(page)-1].LineNumber
	}
}

// WinnerDigests 与 store 版同构:一次给出全部路径的全文件聚合指纹。
func (repository *ephemeralDiscoveryRecords) WinnerDigests(ctx context.Context,
	scope base.DiscoveryIndexScope,
) (map[string]string, error) {
	repository.mu.Lock()
	defer repository.mu.Unlock()
	type aggregate struct{ count, sumLine, sumOffset, sumScore int64 }
	totals := map[string]*aggregate{}
	for _, winner := range repository.winners[scope] {
		total := totals[winner.path]
		if total == nil {
			total = &aggregate{}
			totals[winner.path] = total
		}
		total.count++
		total.sumLine += winner.record.LineNumber
		total.sumOffset += winner.record.EndOffset
		total.sumScore += winner.record.Score
	}
	digests := make(map[string]string, len(totals))
	for path, total := range totals {
		digests[path] = fmt.Sprintf("agg1:%d-%d-%d-%d",
			total.count, total.sumLine, total.sumOffset, total.sumScore)
	}
	return digests, contextError(ctx)
}

func (repository *ephemeralDiscoveryRecords) staging(stage base.DiscoveryRecordStage) (*ephemeralDiscoveryStage, error) {
	stored, found := repository.stages[stage.ID]
	if !found || stored.complete || !sameDiscoveryIndexMetadata(stored.metadata, stage.Metadata) {
		return nil, errors.New("ephemeral discovery stage is unavailable")
	}
	return stored, nil
}

func (repository *ephemeralDiscoveryRecords) rebuild(scope base.DiscoveryIndexScope) {
	winners := map[string]ephemeralDiscoveryWinner{}
	for key, generationID := range repository.active {
		if key.DiscoveryIndexScope != scope {
			continue
		}
		for _, record := range repository.stages[generationID].records {
			next := ephemeralDiscoveryWinner{path: key.Path, record: record}
			if current, found := winners[record.Key]; !found || betterEphemeralWinner(next, current) {
				winners[record.Key] = next
			}
		}
	}
	repository.winners[scope] = winners
}

func (repository *ephemeralDiscoveryRecords) collectInactive() {
	active := make(map[string]bool, len(repository.active))
	for _, generationID := range repository.active {
		active[generationID] = true
	}
	for generationID, stage := range repository.stages {
		if stage.complete && !active[generationID] {
			repository.total -= len(stage.records)
			delete(repository.stages, generationID)
		}
	}
}

func betterEphemeralWinner(next, current ephemeralDiscoveryWinner) bool {
	if next.record.Score != current.record.Score {
		return next.record.Score > current.record.Score
	}
	if next.path != current.path {
		return next.path < current.path
	}
	return next.record.LineNumber < current.record.LineNumber
}

func ephemeralRecordFollows(previous, next base.DiscoveryRecord) bool {
	return next.Ordinal > previous.Ordinal && next.EndOffset > previous.EndOffset &&
		next.LineNumber > previous.LineNumber
}

func sameDiscoveryIndexMetadata(left, right base.DiscoveryIndexMetadata) bool {
	return left.SourceID == right.SourceID && left.IndexVersion == right.IndexVersion &&
		left.ParserVersion == right.ParserVersion && left.Path == right.Path && left.FileID == right.FileID &&
		left.Size == right.Size && left.ModifiedAt.Equal(right.ModifiedAt) && left.ChangeToken == right.ChangeToken
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return errors.New("discovery record context is required")
	}
	return ctx.Err()
}

var _ base.DiscoveryRecordRepository = (*ephemeralDiscoveryRecords)(nil)
