package runtime

import (
	"context"
	"testing"

	"cursor/internal/usage/overlay"
)

func TestOverlayControlCleanupPassesCallerContext(t *testing.T) {
	manager := newOverlayManagerStub()
	manager.enabled[overlay.Claude], manager.enabled[overlay.Codex] = true, true
	control := newTestOverlayControl(t, manager)
	restoreCtx := context.WithValue(context.Background(), overlayContextTestKey{}, "restore")

	if err := control.RestoreUsageOverlays(restoreCtx); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"is-enabled:claude", "is-enabled:codex", "disable:claude", "disable:codex"} {
		assertSameContext(t, manager, key, restoreCtx)
	}

	manager.contexts = map[string][]context.Context{}
	reapplyCtx := context.WithValue(context.Background(), overlayContextTestKey{}, "reapply")
	if err := control.ReapplyUsageOverlays(reapplyCtx); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"is-enabled:claude", "is-enabled:codex", "enable:claude", "enable:codex"} {
		assertSameContext(t, manager, key, reapplyCtx)
	}
}

func TestOverlayControlPreCanceledEmptyReapplyAlwaysReturnsCanceled(t *testing.T) {
	control := newTestOverlayControl(t, newOverlayManagerStub())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for range 100 {
		if err := control.ReapplyUsageOverlays(ctx); err != context.Canceled {
			t.Fatalf("empty ReapplyUsageOverlays() error = %v", err)
		}
	}
}

type overlayContextTestKey struct{}
