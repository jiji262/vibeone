package app

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage/otel"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/realtime"
	usageruntime "cursor/internal/usage/runtime"
	"cursor/internal/usage/store"
)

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
	snapshotID, err := otel.ParseExporterSnapshotID(receiverConfig.Fanout.SnapshotID())
	if err != nil {
		t.Fatalf("receiver planner snapshot ID = %q: %v", receiverConfig.Fanout.SnapshotID(), err)
	}
	if _, err := factory.input.Catalog.Load(context.Background(), snapshotID); err != nil {
		t.Fatalf("receiver planner snapshot was not cataloged: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := children.Registration.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := children.Receiver.Start(ctx); err != nil {
		_ = children.Registration.Shutdown(context.Background())
		t.Fatal(err)
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if err := errors.Join(children.Receiver.Shutdown(shutdownCtx), children.Registration.Shutdown(shutdownCtx)); err != nil {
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
	if err := failed.Registration.Start(canceled); err != nil {
		t.Fatal(err)
	}
	owner := failed.Registration.(*usageAgentOTelFanoutHook)
	if err := failed.Registration.Shutdown(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled outbox shutdown error = %v", err)
	}
	if owner.resources.isClosed() {
		t.Fatal("canceled outbox drain closed generation resources")
	}
	shutdownCtx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	if err := failed.Registration.Shutdown(shutdownCtx); err != nil {
		t.Fatal(err)
	}
	if !owner.resources.isClosed() {
		t.Fatal("fanout-first failure left OTel generation resources open")
	}
	registration, err := factory.input.Outbox.Register(otel.NewFanoutPlanner(
		otel.OriginalExporterSnapshot{}, nil, otel.FanoutPlannerOptions{}))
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
	overlayControl, err := usageruntime.NewProductionOverlayControl(sourceTokens)
	requireUsageAgentNoError(t, err)
	health := usageruntime.NewRuntimeHealth()
	catalog, err := usageruntime.OpenExporterSnapshotCatalog()
	requireUsageAgentNoError(t, err)
	t.Cleanup(func() { _ = catalog.Close() })
	appender := usageruntime.NewCurrentFanoutAppender()
	resolver, err := usageruntime.NewExporterSnapshotResolver(usageruntime.ExporterSnapshotResolverConfig{
		Catalog: catalog, Appender: appender,
		LocalTokens:    []string{sourceTokens[overlay.Claude], sourceTokens[overlay.Codex]},
		LocalEndpoints: []string{otel.DefaultAddress},
	})
	requireUsageAgentNoError(t, err)
	outbox := usageruntime.NewOutboxRegistry(usageruntime.OutboxRegistryConfig{
		Diagnostics: diagnostics, Resolver: resolver, Health: health,
	})
	return usageAgentOTelFactoryInput{Ingest: database, Evidence: evidence, Cursors: cursors, Diagnostics: diagnostics,
		Outbox: outbox, Overlay: overlayControl, Health: health, SourceTokens: sourceTokens,
		RawBodyGap: func(context.Context, otel.RawBodyGap) {}, Catalog: catalog, FanoutAppender: appender}
}
