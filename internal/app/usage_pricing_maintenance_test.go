package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/pricing"
	usageruntime "cursor/internal/usage/runtime"
	usageService "cursor/internal/usage/service"
)

const (
	testMaintenanceFirstDelay = 17 * time.Minute
	// maintenanceHangGuard 只是挂起守卫,不是性能预算。
	maintenanceHangGuard   = 10 * time.Second
	maintenanceChannelSize = 8
	testCommunityEntries   = 321
)

var (
	_ agent.ShutdownPreparer             = (*pricingMaintenanceHook)(nil)
	_ usageService.CommunityPriceUpdater = (*pricingMaintenanceHook)(nil)
)

// maintenanceFixture 记录 hook 做了哪些步骤,并检查任何两步不会同时进行。
// 第一次补价(即启动补价)可以按需卡住:startupGate 不理会取消,waitCancel 一直等到取消。
type maintenanceFixture struct {
	mu          sync.Mutex
	steps       []string
	active      atomic.Int32
	calls       atomic.Int32
	overlap     atomic.Bool
	enabled     bool
	changed     bool
	refreshErr  error
	startupGate chan struct{}
	waitCancel  bool
	entered     chan struct{}
	repriced    chan usageruntime.RepriceScope
	cancelErr   chan error
	afterCalls  chan time.Duration
	wake        chan time.Time
}

func newMaintenanceFixture(enabled, changed bool) *maintenanceFixture {
	return &maintenanceFixture{enabled: enabled, changed: changed, entered: make(chan struct{}, 1),
		repriced: make(chan usageruntime.RepriceScope, maintenanceChannelSize), cancelErr: make(chan error, 1),
		afterCalls: make(chan time.Duration, maintenanceChannelSize), wake: make(chan time.Time)}
}

func (fixture *maintenanceFixture) enter(step string) func() {
	if fixture.active.Add(1) > 1 {
		fixture.overlap.Store(true)
	}
	fixture.mu.Lock()
	fixture.steps = append(fixture.steps, step)
	fixture.mu.Unlock()
	return func() { fixture.active.Add(-1) }
}

func (fixture *maintenanceFixture) snapshot() []string {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	return slices.Clone(fixture.steps)
}

func (fixture *maintenanceFixture) reprice(ctx context.Context, scope usageruntime.RepriceScope) (int, error) {
	defer fixture.enter(repriceStep(scope))()
	if fixture.calls.Add(1) == 1 {
		fixture.blockFirstCall(ctx)
	}
	fixture.repriced <- scope
	return 0, nil
}

func (fixture *maintenanceFixture) blockFirstCall(ctx context.Context) {
	fixture.entered <- struct{}{}
	if fixture.startupGate != nil {
		<-fixture.startupGate
	}
	if fixture.waitCancel {
		<-ctx.Done()
		fixture.cancelErr <- ctx.Err()
	}
}

func (fixture *maintenanceFixture) refresh(_ context.Context, force bool) (bool, error) {
	step := "refresh:auto"
	if force {
		step = "refresh:manual"
	}
	defer fixture.enter(step)()
	return fixture.changed, fixture.refreshErr
}

func repriceStep(scope usageruntime.RepriceScope) string {
	switch {
	case scope.Corrections && scope.Community:
		return "reprice:full"
	case scope.Community:
		return "reprice:community"
	}
	return "reprice:other"
}

func newTestMaintenanceHook(fixture *maintenanceFixture) *pricingMaintenanceHook {
	hook := &pricingMaintenanceHook{
		reprice: fixture.reprice, refresh: fixture.refresh,
		status: func(context.Context) (pricing.CommunityStatus, error) {
			return pricing.CommunityStatus{Version: "litellm:0123456789ab", Entries: testCommunityEntries}, nil
		},
		autoUpdate: func(context.Context) (bool, error) { return fixture.enabled, nil },
		firstDelay: func() time.Duration { return testMaintenanceFirstDelay },
		after: func(delay time.Duration) <-chan time.Time {
			fixture.afterCalls <- delay
			return fixture.wake
		},
		now: func() time.Time { return time.Date(2026, 10, 9, 8, 0, 0, 0, time.UTC) },
	}
	return hook.init()
}

func startMaintenance(t *testing.T, hook *pricingMaintenanceHook) {
	t.Helper()
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), maintenanceHangGuard)
		defer cancel()
		_ = hook.Shutdown(ctx)
	})
}

