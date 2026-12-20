package service

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/pricing"
)

func TestScanExportDeleteAndControls(t *testing.T) {
	config := testServiceConfig()
	scan := config.ScanController.(*fakeScanController)
	scan.result = ScanSubmission{State: "running", QueueToken: "queue-1"}
	repo := config.Repository.(*fakeRepository)
	repo.exportFn = func(_ context.Context, request usage.ExportRequest, _ ExportOptions) (usage.ExportResult, error) {
		return usage.ExportResult{Artifact: usage.Artifact{Filename: request.Format}}, nil
	}
	repo.deleteFn = func(_ context.Context, request usage.DeleteRequest) (usage.DeleteResult, error) {
		return usage.DeleteResult{SessionsDeleted: int64(len(request.Scope.Identities)),
			MaintenancePending: true, MaintenanceAction: "retry local usage maintenance"}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := service.RunScan(context.Background(), usage.ScanRequest{SourceIDs: []string{usage.SourceCodex}, Mode: usage.ScanModeScan})
	if err != nil || submission.QueueToken != "queue-1" || scan.request.SourceIDs[0] != usage.SourceCodex {
		t.Fatalf("scan=%#v request=%#v err=%v", submission, scan.request, err)
	}
	status, err := service.GetScanStatus(context.Background(), submission.QueueToken)
	if err != nil || status.State != "running" || status.QueueToken != submission.QueueToken {
		t.Fatalf("scan status=%#v err=%v", status, err)
	}
	exported, err := service.Export(context.Background(), usage.ExportRequest{Filter: testFilter(), Format: "json"})
	if err != nil || exported.Artifact.Filename != "json" {
		t.Fatalf("export=%#v err=%v", exported, err)
	}
	deleted, err := service.Delete(context.Background(), usage.DeleteScope{Filter: testFilter(), Identities: []string{"session:1"}})
	if err != nil || deleted.SessionsDeleted != 1 || !deleted.MaintenancePending || deleted.MaintenanceAction == "" {
		t.Fatalf("delete=%#v err=%v", deleted, err)
	}
	if result, err := service.SetAgentEnabled(context.Background(), true); err != nil || !result.Enabled {
		t.Fatalf("agent=%#v err=%v", result, err)
	}
	if result, err := service.SetOTelEnabled(context.Background(), false); err != nil || result.Enabled {
		t.Fatalf("otel=%#v err=%v", result, err)
	}
}

func TestExportsUseDedicatedSingleSlotWithoutBlockingDashboard(t *testing.T) {
	config := testServiceConfig()
	repo := config.Repository.(*fakeRepository)
	entered, release := make(chan struct{}), make(chan struct{})
	var exportCalls atomic.Int32
	repo.exportFn = func(ctx context.Context, _ usage.ExportRequest, _ ExportOptions) (usage.ExportResult, error) {
		if exportCalls.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return usage.ExportResult{}, ctx.Err()
			}
		}
		return usage.ExportResult{}, nil
	}
	dashboardCalled := make(chan struct{}, 1)
	repo.dashboardFn = func(context.Context, usage.DashboardFilter) (usage.Dashboard, error) {
		dashboardCalled <- struct{}{}
		return usage.Dashboard{}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 4)
	request := usage.ExportRequest{Filter: testFilter(), Format: "json"}
	for range 4 {
		go func() { _, exportErr := service.Export(context.Background(), request); done <- exportErr }()
	}
	<-entered
	if _, err := service.GetDashboard(context.Background(), testFilter()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-dashboardCalled:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("dashboard was starved by exports")
	}
	if exportCalls.Load() != 1 {
		t.Fatalf("concurrent repository exports = %d", exportCalls.Load())
	}
	close(release)
	for range 4 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

