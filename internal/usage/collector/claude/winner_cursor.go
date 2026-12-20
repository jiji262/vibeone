package claude

import (
	"context"
	"strings"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

type winnerCursor struct {
	ctx        context.Context
	repository base.DiscoveryRecordRepository
	query      base.DiscoveryWinnerQuery
	page       []base.DiscoveryRecord
	index      int
	loaded     bool
	exhausted  bool
}

type winnerCursorInput struct {
	path                 string
	afterLine, endOffset int64
}

func (collector *Collector) newWinnerCursor(ctx context.Context, input winnerCursorInput) *winnerCursor {
	return &winnerCursor{ctx: ctx, repository: collector.records,
		query: base.DiscoveryWinnerQuery{DiscoveryIndexScope: claudeDiscoveryScope(),
			Path: input.path, AfterLine: input.afterLine,
			EndOffset: input.endOffset, Limit: base.MaxDiscoveryWinnerPage}}
}

func (cursor *winnerCursor) Wins(line int64, key string, score int64) (bool, error) {
	if strings.TrimSpace(key) == "" {
		return true, nil
	}
	winner, found, err := cursor.atOrAfter(line)
	if err != nil || !found || winner.LineNumber > line {
		return false, err
	}
	cursor.index++
	return winner.Key == discoveryKey(key) && winner.Score == score, nil
}

func (cursor *winnerCursor) atOrAfter(line int64) (base.DiscoveryRecord, bool, error) {
	for {
		available, err := cursor.ensurePage()
		if err != nil || !available {
			return base.DiscoveryRecord{}, false, err
		}
		winner := cursor.page[cursor.index]
		if winner.LineNumber >= line {
			return winner, true, nil
		}
		cursor.index++
	}
}

func (cursor *winnerCursor) ensurePage() (bool, error) {
	if cursor.index < len(cursor.page) {
		return true, nil
	}
	if cursor.loaded && cursor.exhausted {
		return false, nil
	}
	page, err := cursor.repository.LoadWinnerPage(cursor.ctx, cursor.query)
	if err != nil {
		return false, err
	}
	cursor.loaded = true
	cursor.page, cursor.index = page, 0
	cursor.exhausted = len(page) < cursor.query.Limit
	if len(page) == 0 {
		return false, nil
	}
	cursor.query.AfterLine = page[len(page)-1].LineNumber
	return true, nil
}

func (collector *Collector) winnerDigest(ctx context.Context, path string,
	endOffset int64,
) (string, error) {
	return collector.records.WinnerDigest(ctx, base.DiscoveryWinnerQuery{
		DiscoveryIndexScope: claudeDiscoveryScope(), Path: path,
		EndOffset: endOffset, Limit: base.MaxDiscoveryWinnerPage,
	})
}

func claudeDiscoveryScope() base.DiscoveryIndexScope {
	return base.DiscoveryIndexScope{SourceID: usage.SourceClaude,
		IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion}
}
