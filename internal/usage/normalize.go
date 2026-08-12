package usage

import (
	"fmt"
	"strings"
	"time"
)

const maxInt64 = int64(^uint64(0) >> 1)

// CheckedSequence converts a wire sequence into the SQLite-compatible range.
func CheckedSequence(sequence uint64) (int64, error) {
	if sequence > uint64(maxInt64) {
		return 0, fmt.Errorf("sequence exceeds SQLite int64 range")
	}
	return int64(sequence), nil
}

// CheckedStoredSequence converts a persisted non-negative sequence to wire form.
func CheckedStoredSequence(sequence int64) (uint64, error) {
	if sequence < 0 {
		return 0, fmt.Errorf("stored sequence must not be negative")
	}
	return uint64(sequence), nil
}

// ValidateIngestBatch enforces the atomic checkpoint and token-usage contracts.
func ValidateIngestBatch(batch IngestBatch) error {
	if !isCollectStatus(batch.Status) {
		return fmt.Errorf("invalid ingest status %q", batch.Status)
	}
	if batch.Checkpoint != nil && batch.Status != CollectStatusComplete {
		return fmt.Errorf("checkpoint requires complete ingest status")
	}
	for _, usage := range batchTokenUsages(batch) {
		if err := ValidateTokenUsage(usage); err != nil {
			return err
		}
	}
	for _, daily := range batch.LegacyDaily {
		if err := validateLegacyDailyUsage(daily); err != nil {
			return err
		}
	}
	for _, artifact := range batch.Artifacts {
		if err := validateArtifact(artifact); err != nil {
			return err
		}
	}
	if err := validateArtifactManifests(batch); err != nil {
		return err
	}
	for _, attempt := range batch.Attempts {
		if attempt.ToolCalls < 0 {
			return fmt.Errorf("network attempt tool calls must not be negative")
		}
	}
	for _, snapshot := range batch.PricingSnapshots {
		if err := validatePricingSnapshot(snapshot); err != nil {
			return err
		}
	}
	return nil
}

func validateArtifact(artifact Artifact) error {
	if artifact.SizeBytes < 0 || !isArtifactID(artifact.ID) {
		return fmt.Errorf("artifact requires non-negative size and SHA-256 identity")
	}
	if artifact.Content != nil && (artifact.SizeBytes != int64(len(artifact.Content)) || artifact.ID != ComputeArtifactID(artifact.Content)) {
		return fmt.Errorf("artifact content does not match identity or size")
	}
	return nil
}

func batchTokenUsages(batch IngestBatch) []TokenUsage {
	usages := make([]TokenUsage, 0, len(batch.Sessions)+len(batch.Requests)+len(batch.Attempts)+len(batch.LegacyDaily))
	for _, item := range batch.Sessions {
		usages = append(usages, item.TokenUsage)
	}
	for _, item := range batch.Requests {
		usages = append(usages, item.TokenUsage)
	}
	for _, item := range batch.Attempts {
		usages = append(usages, item.TokenUsage)
	}
	for _, item := range batch.LegacyDaily {
		usages = append(usages, item.TokenUsage)
	}
	return usages
}

// ValidateTokenUsage prevents negative, overflowing, and double-counted cache tokens.
func ValidateTokenUsage(usage TokenUsage) error {
	if usage.InputCacheWrite != nil && hasTTLCacheWrite(usage) {
		return fmt.Errorf("generic and TTL cache-write tokens are mutually exclusive")
	}
	_, err := checkedTokenSum(tokenComponents(usage))
	return err
}

func hasTTLCacheWrite(usage TokenUsage) bool {
	return usage.InputCacheWrite5m != nil || usage.InputCacheWrite1h != nil || usage.InputCacheWriteUnknown != nil
}

func tokenComponents(usage TokenUsage) []*int64 {
	return []*int64{usage.InputNonCached, usage.InputCacheRead, usage.InputCacheWrite, usage.InputCacheWrite5m,
		usage.InputCacheWrite1h, usage.InputCacheWriteUnknown, usage.OutputNonReasoning, usage.OutputReasoning}
}

func checkedTokenSum(values []*int64) (int64, error) {
	var total int64
	for _, value := range values {
		if value == nil {
			continue
		}
		if *value < 0 {
			return 0, fmt.Errorf("token components must not be negative")
		}
		if total > maxInt64-*value {
			return 0, fmt.Errorf("token component total overflows int64")
		}
		total += *value
	}
	return total, nil
}

