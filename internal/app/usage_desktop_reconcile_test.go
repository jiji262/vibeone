package app

import (
	"context"
	"errors"
	"testing"
)

func TestDesktopUsageReconcileAgentDelegatesWithoutIPC(t *testing.T) {
	want := errors.New("registration failed")
	calls := 0
	desktop := &DesktopUsage{reconcileAgent: func(ctx context.Context) error {
		calls++
		if ctx == nil {
			t.Fatal("reconcile context is nil")
		}
		return want
	}}
	if err := desktop.ReconcileAgent(context.Background()); !errors.Is(err, want) {
		t.Fatalf("ReconcileAgent() error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("reconcile calls = %d", calls)
	}
}

func TestDesktopUsageReconcileAgentRejectsInvalidLifecycle(t *testing.T) {
	if err := (*DesktopUsage)(nil).ReconcileAgent(context.Background()); err == nil {
		t.Fatal("nil desktop usage reconciled")
	}
	if err := (&DesktopUsage{}).ReconcileAgent(nil); err == nil {
		t.Fatal("nil reconcile dependency and context accepted")
	}
}