func TestCanceledExportAdmissionReleasesAndMaxBytesIsEnforced(t *testing.T) {
	config := testServiceConfig()
	config.MaxExportBytes = 1024
	repo := config.Repository.(*fakeRepository)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	repo.exportFn = func(ctx context.Context, _ usage.ExportRequest, options ExportOptions) (usage.ExportResult, error) {
		if options.MaxBytes != 1024 {
			t.Fatalf("export options = %#v", options)
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
			return usage.ExportResult{}, ctx.Err()
		}
		return usage.ExportResult{Artifact: usage.Artifact{SizeBytes: 1025}}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	request := usage.ExportRequest{Filter: testFilter(), Format: "json"}
	firstDone := make(chan error, 1)
	go func() { _, exportErr := service.Export(context.Background(), request); firstDone <- exportErr }()
	<-entered
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Export(cancelled, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled admission error = %v", err)
	}
	close(release)
	if err := <-firstDone; err == nil {
		t.Fatal("expected oversized export rejection")
	}
}

func TestCheckPriceCatalogUpdateDropsPrivatePath(t *testing.T) {
	config := testServiceConfig()
	price := config.PricingUpdater.(*fakePricing)
	price.check = pricing.UpdateResult{CatalogVersion: "v2", CatalogPath: "/private/catalog.json", Updated: true}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.CheckPriceCatalogUpdate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !result.Updated || result.Version != "v2" || result.Message != "" {
		t.Fatalf("result = %#v", result)
	}
}

func TestPriceCheckSerializesWithSettingsMutation(t *testing.T) {
	config := testServiceConfig()
	price := config.PricingUpdater.(*fakePricing)
	entered, release := make(chan struct{}), make(chan struct{})
	price.checkFn = func(context.Context, pricing.CheckInput) (pricing.UpdateResult, error) {
		close(entered)
		<-release
		return pricing.UpdateResult{}, nil
	}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	checkDone := make(chan error, 1)
	go func() { _, checkErr := service.CheckPriceCatalogUpdate(context.Background()); checkDone <- checkErr }()
	<-entered
	updateDone := make(chan error, 1)
	update := usage.SettingsUpdate{Sources: usage.DefaultSettings().Sources, ScanIntervalMinutes: 30, BackfillDays: 90}
	go func() { _, updateErr := service.UpdateSettings(context.Background(), update); updateDone <- updateErr }()
	select {
	case err := <-updateDone:
		t.Fatalf("settings update overtook price check: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-checkDone; err != nil {
		t.Fatal(err)
	}
	if err := <-updateDone; err != nil {
		t.Fatal(err)
	}
}

func TestOTelControlFailureDoesNotPersistSetting(t *testing.T) {
	config := testServiceConfig()
	saved := usage.DefaultSettings()
	saved.OTelEnabled = true
	config.SettingsStore = &memorySettingsStore{settings: saved, exists: true}
	control := config.OTelControl.(*fakeControl)
	control.err = errFixture
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetOTelEnabled(context.Background(), false); err == nil {
		t.Fatal("expected control failure")
	}
	settings, err := service.GetSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !settings.OTelEnabled {
		t.Fatal("failed control persisted disabled state")
	}
}

func TestOTelSetterReconcilesRuntimeWhenPersistedValueAlreadyMatches(t *testing.T) {
	config := testServiceConfig()
	saved := usage.DefaultSettings()
	saved.OTelEnabled = true
	config.SettingsStore = &memorySettingsStore{settings: saved, exists: true}
	control := config.OTelControl.(*fakeControl)
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetOTelEnabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if len(control.values) != 1 || !control.values[0] {
		t.Fatalf("control calls = %v", control.values)
	}
}

func TestOTelRollbackUsesFreshBoundedContextAfterMutationTimeout(t *testing.T) {
	config := testServiceConfig()
	saved := usage.DefaultSettings()
	saved.OTelEnabled = true
	config.SettingsStore = &memorySettingsStore{settings: saved, exists: true}
	config.MutationTimeout = 10 * time.Millisecond
	price := config.PricingUpdater.(*fakePricing)
	price.projectFn = func(ctx context.Context, _ pricing.SettingsProjectionInput) (pricing.PricingSettingsView, error) {
		<-ctx.Done()
		return pricing.PricingSettingsView{}, ctx.Err()
	}
	control := config.OTelControl.(*fakeControl)
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetOTelEnabled(context.Background(), false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v", err)
	}
	if len(control.values) != 2 || control.values[0] || !control.values[1] {
		t.Fatalf("control calls = %v", control.values)
	}
	if control.states[1] != nil {
		t.Fatalf("rollback inherited cancellation: %v", control.states[1])
	}
}

func TestOTelRollbackFailureIsReturnedAsStableDiagnostic(t *testing.T) {
	config := testServiceConfig()
	saved := usage.DefaultSettings()
	saved.OTelEnabled = true
	config.SettingsStore = &memorySettingsStore{settings: saved, exists: true}
	price := config.PricingUpdater.(*fakePricing)
	price.projectErr = errFixture
	control := config.OTelControl.(*fakeControl)
	control.errors = []error{nil, errFixture}
	service, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetOTelEnabled(context.Background(), false); !errors.Is(err, ErrOTelRollback) {
		t.Fatalf("error = %v", err)
	}
}
