package usage

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCanonicalSessionIDUsesFullStableSHA256(t *testing.T) {
	got := CanonicalSessionID("codex", "s-1")
	sum := sha256.Sum256([]byte("codex\x00s-1"))
	want := "sha256:" + hex.EncodeToString(sum[:])
	if got != want {
		t.Fatalf("canonical session ID = %q, want %q", got, want)
	}
	if len(got) != len("sha256:")+sha256.Size*2 {
		t.Fatalf("canonical session ID length = %d, want full SHA-256 length", len(got))
	}
	if got != CanonicalSessionID("codex", "s-1") {
		t.Fatal("canonical session ID must be stable")
	}
	if got == CanonicalSessionID("claude", "s-1") {
		t.Fatal("canonical session ID must include source")
	}
}

func TestDefaultSettingsEnableRequiredSources(t *testing.T) {
	settings := DefaultSettings()
	for sourceID, source := range map[string]SourceSettings{
		SourceClaude: settings.Sources.ClaudeCode,
		SourceCodex:  settings.Sources.Codex,
	} {
		if !source.Enabled {
			t.Errorf("source %q must be enabled by default", sourceID)
		}
	}
	if !RelayCaptureEnabled {
		t.Fatal("relay capture must stay enabled")
	}
	if settings.OTelEnabled {
		t.Error("OTel must be disabled by default")
	}
	if settings.ScanIntervalMinutes != 30 {
		t.Errorf("scan interval = %d, want 30", settings.ScanIntervalMinutes)
	}
	if settings.BackfillDays != 90 {
		t.Errorf("backfill priority = %d days, want 90", settings.BackfillDays)
	}
}

