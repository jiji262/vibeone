package usage

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestArtifactContentIsPrivateAndContentAddressed(t *testing.T) {
	content := []byte("artifact body")
	artifact := Artifact{ID: ComputeArtifactID(content), SizeBytes: int64(len(content)), Content: content}
	batch := IngestBatch{Status: CollectStatusComplete, Artifacts: []Artifact{artifact}}
	NormalizeIngestBatchUTC(&batch)
	if err := ValidateIngestBatch(batch); err != nil {
		t.Fatalf("ValidateIngestBatch() error = %v", err)
	}
	encoded, err := json.Marshal(batch.Artifacts[0])
	if err != nil || bytes.Contains(encoded, content) {
		t.Fatalf("artifact JSON leaked content: %s, %v", encoded, err)
	}
	content[0] = 'X'
	if bytes.Equal(content, batch.Artifacts[0].Content) {
		t.Fatal("normalization retained the caller content backing array")
	}
}

func TestNormalizeIngestBatchPreservesKnownEmptyArtifactContent(t *testing.T) {
	content := make([]byte, 0)
	batch := IngestBatch{Status: CollectStatusComplete, Artifacts: []Artifact{{
		ID: ComputeArtifactID(content), SizeBytes: 0, Content: content,
	}}}
	NormalizeIngestBatchUTC(&batch)
	if batch.Artifacts[0].Content == nil {
		t.Fatal("normalization changed known empty artifact content to unknown")
	}
	if err := ValidateIngestBatch(batch); err != nil {
		t.Fatalf("ValidateIngestBatch() error = %v", err)
	}
}

func TestSettingsUpdateRejectsNullableSourceValues(t *testing.T) {
	var update SettingsUpdate
	input := `{"sources":{"claudeCode":{"enabled":null},"codex":{}},"scanIntervalMinutes":30,"backfillDays":90}`
	if err := json.Unmarshal([]byte(input), &update); err == nil {
		t.Fatal("SettingsUpdate accepted enabled:null")
	}
}

func TestSettingsJSONRejectsUnknownAndRelaySources(t *testing.T) {
	for _, fixture := range []string{
		`{"sources":{"relay":{"enabled":false}}}`,
		`{"sources":{"claudeCode":{"enabled":true},"unknown":{"enabled":true}}}`,
	} {
		var settings Settings
		if err := json.Unmarshal([]byte(fixture), &settings); err == nil {
			t.Fatalf("settings fixture must be rejected: %s", fixture)
		}
	}
	settings := DefaultSettings()
	if !settings.Sources.ClaudeCode.Enabled || !settings.Sources.Codex.Enabled {
		t.Fatal("only Claude Code and Codex are configurable defaults")
	}
}

func TestDashboardFilterDecodesFrontendWireShape(t *testing.T) {
	fixture := []byte(`{"fromUTC":"2026-08-09T04:00:00Z","toUTC":"2026-08-10T04:00:00Z","devices":["device-1"],"terminals":["terminal-1"],"tools":["claude-code"]}`)
	var filter DashboardFilter
	if err := json.Unmarshal(fixture, &filter); err != nil {
		t.Fatalf("decode frontend filter: %v", err)
	}
	if filter.FromUTC.Location() != time.UTC || filter.ToUTC.Location() != time.UTC {
		t.Fatal("wire bounds must preserve UTC")
	}
	if len(filter.Devices) != 1 || filter.Devices[0] != "device-1" || len(filter.Terminals) != 1 || filter.Terminals[0] != "terminal-1" {
		t.Fatal("wire device and terminal IDs must not be dropped")
	}
}

func TestTokenUsageRejectsGenericAndTTLCacheWritesTogether(t *testing.T) {
	if err := ValidateTokenUsage(TokenUsage{InputCacheWrite: Int64(1)}); err != nil {
		t.Fatalf("generic cache write rejected: %v", err)
	}
	if err := ValidateTokenUsage(TokenUsage{InputCacheWrite5m: Int64(1), InputCacheWrite1h: Int64(2)}); err != nil {
		t.Fatalf("TTL cache writes rejected: %v", err)
	}
	if err := ValidateTokenUsage(TokenUsage{InputCacheWrite: Int64(1), InputCacheWriteUnknown: Int64(2)}); err == nil {
		t.Fatal("generic and TTL cache writes must be mutually exclusive")
	}
}

