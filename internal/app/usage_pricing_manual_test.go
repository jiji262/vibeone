package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"

	"cursor/internal/usage/pricing"
	usageService "cursor/internal/usage/service"
)

// 启动补价占着令牌时,「立即更新」不排队、立即报「正在更新」;令牌放回后照常执行。全程不靠睡眠。
func TestPricingMaintenanceManualUpdateIsBusyWhileStartupWorkRuns(t *testing.T) {
	fixture := newMaintenanceFixture(false, true)
	fixture.startupGate = make(chan struct{})
	release := sync.OnceFunc(func() { close(fixture.startupGate) })
	hook := newTestMaintenanceHook(fixture)
	startMaintenance(t, hook)
	t.Cleanup(release)
	receive(t, fixture.entered, "启动补价开始")
	if _, err := hook.UpdateCommunityPrices(context.Background()); !errors.Is(err, usageService.ErrCommunityPricesBusy) {
		t.Fatalf("manual update during startup err = %v, want busy", err)
	}
	release()
	receive(t, fixture.repriced, "启动补价结束")
	receive(t, fixture.afterCalls, "启动工作放回令牌")
	result, err := hook.UpdateCommunityPrices(context.Background())
	if err != nil || !result.Updated || result.Entries != testCommunityEntries || result.CheckedAt.IsZero() {
		t.Fatalf("manual result = %#v, %v", result, err)
	}
	if scope := receive(t, fixture.repriced, "手动更新后的社区价补价"); scope != communityRepriceScope {
		t.Fatalf("follow-up reprice scope = %#v", scope)
	}
	want := []string{"reprice:full", "refresh:manual", "reprice:community"}
	if got := fixture.snapshot(); !slices.Equal(got, want) || fixture.overlap.Load() {
		t.Fatalf("steps = %q overlap=%v, want %q", got, fixture.overlap.Load(), want)
	}
}

func TestPricingMaintenanceManualUpdateReportsPublicFailures(t *testing.T) {
	for name, tc := range map[string]struct{ cause, want error }{
		"unreachable": {fmt.Errorf("%w: dial tcp: connection refused", pricing.ErrCommunityFetchFailed),
			usageService.ErrCommunityPricesUnreachable},
		"rejected": {fmt.Errorf("%w: community price table shrank", pricing.ErrCommunityTableRejected),
			usageService.ErrCommunityPricesRejected},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newMaintenanceFixture(false, false)
			fixture.refreshErr = tc.cause
			if _, err := newTestMaintenanceHook(fixture).UpdateCommunityPrices(context.Background()); err != tc.want {
				t.Fatalf("manual failure = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCommunityUpdateErrorKeepsCancellationAndUnknownCauses(t *testing.T) {
	canceled := fmt.Errorf("%w: %w", pricing.ErrCommunityFetchFailed, context.Canceled)
	if err := communityUpdateError(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled = %v", err)
	}
	disk := errors.New("disk full")
	if err := communityUpdateError(disk); err != disk {
		t.Fatalf("unknown cause = %v", err)
	}
}

func TestPricingMaintenanceRefusesManualUpdateAfterShutdown(t *testing.T) {
	fixture := newMaintenanceFixture(false, true)
	hook := newTestMaintenanceHook(fixture)
	if err := hook.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := hook.UpdateCommunityPrices(context.Background()); !errors.Is(err, context.Canceled) {
		t.Fatalf("manual after shutdown err = %v", err)
	}
	if steps := fixture.snapshot(); len(steps) != 0 {
		t.Fatalf("steps after shutdown = %q", steps)
	}
}

type catalogCheckStub struct {
	usageService.PricingUpdater
	result pricing.UpdateResult
	err    error
}

func (stub catalogCheckStub) Check(context.Context, pricing.CheckInput) (pricing.UpdateResult, error) {
	return stub.result, stub.err
}

func TestCatalogCheckRepriceOnlyAfterInstall(t *testing.T) {
	for name, tc := range map[string]struct {
		stub  catalogCheckStub
		calls int
	}{
		"installed":       {catalogCheckStub{result: pricing.UpdateResult{Updated: true}}, 1},
		"already_current": {catalogCheckStub{result: pricing.UpdateResult{Updated: false}}, 0},
		"failed":          {catalogCheckStub{result: pricing.UpdateResult{Updated: true}, err: errors.New("bad signature")}, 0},
	} {
		calls := 0
		checker := catalogCheckReprice{PricingUpdater: tc.stub, onInstalled: func() { calls++ }, rewriteSettings: noSettingsRewrite}
		_, _ = checker.Check(context.Background(), pricing.CheckInput{})
		if calls != tc.calls {
			t.Errorf("%s: onInstalled calls = %d, want %d", name, calls, tc.calls)
		}
	}
}

// 手动「检查价格表」装上新精选表后,hook 在后台补价(修正 + 社区 + 未定价),与其他定价工作串行。
func TestPricingMaintenanceRepricesCorrectionsAfterCatalogInstall(t *testing.T) {
	fixture := newMaintenanceFixture(false, false)
	hook := newTestMaintenanceHook(fixture)
	startMaintenance(t, hook)
	receive(t, fixture.repriced, "启动补价")
	receive(t, fixture.afterCalls, "首次定时检查")
	checker := catalogCheckReprice{PricingUpdater: catalogCheckStub{result: pricing.UpdateResult{Updated: true}},
		onInstalled: hook.catalogInstalled, rewriteSettings: noSettingsRewrite}
	if _, err := checker.Check(context.Background(), pricing.CheckInput{}); err != nil {
		t.Fatal(err)
	}
	if scope := receive(t, fixture.repriced, "装上新精选表后的补价"); scope != catalogRepriceScope {
		t.Fatalf("catalog reprice scope = %#v", scope)
	}
	if got := fixture.snapshot(); !slices.Equal(got, []string{"reprice:full", "reprice:full"}) || fixture.overlap.Load() {
		t.Fatalf("steps = %q overlap=%v", got, fixture.overlap.Load())
	}
}

func noSettingsRewrite(context.Context) (bool, error) { return false, nil }