func validateLegacyDailyUsage(daily LegacyDailyUsage) error {
	if strings.TrimSpace(daily.ID) == "" || strings.TrimSpace(daily.SourceID) == "" {
		return fmt.Errorf("legacy daily usage requires ID and source ID")
	}
	if daily.Timezone == "" || !validLocalDate(daily.Date) || daily.ImportedAt.IsZero() || daily.ImportedAt.Location() != time.UTC {
		return fmt.Errorf("legacy daily usage requires date, timezone, and UTC import time")
	}
	if _, err := time.LoadLocation(daily.Timezone); err != nil {
		return fmt.Errorf("invalid legacy daily timezone: %w", err)
	}
	if daily.ProviderCalls < 0 || daily.TurnsTotal < 0 || daily.ValidTurnsTotal < 0 || daily.InvalidTurnsTotal < 0 || daily.TotalTokens == nil || *daily.TotalTokens < 0 {
		return fmt.Errorf("legacy daily usage counters and total tokens must be non-negative")
	}
	turns, err := checkedAdd(daily.ValidTurnsTotal, daily.InvalidTurnsTotal)
	if err != nil || turns != daily.TurnsTotal {
		return fmt.Errorf("legacy daily valid and invalid turns must equal total")
	}
	if err := ValidateTokenUsage(daily.TokenUsage); err != nil {
		return err
	}
	if total, known, err := knownLegacyTokenTotal(daily.TokenUsage); err != nil {
		return err
	} else if known && total != *daily.TotalTokens {
		return fmt.Errorf("legacy daily reported total tokens do not match known components")
	}
	return nil
}

func knownLegacyTokenTotal(usage TokenUsage) (int64, bool, error) {
	values := []*int64{usage.InputNonCached, usage.InputCacheRead, usage.OutputNonReasoning}
	for _, value := range values {
		if value == nil {
			return 0, false, nil
		}
	}
	if usage.InputCacheWrite != nil {
		values = append(values, usage.InputCacheWrite)
	} else if usage.InputCacheWrite5m != nil && usage.InputCacheWrite1h != nil && usage.InputCacheWriteUnknown != nil {
		values = append(values, usage.InputCacheWrite5m, usage.InputCacheWrite1h, usage.InputCacheWriteUnknown)
	} else {
		return 0, false, nil
	}
	total, err := checkedTokenSum(values)
	if err != nil {
		return 0, false, err
	}
	if usage.OutputReasoning == nil {
		return total, true, nil
	}
	total, err = checkedAdd(total, *usage.OutputReasoning)
	return total, true, err
}

func checkedAdd(left, right int64) (int64, error) {
	if left < 0 || right < 0 || left > maxInt64-right {
		return 0, fmt.Errorf("int64 total overflows")
	}
	return left + right, nil
}

func validLocalDate(value string) bool {
	parsed, err := time.Parse("2006-01-02", value)
	return err == nil && parsed.Format("2006-01-02") == value
}

func isCollectStatus(status CollectStatus) bool {
	switch status {
	case CollectStatusComplete, CollectStatusPartial, CollectStatusSkipped, CollectStatusFailed:
		return true
	default:
		return false
	}
}

// NormalizeIngestBatchUTC converts all fact and checkpoint timestamps to UTC.
func NormalizeIngestBatchUTC(batch *IngestBatch) {
	for i := range batch.Sessions {
		batch.Sessions[i].StartedAt, batch.Sessions[i].EndedAt = utc(batch.Sessions[i].StartedAt), utc(batch.Sessions[i].EndedAt)
	}
	for i := range batch.Requests {
		batch.Requests[i].StartedAt, batch.Requests[i].EndedAt = utc(batch.Requests[i].StartedAt), utc(batch.Requests[i].EndedAt)
	}
	for i := range batch.Attempts {
		batch.Attempts[i].StartedAt, batch.Attempts[i].EndedAt = utc(batch.Attempts[i].StartedAt), utc(batch.Attempts[i].EndedAt)
	}
	for i := range batch.Events {
		batch.Events[i].At = utc(batch.Events[i].At)
	}
	for i := range batch.Artifacts {
		batch.Artifacts[i].CapturedAt = utc(batch.Artifacts[i].CapturedAt)
		batch.Artifacts[i].Content = cloneArtifactContent(batch.Artifacts[i].Content)
	}
	for i := range batch.ArtifactManifests {
		batch.ArtifactManifests[i] = cloneArtifactManifest(batch.ArtifactManifests[i])
	}
	for i := range batch.Observations {
		batch.Observations[i].ObservedAt = utc(batch.Observations[i].ObservedAt)
	}
	for i := range batch.LegacyDaily {
		batch.LegacyDaily[i].ImportedAt = utc(batch.LegacyDaily[i].ImportedAt)
	}
	for i := range batch.PricingSnapshots {
		batch.PricingSnapshots[i].EffectiveAt = utc(batch.PricingSnapshots[i].EffectiveAt)
		batch.PricingSnapshots[i].CreatedAt = utc(batch.PricingSnapshots[i].CreatedAt)
	}
	if batch.Checkpoint != nil {
		batch.Checkpoint.UpdatedAt = utc(batch.Checkpoint.UpdatedAt)
	}
}

func utc(value time.Time) time.Time { return value.UTC() }

func cloneArtifactContent(content []byte) []byte {
	if content == nil {
		return nil
	}
	return append([]byte{}, content...)
}

func cloneArtifactManifest(item ArtifactManifest) ArtifactManifest {
	item.Segments = append([]ArtifactSegment{}, item.Segments...)
	for index := range item.Segments {
		item.Segments[index].Content = cloneArtifactContent(item.Segments[index].Content)
		item.Segments[index].Lines = append([]ArtifactLineOwnership{}, item.Segments[index].Lines...)
	}
	return item
}