func receive[T any](t *testing.T, channel <-chan T, what string) T {
	t.Helper()
	select {
	case value := <-channel:
		return value
	case <-time.After(maintenanceHangGuard):
		t.Fatalf("%s 内没有等到%s", maintenanceHangGuard, what)
	}
	var zero T
	return zero
}

func TestPricingMaintenanceStartupRepricesRefreshesThenRepricesCommunity(t *testing.T) {
	fixture := newMaintenanceFixture(true, true)
	startMaintenance(t, newTestMaintenanceHook(fixture))
	if delay := receive(t, fixture.afterCalls, "首次定时检查"); delay != testMaintenanceFirstDelay {
		t.Fatalf("first check delay = %s, want jittered %s", delay, testMaintenanceFirstDelay)
	}
	want := []string{"reprice:full", "refresh:auto", "reprice:community"}
	if got := fixture.snapshot(); !slices.Equal(got, want) {
		t.Fatalf("startup steps = %q, want %q", got, want)
	}
}

func TestPricingMaintenanceSkipsFetchWhenAutoUpdateIsOff(t *testing.T) {
	fixture := newMaintenanceFixture(false, true)
	startMaintenance(t, newTestMaintenanceHook(fixture))
	receive(t, fixture.afterCalls, "首次定时检查")
	if got := fixture.snapshot(); !slices.Equal(got, []string{"reprice:full"}) {
		t.Fatalf("steps with auto update off = %q", got)
	}
}

func TestPricingMaintenanceChecksHourlyAfterJitteredFirstCheck(t *testing.T) {
	fixture := newMaintenanceFixture(true, false)
	startMaintenance(t, newTestMaintenanceHook(fixture))
	receive(t, fixture.afterCalls, "首次定时检查")
	select {
	case fixture.wake <- time.Time{}:
	case <-time.After(maintenanceHangGuard):
		t.Fatal("后台循环没有在等定时检查")
	}
	if delay := receive(t, fixture.afterCalls, "下一次定时检查"); delay != pricingCheckInterval {
		t.Fatalf("next check delay = %s, want %s", delay, pricingCheckInterval)
	}
	want := []string{"reprice:full", "refresh:auto", "refresh:auto"}
	if got := fixture.snapshot(); !slices.Equal(got, want) {
		t.Fatalf("hourly steps = %q, want %q", got, want)
	}
}

// Shutdown 必须等后台工作退出(受关停预算约束);补价卡在写锁上不理会取消时也一样。
func TestPricingMaintenanceShutdownWaitsForRunningWork(t *testing.T) {
	fixture := newMaintenanceFixture(false, false)
	fixture.startupGate = make(chan struct{})
	release := sync.OnceFunc(func() { close(fixture.startupGate) })
	hook := newTestMaintenanceHook(fixture)
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	receive(t, fixture.entered, "启动补价开始")
	hook.PrepareShutdown()
	ctx, cancel := context.WithTimeout(context.Background(), maintenanceHangGuard)
	defer cancel()
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- hook.Shutdown(ctx) }()
	waitForGoroutineStack(t, stackWait{what: "Shutdown 等后台工作退出", match: func(stack string) bool {
		return strings.Contains(stack, "(*pricingMaintenanceHook).waitIdle(")
	}, returned: shutdownDone})
	release()
	if err := receive(t, shutdownDone, "Shutdown 返回"); err != nil || ctx.Err() != nil {
		t.Fatalf("Shutdown err=%v ctx=%v", err, ctx.Err())
	}
	select {
	case <-hook.done:
	default:
		t.Fatal("Shutdown 返回时后台循环仍在跑")
	}
}

func TestPricingMaintenancePrepareShutdownCancelsRunningReprice(t *testing.T) {
	fixture := newMaintenanceFixture(false, false)
	fixture.waitCancel = true
	hook := newTestMaintenanceHook(fixture)
	startMaintenance(t, hook)
	receive(t, fixture.entered, "启动补价开始")
	hook.PrepareShutdown()
	if err := receive(t, fixture.cancelErr, "补价看到取消"); !errors.Is(err, context.Canceled) {
		t.Fatalf("reprice ctx err = %v, want context.Canceled", err)
	}
}

func TestCommunityAutoUpdateDefaultsOnUntilSettingsSaved(t *testing.T) {
	if !communityAutoUpdate(usageService.SettingsSnapshot{}) {
		t.Fatal("unsaved settings must auto-update by default")
	}
	saved := usageService.SettingsSnapshot{Exists: true, Settings: usage.Settings{CommunityPriceAutoUpdate: false}}
	if communityAutoUpdate(saved) {
		t.Fatal("saved off switch ignored")
	}
}