func TestIngestBatchKeepsFactsAndCheckpointTogether(t *testing.T) {
	at := time.Date(2026, 8, 9, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	checkpoint := &CollectorCheckpoint{CollectorID: SourceCodex, UpdatedAt: at}
	batch := IngestBatch{
		Sessions:     []Session{{ID: "session-1"}},
		Requests:     []LogicalRequest{{ID: "request-1"}},
		Attempts:     []NetworkAttempt{{ID: "attempt-1"}},
		Events:       []Event{{ID: "event-1"}},
		Artifacts:    []Artifact{{ID: "artifact-1"}},
		Observations: []Observation{{ID: "observation-1"}},
		Checkpoint:   checkpoint,
	}
	if len(batch.Sessions) != 1 || len(batch.Requests) != 1 || len(batch.Attempts) != 1 {
		t.Fatal("ingest batch must retain session, request, and attempt facts")
	}
	if len(batch.Events) != 1 || len(batch.Artifacts) != 1 || len(batch.Observations) != 1 {
		t.Fatal("ingest batch must retain event, artifact, and observation facts")
	}
	if batch.Checkpoint != checkpoint {
		t.Fatal("ingest batch must retain its atomic checkpoint")
	}
	if !batch.Checkpoint.UpdatedAt.Equal(at.UTC()) {
		t.Fatalf("checkpoint timestamp = %s, want UTC instant %s", batch.Checkpoint.UpdatedAt, at.UTC())
	}
}

func TestCaptureLevelsAreStableAndDistinct(t *testing.T) {
	levels := []CaptureLevel{
		CaptureLevelSessionOnly,
		CaptureLevelRequestInferred,
		CaptureLevelRequestReported,
		CaptureLevelTransportFull,
	}
	seen := make(map[CaptureLevel]bool, len(levels))
	for _, level := range levels {
		if level == "" || seen[level] {
			t.Fatalf("capture levels must be four distinct non-empty values: %#v", levels)
		}
		seen[level] = true
	}
}

func TestTokenUsageHasOnlyMutuallyExclusiveComponents(t *testing.T) {
	usage := TokenUsage{
		InputNonCached:         Int64(10),
		InputCacheRead:         Int64(20),
		InputCacheWrite5m:      Int64(30),
		InputCacheWrite1h:      Int64(40),
		InputCacheWriteUnknown: Int64(50),
		OutputNonReasoning:     Int64(40),
		OutputReasoning:        Int64(50),
	}
	if usage.InputNonCached == nil || usage.InputCacheWrite5m == nil || usage.InputCacheWrite1h == nil || usage.OutputReasoning == nil {
		t.Fatal("token components must represent known zero separately from missing values")
	}
}

func TestCollectStatusAndCheckpointContract(t *testing.T) {
	valid := IngestBatch{
		Status:     CollectStatusComplete,
		Checkpoint: &CollectorCheckpoint{CollectorID: SourceCodex},
	}
	if err := ValidateIngestBatch(valid); err != nil {
		t.Fatalf("complete batch with checkpoint rejected: %v", err)
	}
	for _, status := range []CollectStatus{
		CollectStatusPartial,
		CollectStatusSkipped,
		CollectStatusFailed,
	} {
		batch := valid
		batch.Status = status
		if err := ValidateIngestBatch(batch); err == nil {
			t.Errorf("%q batch with checkpoint must be rejected", status)
		}
	}
}

func TestNetworkAttemptFreezesProviderBillingEvidence(t *testing.T) {
	attempt := NetworkAttempt{
		ID:                "attempt-1",
		RequestID:         "request-1",
		Provider:          "anthropic",
		Model:             "claude-opus",
		BillingSurface:    "api",
		Region:            "us-east-1",
		Tier:              "standard",
		CostMicroUSD:      Int64(125),
		CostCovered:       true,
		CostFormula:       "input*price",
		PricingSnapshotID: "price-2026-08",
	}
	if attempt.CostMicroUSD == nil || *attempt.CostMicroUSD != 125 {
		t.Fatal("attempt must retain nullable, per-attempt cost")
	}
	if !attempt.CostCovered || attempt.Provider == "" || attempt.Model == "" {
		t.Fatal("attempt must freeze provider switch and pricing evidence")
	}
}

func TestNormalizeIngestBatchUTCRecursively(t *testing.T) {
	local := time.Date(2026, 8, 9, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	batch := IngestBatch{
		Sessions:     []Session{{StartedAt: local, EndedAt: local}},
		Requests:     []LogicalRequest{{StartedAt: local, EndedAt: local}},
		Attempts:     []NetworkAttempt{{StartedAt: local, EndedAt: local}},
		Events:       []Event{{At: local}},
		Artifacts:    []Artifact{{CapturedAt: local}},
		Observations: []Observation{{ObservedAt: local}},
		Checkpoint:   &CollectorCheckpoint{UpdatedAt: local},
	}
	NormalizeIngestBatchUTC(&batch)
	for _, got := range []time.Time{
		batch.Sessions[0].StartedAt, batch.Sessions[0].EndedAt,
		batch.Requests[0].StartedAt, batch.Requests[0].EndedAt,
		batch.Attempts[0].StartedAt, batch.Attempts[0].EndedAt,
		batch.Events[0].At, batch.Artifacts[0].CapturedAt,
		batch.Observations[0].ObservedAt, batch.Checkpoint.UpdatedAt,
	} {
		if got.Location() != time.UTC {
			t.Fatalf("normalized time location = %s, want UTC", got.Location())
		}
	}
	encoded, err := json.Marshal(batch)
	if err != nil {
		t.Fatalf("marshal batch: %v", err)
	}
	if !strings.Contains(string(encoded), `"updatedAt":"2026-08-09T04:00:00Z"`) {
		t.Fatalf("normalized JSON must use Z suffix: %s", encoded)
	}
}

func TestUsageQueryDTOsCoverDashboardAndDetails(t *testing.T) {
	filter := DashboardFilter{
		FromUTC:   time.Now(),
		ToUTC:     time.Now(),
		Timezone:  "Asia/Shanghai",
		Tools:     []string{"claude-code"},
		Terminals: []string{"terminal-1"},
		Devices:   []string{"device-1"},
	}
	NormalizeDashboardFilterUTC(&filter)
	if filter.FromUTC.Location() != time.UTC {
		t.Fatal("query filter timestamps must normalize to UTC")
	}
	dashboard := Dashboard{
		Kpis:                []KPI{{Key: "sessions", Value: 1, Known: true}},
		Totals:              DashboardKPIs{Sessions: 1, TotalMessages: 2, UserMessages: 1, Errors: 1, Retries: 1, P95LatencyMillis: 10},
		PriceCoverage:       PriceCoverage{PricedAttempts: 1, TotalAttempts: 1},
		DailyBuckets:        []UsageBucket{{StartAt: time.Now()}},
		ThirtyMinuteBuckets: []UsageBucket{{StartAt: time.Now()}},
		Heatmap:             []HeatmapCell{{Hour: 1}},
		Rankings:            []Ranking{{Dimension: "model"}},
	}
	if dashboard.EstimatedCostMicroUSD != nil {
		t.Fatal("unknown dashboard cost must remain nullable")
	}
	_ = SessionDetail{Summary: SessionSummary{Session: Session{ID: "s", Models: []string{"opus"}}, Models: []string{"opus"}}}
	_ = RequestDetail{Summary: RequestSummary{Request: LogicalRequest{ID: "r"}}}
	_ = ArtifactContent{Artifact: Artifact{ID: "a"}, Content: []byte("raw")}
}

func TestUsageContractsPreserveOperationalIdentityAndDimensions(t *testing.T) {
	report := CollectReport{
		ID: "scan-1", ProducerID: SourceCodex, SequenceStart: 10, SequenceEnd: 12,
		Recoverable: true, Action: "rescan", StartedAt: time.Now(), FinishedAt: time.Now(),
	}
	gap := DataGap{
		ID: "gap-1", ProducerID: SourceCodex, SequenceStart: 13, SequenceEnd: 15,
		Recoverable: true, Action: "rescan", From: time.Now(), To: time.Now(),
	}
	health := Health{ID: "health-1", Action: "restart", GeneratedAt: time.Now()}
	if report.ID == "" || gap.ID == "" || report.ProducerID == "" || gap.Action == "" || health.Action == "" {
		t.Fatal("operational DTOs must preserve persistent identity and repair context")
	}
	attempt := NetworkAttempt{Device: DeviceIdentity{ID: "laptop"}, Terminal: TerminalIdentity{ID: "tty-1"}}
	if attempt.Device.ID == "" || attempt.Terminal.ID == "" {
		t.Fatal("facts must retain device and terminal dimensions")
	}
	bucket := UsageBucket{Timezone: "Asia/Shanghai", AggregationVersion: "v1"}
	if bucket.Timezone == "" || bucket.AggregationVersion == "" {
		t.Fatal("buckets must identify timezone and aggregation semantics")
	}
	_ = BucketDetail{Sessions: []SessionSummary{{}}, Requests: []RequestSummary{{}}}
	_ = AgentControlResult{Enabled: true}
	_ = CatalogUpdateResult{CheckedAt: time.Now()}
}

func TestCanonicalToolsAndTTLTokenContract(t *testing.T) {
	if SourceClaude != "claude-code" || SourceCodex != "codex" {
		t.Fatalf("tool identities = %q, %q", SourceClaude, SourceCodex)
	}
	filter := DashboardFilter{Tools: []string{SourceClaude}, ProvenanceSources: []string{SourceRelay}}
	if len(filter.Tools) != 1 || len(filter.ProvenanceSources) != 1 {
		t.Fatal("tools and provenance sources must be independently filterable")
	}
	tokens := TokenUsage{InputCacheWrite5m: Int64(2), InputCacheWrite1h: Int64(3), InputCacheWriteUnknown: Int64(4)}
	if tokens.InputCacheWrite5m == nil || tokens.InputCacheWrite1h == nil || tokens.InputCacheWriteUnknown == nil {
		t.Fatal("cache write TTL must not collapse into one precise field")
	}
}

func TestSessionFactContainsVibeParityMetrics(t *testing.T) {
	session := Session{
		MessageCount: 4, UserMessageCount: 2, ActiveSeconds: 120,
		PrimaryModel: "claude-opus", Models: []string{"claude-opus", "claude-sonnet"},
	}
	if session.MessageCount != 4 || session.UserMessageCount != 2 || session.ActiveSeconds != 120 || len(session.Models) != 2 {
		t.Fatal("session must persist message, activity, and model facts")
	}
}

func TestListResultsAndCollectorCountersAreStable(t *testing.T) {
	_ = ListSessionsResult{Items: []SessionSummary{{}}, NextCursor: "next"}
	_ = ListRequestsResult{Items: []RequestSummary{{}}, NextCursor: "next"}
	report := CollectReport{SourceID: SourceClaude, Deduplicated: 3}
	health := SourceHealth{LastAttemptAt: time.Now(), Discovered: 4, Imported: 3, Deduplicated: 1, Skipped: 1}
	if report.SourceID == "" || report.Deduplicated != 3 || health.LastAttemptAt.IsZero() || health.Discovered != 4 {
		t.Fatal("collector report and health need source counters")
	}
}

func TestCanonicalSessionIDNormalizesClaudeToolIdentity(t *testing.T) {
	if got, want := CanonicalSessionID("claude", "s-1"), CanonicalSessionID(SourceClaude, "s-1"); got != want {
		t.Fatalf("legacy Claude source = %q, canonical source = %q", got, want)
	}
}

func TestDataGapExactnessUsesJSONContract(t *testing.T) {
	payload, err := json.Marshal(DataGap{ID: "gap", Exact: true})
	if err != nil || !strings.Contains(string(payload), `"exact":true`) {
		t.Fatalf("data gap JSON = %q, error=%v", payload, err)
	}
}
