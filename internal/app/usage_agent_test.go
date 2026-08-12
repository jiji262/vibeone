package app

import (
	"context"
	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
	usageruntime "cursor/internal/usage/runtime"
	"cursor/internal/usage/store"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"
)

func TestUsageAgentOwnedProcessReturnsCancellationAndCloseFailure(t *testing.T) {
	closeFailure := errors.New("close usage database")
	resource := newUsageAgentResourceHook(func() error { return closeFailure })
	process := &usageAgentOwnedProcess{resource: resource, process: usageAgentProcessFunc(func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := process.Run(ctx)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, closeFailure) {
		t.Fatalf("Run error = %v, want cancellation and close failure", err)
	}
}
func TestRunUsageAgentStopsBeforeCompositionWhenIntentIsDisabled(t *testing.T) {
	composed := false
	dependencies := usageAgentDependencies{
		desired: func(context.Context) (bool, error) { return false, nil },
		prepare: func() error { composed = true; return nil },
	}
	requireUsageAgentNoError(t, runUsageAgent(context.Background(), dependencies))
	if composed {
		t.Fatal("disabled intent reached usage composition")
	}
}
func TestBuildUsageAgentWiresGraphAndClosesStoreAfterProcess(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var runnerConfig agent.RunnerConfig
	var database *store.Store
	var pricedIngest *usageruntime.PricedIngest
	deps := productionUsageAgentDependencies()
	deps.openStore = func(ctx context.Context, path string) (*store.Store, error) {
		if filepath.Base(path) != "usage.db" {
			t.Fatalf("database path = %q", path)
		}
		opened, err := store.Open(ctx, path)
		database = opened
		return opened, err
	}
	deps.newOTelFactory = func(input usageAgentOTelFactoryInput) (usageruntime.OTelRuntimeFactory, error) {
		if input.Ingest == nil || input.Evidence == nil || input.Cursors == nil || input.Diagnostics == nil ||
			input.Outbox == nil || input.Overlay == nil || input.Health == nil || input.RawBodyGap == nil || len(input.SourceTokens) != 2 {
			t.Fatal("OTel factory input is incomplete")
		}
		var ok bool
		pricedIngest, ok = input.Ingest.(*usageruntime.PricedIngest)
		if !ok {
			t.Fatalf("OTel ingest = %T, want shared priced ingest", input.Ingest)
		}
		return degradedUsageAgentOTelFactory(), nil
	}
	deps.newRunner = func(config agent.RunnerConfig) (usageAgentProcess, error) {
		runnerConfig = config
		return usageAgentProcessFunc(func(context.Context) error { return nil }), nil
	}
	process, err := buildUsageAgent(context.Background(), deps)
	if err != nil {
		t.Fatal(err)
	}
	assertUsageAgentRunnerGraph(t, runnerConfig)
	assertUsageAgentPricedIngestPaths(t, pricedIngest, database)
	assertDegradedOTelAllowsScheduler(t, runnerConfig)
	if err := process.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := database.GetHealth(context.Background()); err == nil {
		t.Fatal("usage database remained open after process exit")
	}
}
func assertUsageAgentPricedIngestPaths(t *testing.T, ingest *usageruntime.PricedIngest, database *store.Store) {
	at := time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)
	zero := usage.Int64(0)
	tokens := usage.TokenUsage{InputNonCached: usage.Int64(10), InputCacheRead: zero, InputCacheWrite: zero,
		OutputNonReasoning: usage.Int64(2), OutputReasoning: zero}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Sessions: []usage.Session{{ID: "collector-session", SourceID: usage.SourceCodex,
			CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at, TokenUsage: tokens}},
		Requests: []usage.LogicalRequest{{ID: "collector-request", SessionID: "collector-session",
			SourceID: usage.SourceCodex, Model: "gpt-5.3-codex", CaptureLevel: usage.CaptureLevelRequestReported,
			StartedAt: at, EndedAt: at, TokenUsage: tokens}}}
	if err := ingest.Ingest(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	envelope := realtime.CaptureEnvelope{EnvelopeID: "realtime-envelope", ProducerID: "relay-producer", Sequence: 1,
		Source: usage.SourceRelay, Kind: "provider_usage", SessionID: "realtime-session", RequestID: "realtime-request",
		AttemptID: "realtime-attempt", OccurredAt: at, Records: []realtime.SemanticRecord{{Kind: "provider_usage",
			SessionID: "realtime-session", RequestID: "realtime-request", AttemptID: "realtime-attempt", OccurredAt: at,
			Attributes: map[string]string{"provider": "openai", "model": "gpt-5.3-codex", "billing_surface": "api",
				"input_non_cached": "10", "input_cache_read": "0", "input_cache_write": "0",
				"output_non_reasoning": "2", "output_reasoning": "0"}}}}
	if err := realtime.NewAdapter(ingest).Ingest(context.Background(), envelope); err != nil {
		t.Fatal(err)
	}
	collectorAttempt := pricedRequestAttempt(t, database, "collector-request")
	realtimeAttempt := pricedRequestAttempt(t, database, "realtime-request")
	if !usage.IsRequestInferredAttempt(collectorAttempt) || usage.IsRequestInferredAttempt(realtimeAttempt) {
		t.Fatalf("collector/realtime inferred identity = %q/%q", collectorAttempt.ID, realtimeAttempt.ID)
	}
}
func assertDegradedOTelAllowsScheduler(t *testing.T, config agent.RunnerConfig) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := config.Hooks[3].Start(ctx); err != nil {
		t.Fatalf("degraded OTel start: %v", err)
	}
	if _, err := config.Scheduler.Start(ctx); err != nil {
		t.Fatalf("scheduler after degraded OTel: %v", err)
	}
	shutdown, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if err := errors.Join(config.Scheduler.Shutdown(shutdown), config.Hooks[3].Shutdown(shutdown)); err != nil {
		t.Fatal(err)
	}
}
func pricedRequestAttempt(t *testing.T, database *store.Store, requestID string) usage.NetworkAttempt {
	detail, err := database.GetRequest(context.Background(), requestID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Attempts) != 1 || detail.Attempts[0].PricingSnapshotID == "" || detail.Attempts[0].CostMicroUSD == nil {
		t.Fatalf("priced request %s = %#v", requestID, detail.Attempts)
	}
	return detail.Attempts[0]
}
func TestProductionUsageAgentOTelFactoryStartsAndStopsFreshGeneration(t *testing.T) {
	factory, database := newProductionUsageAgentOTelFactoryForTest(t)
	defer database.Close()
	var receiverConfig otel.Config
	factory.newReceiver = func(config otel.Config, sink realtime.DurableSink) (*otel.Receiver, error) {
		receiverConfig = config
		return otel.NewReceiver(config, sink)
	}
	children, err := factory.NewRuntime(context.Background())
	requireUsageAgentNoError(t, err)
	claudeToken, codexToken := receiverConfig.SourceTokens[overlay.Claude], receiverConfig.SourceTokens[overlay.Codex]
	if receiverConfig.Token != "" || claudeToken == "" || codexToken == "" || claudeToken == codexToken {
		t.Fatal("receiver auth used master or invalid source tokens")
	}
	planner := otel.NewFanoutPlanner(otel.OriginalExporterSnapshot{}, nil, otel.FanoutPlannerOptions{})
	if _, err := factory.input.Outbox.Register(planner); !errors.Is(err, usageruntime.ErrOutboxPlannerActive) {
		t.Fatalf("outbox active registration error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := children.Fanout.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := children.Receiver.Start(ctx); err != nil {
		_ = children.Fanout.Shutdown(context.Background())
		t.Fatal(err)
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if err := errors.Join(children.Receiver.Shutdown(shutdownCtx), children.Fanout.Shutdown(shutdownCtx)); err != nil {
		t.Fatal(err)
	}
}
func TestProductionUsageAgentOTelFactoryRetriesCanceledOutboxShutdown(t *testing.T) {
	factory, database := newProductionUsageAgentOTelFactoryForTest(t)
	defer database.Close()
	failed, err := factory.NewRuntime(context.Background())
	requireUsageAgentNoError(t, err)
	canceled, stopStart := context.WithCancel(context.Background())
	stopStart()
	if err := failed.Fanout.Start(canceled); err != nil {
		t.Fatal(err)
	}
	owner := failed.Fanout.(*usageAgentOTelFanoutHook)
	if err := failed.Fanout.Shutdown(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled outbox shutdown error = %v", err)
	}
	if owner.resources.isClosed() {
		t.Fatal("canceled outbox drain closed generation resources")
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if err := failed.Fanout.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	if !owner.resources.isClosed() {
		t.Fatal("fanout-first failure left OTel generation resources open")
	}
	registration, err := factory.input.Outbox.Register(otel.NewFanoutPlanner(otel.OriginalExporterSnapshot{}, nil, otel.FanoutPlannerOptions{}))
	if err != nil {
		t.Fatalf("outbox registration remained active after shutdown: %v", err)
	}
	if err := registration.Close(shutdownCtx); err != nil {
		t.Fatal(err)
	}
}
func newProductionUsageAgentOTelFactoryForTest(t *testing.T) (*productionUsageAgentOTelFactory, *store.Store) {
	t.Setenv("HOME", t.TempDir())
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	database, err := store.Open(context.Background(), appdata.UsageDatabasePath())
	requireUsageAgentNoError(t, err)
	input := productionUsageAgentOTelInputForTest(t, database)
	built, err := newProductionUsageAgentOTelFactory(input)
	if err != nil {
		_ = database.Close()
		t.Fatal(err)
	}
	factory := built.(*productionUsageAgentOTelFactory)
	factory.listen = func() (net.Listener, error) { return net.Listen("tcp", "127.0.0.1:0") }
	return factory, database
}
func productionUsageAgentOTelInputForTest(t *testing.T, database *store.Store) usageAgentOTelFactoryInput {
	blobs := store.NewBlobStore()
	evidence, err := usageruntime.NewEvidenceStore(blobs)
	requireUsageAgentNoError(t, err)
	cursors, err := usageruntime.NewRawBodyCursorStore(database)
	requireUsageAgentNoError(t, err)
	diagnostics, err := usageruntime.NewPersistentFanoutDiagnosticSink(database)
	requireUsageAgentNoError(t, err)
	sourceTokens, err := loadUsageAgentSourceTokens()
	requireUsageAgentNoError(t, err)
	overlay, err := usageruntime.NewProductionOverlayControl(sourceTokens)
	requireUsageAgentNoError(t, err)
	health := usageruntime.NewRuntimeHealth()
	outbox := usageruntime.NewOutboxRegistry(usageruntime.OutboxRegistryConfig{Diagnostics: diagnostics, Health: health})
	return usageAgentOTelFactoryInput{Ingest: database, Evidence: evidence, Cursors: cursors, Diagnostics: diagnostics,
		Outbox: outbox, Overlay: overlay, Health: health, SourceTokens: sourceTokens,
		RawBodyGap: func(context.Context, otel.RawBodyGap) {}}
}
func TestBuildUsageAgentClosesStoreWhenRunnerConstructionFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	buildFailure := errors.New("runner construction")
	var database *store.Store
	deps := productionUsageAgentDependencies()
	deps.openStore = func(ctx context.Context, path string) (*store.Store, error) {
		opened, err := store.Open(ctx, path)
		database = opened
		return opened, err
	}
	deps.newRunner = func(agent.RunnerConfig) (usageAgentProcess, error) {
		return nil, buildFailure
	}
	_, err := buildUsageAgent(context.Background(), deps)
	if !errors.Is(err, buildFailure) {
		t.Fatalf("build error = %v", err)
	}
	if _, err := database.GetHealth(context.Background()); err == nil {
		t.Fatal("usage database remained open after runner construction failure")
	}
}
func assertUsageAgentRunnerGraph(t *testing.T, runnerConfig agent.RunnerConfig) {
	if runnerConfig.Service == nil || runnerConfig.Events == nil || runnerConfig.Scheduler == nil {
		t.Fatal("runner graph is incomplete")
	}
	if len(runnerConfig.Hooks) != 4 {
		t.Fatalf("runner hooks = %d, want store/orphan/realtime/otel", len(runnerConfig.Hooks))
	}
	if _, ok := runnerConfig.Hooks[0].(*usageAgentResourceHook); !ok {
		t.Fatalf("first hook = %T, want store owner", runnerConfig.Hooks[0])
	}
	if _, ok := runnerConfig.Hooks[1].(*agent.OrphanMonitor); !ok {
		t.Fatalf("second hook = %T, want orphan monitor", runnerConfig.Hooks[1])
	}
	if _, err := runnerConfig.Service.SetAgentEnabled(context.Background(), true); err != nil {
		t.Fatalf("idempotent self-enable failed: %v", err)
	}
	if _, err := runnerConfig.Service.SetAgentEnabled(context.Background(), false); err == nil {
		t.Fatal("agent process was allowed to unregister itself")
	}
}

type usageAgentProcessFunc func(context.Context) error

func (run usageAgentProcessFunc) Run(ctx context.Context) error { return run(ctx) }
func degradedUsageAgentOTelFactory() usageruntime.OTelRuntimeFactory {
	return usageruntime.OTelRuntimeFactoryFunc(func(context.Context) (usageruntime.OTelRuntimeChildren, error) {
		return usageruntime.OTelRuntimeChildren{}, errors.New("expected OTel startup failure")
	})
}
func requireUsageAgentNoError(t *testing.T, err error) {
	if err != nil {
		t.Fatal(err)
	}
}