func TestValidateIngestBatchChecksTokenUsage(t *testing.T) {
	batch := IngestBatch{
		Status:   CollectStatusComplete,
		Sessions: []Session{{TokenUsage: TokenUsage{InputCacheWrite: Int64(1), InputCacheWrite5m: Int64(1)}}},
	}
	if err := ValidateIngestBatch(batch); err == nil {
		t.Fatal("batch must reject invalid session token usage")
	}
}

func TestSettingsUpdateStrictJSONContract(t *testing.T) {
	var update SettingsUpdate
	valid := []byte(`{"sources":{"claudeCode":{"enabled":false},"codex":{"enabled":true}},"scanIntervalMinutes":30,"backfillDays":90}`)
	if err := json.Unmarshal(valid, &update); err != nil {
		t.Fatalf("decode settings update: %v", err)
	}
	if err := ValidateSettingsUpdate(update); err != nil {
		t.Fatalf("validate settings update: %v", err)
	}
	for _, fixture := range []string{
		`{"otelEnabled":false}`,
		`{"updatedAt":"2026-08-09T00:00:00Z"}`,
		`{"sources":{"relay":{"enabled":false}}}`,
	} {
		if err := json.Unmarshal([]byte(fixture), &update); err == nil {
			t.Fatalf("settings update fixture must be rejected: %s", fixture)
		}
	}
}

func TestValidateTokenUsageRejectsNegativeAndOverflow(t *testing.T) {
	negative := TokenUsage{InputNonCached: Int64(-1)}
	if err := ValidateTokenUsage(negative); err == nil {
		t.Fatal("negative token component must be rejected")
	}
	max := int64(^uint64(0) >> 1)
	overflow := TokenUsage{InputNonCached: &max, OutputNonReasoning: Int64(1)}
	if err := ValidateTokenUsage(overflow); err == nil {
		t.Fatal("token component overflow must be rejected")
	}
}

func TestSessionDetailSerializesChildSessionIDs(t *testing.T) {
	detail := SessionDetail{ChildSessionIDs: []string{"child-1", "child-2"}}
	encoded, err := json.Marshal(detail)
	if err != nil || !strings.Contains(string(encoded), `"childSessionIds":["child-1","child-2"]`) {
		t.Fatalf("child session IDs JSON = %s, err = %v", encoded, err)
	}
}

func TestBucketDrilldownAndHeatmapContract(t *testing.T) {
	cost := int64(7)
	sessions := ListSessionsQuery{AggregationVersion: "v1"}
	requests := ListRequestsQuery{AggregationVersion: "v1"}
	heatmap := HeatmapCell{
		StartAt: time.Now().UTC(), EndAt: time.Now().UTC(), AggregationVersion: "v1",
		PriceCoverage: PriceCoverage{PricedAttempts: 1}, EstimatedCostMicroUSD: &cost,
	}
	if sessions.AggregationVersion == "" || requests.AggregationVersion == "" || heatmap.EndAt.IsZero() || heatmap.AggregationVersion == "" || heatmap.EstimatedCostMicroUSD == nil {
		t.Fatal("bucket drilldown must retain aggregation version and heatmap coverage")
	}
}

func TestRequestDetailDoesNotExposeChildSessions(t *testing.T) {
	if _, found := reflect.TypeOf(RequestDetail{}).FieldByName("ChildSessionIDs"); found {
		t.Fatal("request details must not expose session hierarchy")
	}
	if _, found := reflect.TypeOf(SessionDetail{}).FieldByName("ChildSessionIDs"); !found {
		t.Fatal("session details must expose child session IDs")
	}
}

func TestSettingsUpdateRejectsDuplicateModelAlias(t *testing.T) {
	var update SettingsUpdate
	input := `{"sources":{"claudeCode":{},"codex":{}},"scanIntervalMinutes":30,"backfillDays":90,"modelAliases":{"old":"one","old":"two"}}`
	if err := json.Unmarshal([]byte(input), &update); err == nil {
		t.Fatal("SettingsUpdate accepted a duplicate model alias")
	}
}

func TestDashboardFilterRejectsExplicitNullDefaults(t *testing.T) {
	var filter DashboardFilter
	input := `{"fromUTC":"2026-01-01T00:00:00Z","toUTC":"2026-01-02T00:00:00Z","timezone":null}`
	if err := json.Unmarshal([]byte(input), &filter); err == nil {
		t.Fatal("DashboardFilter accepted timezone:null")
	}
}

