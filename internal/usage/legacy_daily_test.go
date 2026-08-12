package usage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestIngestBatchCarriesValidatedLegacyDailyUsage(t *testing.T) {
	local := time.Date(2026, 8, 9, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	total := int64(42)
	batch := IngestBatch{
		Status: CollectStatusComplete,
		LegacyDaily: []LegacyDailyUsage{{
			ID: "legacy-1", SourceID: SourceClaude, Date: "2026-08-09", Timezone: "UTC",
			ProviderCalls: 3, TurnsTotal: 2, ValidTurnsTotal: 1, InvalidTurnsTotal: 1,
			TokenUsage: TokenUsage{InputCacheWrite: Int64(3)}, TotalTokens: &total,
			ArtifactID: "sha256:artifact-1", ImportedAt: local,
		}},
		Observations: []Observation{{ID: "evidence-1", RollupExcluded: true}},
	}
	NormalizeIngestBatchUTC(&batch)
	if batch.LegacyDaily[0].ImportedAt.Location() != time.UTC || !batch.Observations[0].RollupExcluded {
		t.Fatal("legacy import time must normalize to UTC and rollup exclusion must persist")
	}
	if err := ValidateIngestBatch(batch); err != nil {
		t.Fatalf("valid legacy daily usage rejected: %v", err)
	}
	encoded, err := json.Marshal(batch.LegacyDaily[0])
	if err != nil || !strings.Contains(string(encoded), `"providerCalls":3`) || !strings.Contains(string(encoded), `"importedAt":"2026-08-09T04:00:00Z"`) {
		t.Fatalf("legacy JSON must keep fixed tags and UTC time: %s (%v)", encoded, err)
	}
}

func TestLegacyDailyUsageRejectsInvalidSourceCountersAndDate(t *testing.T) {
	for _, daily := range []LegacyDailyUsage{
		{SourceID: SourceCodex, Date: "2026-08-09", Timezone: "UTC"},
		{ID: "missing-date", SourceID: SourceCodex, Timezone: "UTC"},
		{ID: "bad-date", SourceID: SourceCodex, Date: "08-09-2026", Timezone: "UTC"},
		{ID: "negative", SourceID: SourceCodex, Date: "2026-08-09", Timezone: "UTC", TurnsTotal: -1},
	} {
		if err := ValidateIngestBatch(IngestBatch{Status: CollectStatusComplete, LegacyDaily: []LegacyDailyUsage{daily}}); err == nil {
			t.Fatal("invalid legacy daily usage must be rejected")
		}
	}
}

func TestLegacyDailyUsageRejectsCounterOverflowAndInconsistentTurns(t *testing.T) {
	max := int64(^uint64(0) >> 1)
	base := LegacyDailyUsage{ID: "legacy", SourceID: SourceCodex, Date: "2026-08-09", Timezone: "UTC"}
	for _, daily := range []LegacyDailyUsage{
		{ID: base.ID, SourceID: base.SourceID, Date: base.Date, Timezone: base.Timezone, TurnsTotal: 1, ValidTurnsTotal: 1, InvalidTurnsTotal: 1},
		{ID: base.ID, SourceID: base.SourceID, Date: base.Date, Timezone: base.Timezone, TurnsTotal: max, ValidTurnsTotal: max, InvalidTurnsTotal: 1},
		{ID: base.ID, SourceID: base.SourceID, Date: base.Date, Timezone: base.Timezone, TotalTokens: Int64(-1)},
	} {
		if err := ValidateIngestBatch(IngestBatch{Status: CollectStatusComplete, LegacyDaily: []LegacyDailyUsage{daily}}); err == nil {
			t.Fatal("invalid legacy counters must be rejected")
		}
	}
}

func TestLegacyDailyUsageValidatesTimezoneReportedTotalAndImportTime(t *testing.T) {
	imported := time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)
	total := int64(15)
	complete := TokenUsage{
		InputNonCached: Int64(1), InputCacheRead: Int64(2), InputCacheWrite: Int64(3),
		OutputNonReasoning: Int64(4), OutputReasoning: Int64(5),
	}
	valid := LegacyDailyUsage{
		ID: "daily", SourceID: SourceCodex, Date: "2026-08-09", Timezone: "Asia/Shanghai",
		TurnsTotal: 1, ValidTurnsTotal: 1, TokenUsage: complete, TotalTokens: &total, ImportedAt: imported,
	}
	if err := ValidateIngestBatch(IngestBatch{Status: CollectStatusComplete, LegacyDaily: []LegacyDailyUsage{valid}}); err != nil {
		t.Fatalf("complete legacy daily usage rejected: %v", err)
	}
	wrongTotal := int64(16)
	for _, daily := range []LegacyDailyUsage{
		{ID: valid.ID, SourceID: valid.SourceID, Date: valid.Date, Timezone: "not/a-zone", TotalTokens: &total, ImportedAt: imported},
		{ID: valid.ID, SourceID: valid.SourceID, Date: valid.Date, Timezone: valid.Timezone, TotalTokens: &wrongTotal, ImportedAt: imported, TokenUsage: complete},
		{ID: valid.ID, SourceID: valid.SourceID, Date: valid.Date, Timezone: valid.Timezone, TotalTokens: &total},
	} {
		if err := ValidateIngestBatch(IngestBatch{Status: CollectStatusComplete, LegacyDaily: []LegacyDailyUsage{daily}}); err == nil {
			t.Fatal("invalid timezone, reported total, or import time must be rejected")
		}
	}
}

func TestLegacyDailyUsageChecksCompleteTTLCacheWrites(t *testing.T) {
	one := int64(1)
	total := int64(7)
	daily := LegacyDailyUsage{
		ID: "daily-ttl", SourceID: SourceClaude, Date: "2026-08-09", Timezone: "UTC",
		TurnsTotal: 1, ValidTurnsTotal: 1, TotalTokens: &total, ImportedAt: time.Now().UTC(),
		TokenUsage: TokenUsage{InputNonCached: &one, InputCacheRead: &one, InputCacheWrite5m: &one,
			InputCacheWrite1h: &one, InputCacheWriteUnknown: &one, OutputNonReasoning: &one},
	}
	if err := ValidateIngestBatch(IngestBatch{Status: CollectStatusComplete, LegacyDaily: []LegacyDailyUsage{daily}}); err == nil {
		t.Fatal("ValidateIngestBatch accepted an inconsistent complete TTL total")
	}
}
