package app

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"cursor/internal/bridge"
)

func TestWindowsAdditionalBrowserArgs(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want []string
	}{
		{name: "unset"},
		{name: "enabled with one", env: "1", want: []string{"--no-sandbox"}},
		{name: "enabled with true", env: " true ", want: []string{"--no-sandbox"}},
		{name: "disabled", env: "false"},
		{name: "invalid", env: "yes"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(disableWebViewSandboxEnv, tt.env)
			if got := windowsAdditionalBrowserArgs(); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("windowsAdditionalBrowserArgs() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPrepareDesktopUsageServicesReconcilesBeforeProxyAndContinuesOnFailure(t *testing.T) {
	sentinel := errors.New("reconcile failed")
	calls := []string{}
	var reported error
	desktop := &DesktopUsage{reconcileAgent: func(ctx context.Context) error {
		calls = append(calls, "reconcile")
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > desktopUsageReconcileTimeout {
			t.Fatalf("reconcile context deadline = %v, %v", deadline, ok)
		}
		return sentinel
	}}
	wantProxy := new(bridge.ProxyService)
	usage, proxy, err := prepareDesktopUsageServices(desktopUsageBootstrap{
		newUsage: func() (*DesktopUsage, error) {
			calls = append(calls, "usage")
			return desktop, nil
		},
		newProxy: func(bridge.ProxyServiceOption) *bridge.ProxyService {
			calls = append(calls, "proxy")
			return wantProxy
		},
		onReconcileFailure: func(cause error) {
			calls = append(calls, "log")
			reported = cause
		},
	})
	if err != nil || usage != desktop || proxy != wantProxy {
		t.Fatalf("bootstrap usage=%p proxy=%p error=%v", usage, proxy, err)
	}
	// The registration cause is the only diagnostic a user can send back; a
	// canned message alone made a launchctl failure undebuggable from app.log.
	if !errors.Is(reported, sentinel) {
		t.Fatalf("reconcile failure hook received %v, want the underlying cause", reported)
	}
	if !reflect.DeepEqual(calls, []string{"usage", "reconcile", "log", "proxy"}) {
		t.Fatalf("bootstrap order = %v", calls)
	}
}

// A 10s budget SIGKILLed launchctl kickstart mid-registration on a cold start,
// and repair then rolled the LaunchAgent back, so usage collection stayed dead
// for the whole session. Only the first reconcile pays this cost; afterwards
// applyInstall takes the already-installed fast path.
func TestDesktopUsageReconcileBudgetCoversColdLaunchdRegistration(t *testing.T) {
	if desktopUsageReconcileTimeout < 60*time.Second {
		t.Fatalf("reconcile budget = %v, too tight for a cold launchd registration",
			desktopUsageReconcileTimeout)
	}
}