func TestSettingsRejectsExplicitNullValues(t *testing.T) {
	for _, input := range []string{
		`{"otelEnabled":null}`,
		`{"scanIntervalMinutes":null}`,
		`{"backfillDays":null}`,
		`{"updatedAt":null}`,
		`{"pricing":null}`,
		`{"sources":{"claudeCode":{"enabled":null}}}`,
		`{"sources":{"codex":{"roots":null}}}`,
	} {
		var settings Settings
		if err := json.Unmarshal([]byte(input), &settings); err == nil {
			t.Fatalf("Settings accepted explicit null: %s", input)
		}
	}
}

func TestSettingsUpdateValidationRejectsReadOnlyAutoRoots(t *testing.T) {
	for _, roots := range [][]string{{"/auto"}, {}} {
		update := SettingsUpdate{Sources: ToolSources{ClaudeCode: SourceSettings{AutoRoots: roots}}}
		if err := ValidateSettingsUpdate(update); err == nil {
			t.Fatal("ValidateSettingsUpdate accepted read-only autoRoots")
		}
	}
}

func TestSettingsUpdateRejectsNullModelAliases(t *testing.T) {
	var update SettingsUpdate
	input := `{"sources":{"claudeCode":{},"codex":{}},"scanIntervalMinutes":30,"backfillDays":90,"modelAliases":null}`
	if err := json.Unmarshal([]byte(input), &update); err == nil {
		t.Fatal("SettingsUpdate accepted modelAliases:null")
	}
}

func TestCheckedSequenceRejectsValuesOutsideSQLiteRange(t *testing.T) {
	if got, err := CheckedSequence(uint64(maxInt64)); err != nil || got != maxInt64 {
		t.Fatalf("CheckedSequence(max) = %d, %v", got, err)
	}
	if _, err := CheckedSequence(uint64(maxInt64) + 1); err == nil {
		t.Fatal("CheckedSequence accepted uint64 outside SQLite int64 range")
	}
}

func TestCheckedStoredSequenceRejectsNegativeValues(t *testing.T) {
	if got, err := CheckedStoredSequence(maxInt64); err != nil || got != uint64(maxInt64) {
		t.Fatalf("CheckedStoredSequence(max) = %d, %v", got, err)
	}
	if _, err := CheckedStoredSequence(-1); err == nil {
		t.Fatal("CheckedStoredSequence accepted a negative sequence")
	}
}

func TestSettingsPricingRejectsNestedUnknownCaseAndDuplicateFields(t *testing.T) {
	for _, input := range []string{
		`{"pricing":{"unexpected":true}}`,
		`{"pricing":{"CatalogVersion":"wrong-case"}}`,
		`{"pricing":{"currentPrices":[{"rates":{"input":null,"input":"1"}}]}}`,
	} {
		var settings Settings
		if err := json.Unmarshal([]byte(input), &settings); err == nil {
			t.Fatalf("Settings accepted invalid nested pricing JSON: %s", input)
		}
	}
}

func TestSettingsRejectsNullSourceRootElements(t *testing.T) {
	for _, input := range []string{
		`{"sources":{"claudeCode":{"roots":[null]}}}`,
		`{"sources":{"codex":{"autoRoots":[null]}}}`,
	} {
		var settings Settings
		if err := json.Unmarshal([]byte(input), &settings); err == nil {
			t.Fatalf("Settings accepted a null source root: %s", input)
		}
	}
}

func TestValidateIngestBatchValidatesArtifactMetadataWithoutContent(t *testing.T) {
	for _, artifact := range []Artifact{{ID: "artifact", SizeBytes: 0}, {ID: ComputeArtifactID(nil), SizeBytes: -1}} {
		if err := ValidateIngestBatch(IngestBatch{Status: CollectStatusComplete, Artifacts: []Artifact{artifact}}); err == nil {
			t.Fatal("invalid artifact metadata was accepted")
		}
	}
}

func TestValidateIngestBatchRejectsNegativeToolCalls(t *testing.T) {
	batch := IngestBatch{Status: CollectStatusComplete, Attempts: []NetworkAttempt{{ToolCalls: -1}}}
	if err := ValidateIngestBatch(batch); err == nil {
		t.Fatal("ValidateIngestBatch accepted negative tool calls")
	}
	encoded, err := json.Marshal(NetworkAttempt{ToolCalls: 2})
	if err != nil || !strings.Contains(string(encoded), `"toolCalls":2`) {
		t.Fatalf("toolCalls JSON = %s, error %v", encoded, err)
	}
}
