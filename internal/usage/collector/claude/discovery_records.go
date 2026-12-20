package claude

import (
	"context"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

type discoveryRecordWriter struct {
	ctx     context.Context
	repo    base.DiscoveryRecordRepository
	stage   base.DiscoveryRecordStage
	page    []base.DiscoveryRecord
	ordinal int64
}

func newDiscoveryRecordWriter(ctx context.Context, repository base.DiscoveryRecordRepository,
	stage base.DiscoveryRecordStage,
) *discoveryRecordWriter {
	return &discoveryRecordWriter{ctx: ctx, repo: repository, stage: stage,
		page: make([]base.DiscoveryRecord, 0, base.MaxDiscoveryRecordPage)}
}

func (writer *discoveryRecordWriter) Add(line inspectionLine, record rawRecord) error {
	key := record.usageKey()
	if record.Type != "assistant" || key == "" {
		return nil
	}
	tokens, err := normalizeUsage(record.Message.Usage)
	if err != nil {
		return nil
	}
	score, err := usageScore(tokens)
	if err != nil || score <= 0 {
		return nil
	}
	next := base.DiscoveryRecord{Ordinal: writer.ordinal, Key: discoveryKey(key),
		EndOffset: line.end, LineNumber: line.line, Score: score}
	if base.ValidateDiscoveryRecord(next) != nil {
		return nil
	}
	writer.page = append(writer.page, next)
	writer.ordinal++
	if len(writer.page) < base.MaxDiscoveryRecordPage {
		return nil
	}
	return writer.Flush()
}

// discoveryKey 把去重键折成 63 位指纹:扫描索引只拿它判等,不必为每行存上百字节的原文。
func discoveryKey(usageKey string) string {
	return usage.CompactID(usage.ComputeArtifactID([]byte(usageKey)))
}

func (writer *discoveryRecordWriter) Flush() error {
	if len(writer.page) == 0 {
		return nil
	}
	if err := writer.repo.AppendRecordPage(writer.ctx, writer.stage, writer.page); err != nil {
		return err
	}
	writer.page = writer.page[:0]
	return nil
}

func discoveryRecordCommits(planned []plannedFile) []base.DiscoveryRecordCommit {
	commits := make([]base.DiscoveryRecordCommit, 0, len(planned))
	for _, item := range planned {
		if item.commit != nil {
			commits = append(commits, *item.commit)
		}
	}
	return commits
}

func discoveryRecordStages(commits []base.DiscoveryRecordCommit) []base.DiscoveryRecordStage {
	stages := make([]base.DiscoveryRecordStage, len(commits))
	for index := range commits {
		stages[index] = commits[index].Stage
	}
	return stages
}
