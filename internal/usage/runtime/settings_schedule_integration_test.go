package runtime

import (
	"context"
	"sync"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/pricing"
	usageService "cursor/internal/usage/service"
	"cursor/internal/usage/store"
)

func TestUpdateSettingsReconfiguresRunningSchedulerAfterCommittedCAS(t *testing.T) {
	now := time.Date(2026, 8, 11, 0, 0, 0, 0, time.UTC)
	backend := &committingSettingsStore{snapshot: store.SettingsSnapshot{
		Settings: usage.DefaultSettings(), Revision: 4, Exists: true,
	}}
	ticker := newSettingsTicker()
	scanner := &settingsScanner{jobs: make(chan agent.ScanJob, 4)}
	scheduler, err := agent.NewScheduler(agent.SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer shutdownSettingsScheduler(t, scheduler)
	initial := scanner.next(t)
	if initial.Metadata.BackfillDays != usage.DefaultBackfillDays {
		t.Fatalf("initial backfill days = %d", initial.Metadata.BackfillDays)
	}

	schedule, err := NewScheduleAdapter(scheduler)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := NewSettingsStore(backend, &aliasSinkStub{}, schedule)
	if err != nil {
		t.Fatal(err)
	}
	service, err := usageService.New(usageService.Config{
		Repository: &settingsServiceRepository{}, ArtifactReader: settingsArtifactReader{},
		SettingsStore: settings, ScanController: settingsScanController{},
		PricingUpdater: settingsPricing{}, AgentControl: settingsAgentControl{}, OTelControl: settingsOTelControl{},
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	updated, err := service.UpdateSettings(context.Background(), usage.SettingsUpdate{
		Sources: usage.DefaultSettings().Sources, ScanIntervalMinutes: 45, BackfillDays: 21,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ScanIntervalMinutes != 45 || updated.BackfillDays != 21 {
		t.Fatalf("updated settings = %#v", updated)
	}
	if backend.snapshot.Revision != 5 || backend.snapshot.Settings.BackfillDays != 21 {
		t.Fatalf("persisted settings = %#v", backend.snapshot)
	}
	if ticker.interval() != 45*time.Minute || ticker.resetCount() < 2 {
		t.Fatalf("ticker interval/resets = %v/%d", ticker.interval(), ticker.resetCount())
	}
	ticker.tick()
	next := scanner.next(t)
	if next.Metadata.History != agent.HistoryRecent || next.Metadata.BackfillDays != 21 {
		t.Fatalf("reconfigured scheduled job = %#v", next)
	}
}

func TestScheduleAdapterTreatsShutdownRaceAsInactiveRuntime(t *testing.T) {
	scanner := &settingsScanner{jobs: make(chan agent.ScanJob, 1)}
	ticker := newSettingsTicker()
	scheduler, err := agent.NewScheduler(agent.SchedulerConfig{Scanner: scanner, TickerFactory: ticker.factory})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scheduler.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	scanner.next(t)
	shutdownSettingsScheduler(t, scheduler)
	adapter, err := NewScheduleAdapter(scheduler)
	if err != nil {
		t.Fatal(err)
	}
	adapter.SettingsCommitted(usage.Settings{ScanIntervalMinutes: 45, BackfillDays: 21})
	if ticker.resetCount() != 1 {
		t.Fatalf("shutdown race reset ticker %d times", ticker.resetCount())
	}
}

func TestSettingsStoreNotifiesScheduleOnlyAfterSuccessfulCAS(t *testing.T) {
	backend := &committingSettingsStore{snapshot: store.SettingsSnapshot{
		Settings: usage.DefaultSettings(), Revision: 4, Exists: true,
	}}
	observer := &orderedSettingsObserver{backend: backend}
	adapter, err := NewSettingsStore(backend, &aliasSinkStub{}, observer)
	if err != nil {
		t.Fatal(err)
	}
	if err := adapter.CompareAndSwap(context.Background(), 3, usage.DefaultSettings()); err == nil {
		t.Fatal("conflicting compare-and-swap succeeded")
	}
	if observer.commits != 0 {
		t.Fatalf("observer ran for conflict: %#v", observer)
	}
	if err := adapter.CompareAndSwap(context.Background(), 4, usage.DefaultSettings()); err != nil {
		t.Fatal(err)
	}
	if observer.commits != 1 || observer.revision != 5 {
		t.Fatalf("observer order = %#v", observer)
	}
}

type committingSettingsStore struct{ snapshot store.SettingsSnapshot }

func (repository *committingSettingsStore) LoadSettings(context.Context) (store.SettingsSnapshot, error) {
	return repository.snapshot, nil
}

type orderedSettingsObserver struct {
	backend  *committingSettingsStore
	commits  int
	revision uint64
}

func (*orderedSettingsObserver) ValidateCommittedSettings(usage.Settings) error { return nil }

func (observer *orderedSettingsObserver) SettingsCommitted(usage.Settings) {
	observer.commits++
	observer.revision = observer.backend.snapshot.Revision
}

func (repository *committingSettingsStore) CompareAndSwapSettings(_ context.Context, revision uint64, settings usage.Settings) error {
	if revision != repository.snapshot.Revision {
		return store.ErrSettingsConflict
	}
	repository.snapshot = store.SettingsSnapshot{Settings: settings, Revision: revision + 1, Exists: true}
	return nil
}

type settingsTicker struct {
	mu      sync.Mutex
	ch      chan time.Time
	value   time.Duration
	resets  int
	stopped bool
}

func newSettingsTicker() *settingsTicker { return &settingsTicker{ch: make(chan time.Time, 2)} }

func (ticker *settingsTicker) factory(interval time.Duration) agent.SchedulerTicker {
	ticker.Reset(interval)
	return ticker
}

func (ticker *settingsTicker) Chan() <-chan time.Time { return ticker.ch }

func (ticker *settingsTicker) Reset(interval time.Duration) {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	ticker.value, ticker.resets = interval, ticker.resets+1
}

func (ticker *settingsTicker) Stop() {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	ticker.stopped = true
}

func (ticker *settingsTicker) tick() {
	ticker.mu.Lock()
	stopped := ticker.stopped
	ticker.mu.Unlock()
	if !stopped {
		ticker.ch <- time.Now()
	}
}

func (ticker *settingsTicker) interval() time.Duration {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	return ticker.value
}

func (ticker *settingsTicker) resetCount() int {
	ticker.mu.Lock()
	defer ticker.mu.Unlock()
	return ticker.resets
}

type settingsScanner struct{ jobs chan agent.ScanJob }

func (scanner *settingsScanner) Scan(_ context.Context, job agent.ScanJob) ([]usage.CollectReport, error) {
	scanner.jobs <- job
	return []usage.CollectReport{{Status: usage.CollectStatusPartial}}, nil
}

func (scanner *settingsScanner) next(t *testing.T) agent.ScanJob {
	t.Helper()
	select {
	case job := <-scanner.jobs:
		return job
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for scheduled scan")
		return agent.ScanJob{}
	}
}

func shutdownSettingsScheduler(t *testing.T, scheduler *agent.Scheduler) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := scheduler.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

type settingsServiceRepository struct{ usageService.Repository }

func (*settingsServiceRepository) UnknownPricingModels(context.Context) ([]pricing.UnknownModel, error) {
	return nil, nil
}

func (*settingsServiceRepository) CommunityPricedModels(context.Context) ([]pricing.CommunityModelUsage, error) {
	return nil, nil
}

type settingsArtifactReader struct{ usageService.ArtifactReader }
type settingsScanController struct{ usageService.ScanController }
type settingsAgentControl struct{ usageService.AgentControl }
type settingsOTelControl struct{ usageService.OTelControl }

type settingsPricing struct{ usageService.PricingUpdater }

func (settingsPricing) Project(_ context.Context, input pricing.SettingsProjectionInput) (pricing.PricingSettingsView, error) {
	return pricing.PricingSettingsView{CatalogVersion: "test", EffectiveAt: input.At}, nil
}
