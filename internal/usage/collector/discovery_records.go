package collector

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	MaxDiscoveryRecordPage     = 4096
	MaxDiscoveryWinnerPage     = 8192
	MaxDiscoveryRecordKeyBytes = 512
)

// DiscoveryRecord is one normalized duplicate-selection candidate.
type DiscoveryRecord struct {
	Ordinal    int64
	Key        string
	EndOffset  int64
	LineNumber int64
	Score      int64
}

// DiscoveryRecordStage identifies one invisible staged file generation.
type DiscoveryRecordStage struct {
	ID       string
	Metadata DiscoveryIndexMetadata
}

// DiscoveryRecordCommit atomically activates one staged generation and summary.
type DiscoveryRecordCommit struct {
	Stage DiscoveryRecordStage
	Entry DiscoveryIndexEntry
}

// DiscoveryWinnerQuery selects one bounded page of winners for a path.
type DiscoveryWinnerQuery struct {
	DiscoveryIndexScope
	Path      string
	AfterLine int64
	EndOffset int64
	Limit     int
}

// DiscoveryRecordRepository persists normalized discovery records and winners.
type DiscoveryRecordRepository interface {
	BeginRecordStage(context.Context, DiscoveryIndexMetadata) (DiscoveryRecordStage, error)
	AppendRecordPage(context.Context, DiscoveryRecordStage, []DiscoveryRecord) error
	CommitRecordStages(context.Context, []DiscoveryRecordCommit) error
	AbortRecordStages(context.Context, []DiscoveryRecordStage) error
	HasActiveRecordGeneration(context.Context, DiscoveryIndexMetadata) (bool, error)
	LoadWinnerPage(context.Context, DiscoveryWinnerQuery) ([]DiscoveryRecord, error)
	WinnerDigest(context.Context, DiscoveryWinnerQuery) (string, error)
}

func ValidateDiscoveryRecord(record DiscoveryRecord) error {
	if strings.TrimSpace(record.Key) == "" || !utf8.ValidString(record.Key) {
		return errors.New("discovery record key must be non-empty UTF-8")
	}
	if len(record.Key) > MaxDiscoveryRecordKeyBytes {
		return errors.New("discovery record key exceeds size limit")
	}
	if record.Ordinal < 0 || record.EndOffset <= 0 || record.LineNumber <= 0 || record.Score <= 0 {
		return errors.New("discovery record ordinal, offset, line, and score are invalid")
	}
	return nil
}

func ValidateDiscoveryRecordPage(records []DiscoveryRecord) error {
	if len(records) == 0 || len(records) > MaxDiscoveryRecordPage {
		return errors.New("discovery record page size is invalid")
	}
	for index, record := range records {
		if err := ValidateDiscoveryRecord(record); err != nil {
			return err
		}
		if index > 0 && !discoveryRecordFollows(records[index-1], record) {
			return errors.New("discovery record page order is invalid")
		}
	}
	return nil
}

func ValidateDiscoveryRecordStage(stage DiscoveryRecordStage) error {
	if len(stage.ID) != 32 || !isLowerHex(stage.ID) {
		return errors.New("discovery record stage ID is invalid")
	}
	return ValidateDiscoveryIndexMetadata(stage.Metadata)
}

func ValidateDiscoveryWinnerQuery(query DiscoveryWinnerQuery) error {
	key := DiscoveryIndexKey{DiscoveryIndexScope: query.DiscoveryIndexScope, Path: query.Path}
	if err := ValidateDiscoveryIndexKey(key); err != nil {
		return err
	}
	if query.AfterLine < 0 || query.EndOffset < 0 {
		return errors.New("discovery winner cursor is invalid")
	}
	if query.Limit <= 0 || query.Limit > MaxDiscoveryWinnerPage {
		return errors.New("discovery winner page size is invalid")
	}
	return nil
}

func discoveryRecordFollows(previous, next DiscoveryRecord) bool {
	return next.Ordinal > previous.Ordinal && next.EndOffset > previous.EndOffset &&
		next.LineNumber > previous.LineNumber
}

func isLowerHex(value string) bool {
	for _, character := range value {
		if (character < '0' || character > '9') && (character < 'a' || character > 'f') {
			return false
		}
	}
	return true
}
