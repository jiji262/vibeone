package runtime

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"cursor/internal/usage/overlay"
)

func TestOverlayControlApplyCompensatesClaudeWhenCodexFails(t *testing.T) {
	drift := &overlay.DriftError{Source: overlay.Codex, Fields: []string{"otel.exporter"}}
	manager := newOverlayManagerStub()
	manager.fail["enable:codex"] = drift
	control := newTestOverlayControl(t, manager)

	err := control.ApplyOTel(context.Background())
	if !errors.Is(err, drift) {
		t.Fatalf("ApplyOTel() error = %v, want drift", err)
	}
	assertOverlayStates(t, manager, false, false)
	assertOverlayCalls(t, manager,
		"is-enabled:claude", "is-enabled:codex",
		"enable:claude", "enable:codex", "disable:claude")
}

func TestOverlayControlApplyKeepsPreexistingClaudeOnFailure(t *testing.T) {
	manager := newOverlayManagerStub()
	manager.enabled[overlay.Claude] = true
	manager.fail["enable:codex"] = errors.New("codex failed")
	control := newTestOverlayControl(t, manager)

	if err := control.ApplyOTel(context.Background()); err == nil {
		t.Fatal("ApplyOTel() succeeded")
	}
	assertOverlayStates(t, manager, true, false)
	assertOverlayCalls(t, manager,
		"is-enabled:claude", "is-enabled:codex", "enable:claude", "enable:codex")
}

func TestOverlayControlRestoreCompensatesClaudeWithoutHidingDrift(t *testing.T) {
	drift := &overlay.DriftError{Source: overlay.Codex, Fields: []string{"otel.log_user_prompt"}}
	manager := newOverlayManagerStub()
	manager.enabled[overlay.Claude], manager.enabled[overlay.Codex] = true, true
	manager.fail["disable:codex"] = drift
	control := newTestOverlayControl(t, manager)

	err := control.RestoreOTel(context.Background())
	var driftError *overlay.DriftError
	if !errors.As(err, &driftError) || driftError != drift {
		t.Fatalf("RestoreOTel() error = %v, want original drift", err)
	}
	assertOverlayStates(t, manager, true, true)
	assertOverlayCalls(t, manager,
		"is-enabled:claude", "is-enabled:codex",
		"disable:claude", "disable:codex", "enable:claude")
}

func TestOverlayControlLifecycleReappliesOnlyPreviouslyActiveSources(t *testing.T) {
	manager := newOverlayManagerStub()
	manager.enabled[overlay.Claude] = true
	control := newTestOverlayControl(t, manager)

	if err := control.RestoreUsageOverlays(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertOverlayStates(t, manager, false, false)
	manager.calls = nil
	if err := control.ReapplyUsageOverlays(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertOverlayStates(t, manager, true, false)
	assertOverlayCalls(t, manager, "is-enabled:claude", "enable:claude")

	manager.calls = nil
	if err := control.ReapplyUsageOverlays(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertOverlayCalls(t, manager)
}

func TestOverlayControlReapplyRetainsPendingSourcesAfterFailure(t *testing.T) {
	manager := newOverlayManagerStub()
	manager.enabled[overlay.Claude], manager.enabled[overlay.Codex] = true, true
	control := newTestOverlayControl(t, manager)
	if err := control.RestoreUsageOverlays(context.Background()); err != nil {
		t.Fatal(err)
	}

	manager.fail["enable:codex"] = errors.New("temporary")
	if err := control.ReapplyUsageOverlays(context.Background()); err == nil {
		t.Fatal("ReapplyUsageOverlays() succeeded")
	}
	assertOverlayStates(t, manager, false, false)
	delete(manager.fail, "enable:codex")
	if err := control.ReapplyUsageOverlays(context.Background()); err != nil {
		t.Fatal(err)
	}
	assertOverlayStates(t, manager, true, true)
}

func TestOverlayControlRejectsCanceledOperationBeforeMutation(t *testing.T) {
	manager := newOverlayManagerStub()
	control := newTestOverlayControl(t, manager)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := control.ApplyOTel(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyOTel() error = %v, want context.Canceled", err)
	}
	assertOverlayCalls(t, manager)
}

func TestOverlayControlPassesCallerDeadlineToManager(t *testing.T) {
	manager := newOverlayManagerStub()
	manager.contextHook["is-enabled:claude"] = func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	control := newTestOverlayControl(t, manager)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()

	started := time.Now()
	err := control.ApplyOTel(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ApplyOTel() error = %v", err)
	}
	if elapsed := time.Since(started); elapsed >= 150*time.Millisecond {
		t.Fatalf("caller deadline was not propagated: %s", elapsed)
	}
	assertSameContext(t, manager, "is-enabled:claude", ctx)
}

func TestOverlayControlRollbackUsesFreshTwoSecondContext(t *testing.T) {
	manager := newOverlayManagerStub()
	caller, cancel := context.WithCancel(context.Background())
	var rollbackErr error
	var rollbackDeadline time.Time
	var rollbackBounded bool
	manager.contextHook["enable:claude"] = func(context.Context) error {
		cancel()
		return nil
	}
	manager.contextHook["disable:claude"] = func(ctx context.Context) error {
		rollbackErr = ctx.Err()
		rollbackDeadline, rollbackBounded = ctx.Deadline()
		return nil
	}
	control := newTestOverlayControl(t, manager)

	err := control.ApplyOTel(caller)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ApplyOTel() error = %v", err)
	}
	if rollbackErr != nil {
		t.Fatalf("rollback inherited caller cancellation: %v", rollbackErr)
	}
	remaining := time.Until(rollbackDeadline)
	if !rollbackBounded || remaining < 1500*time.Millisecond || remaining > overlayControlRollbackTimeout {
		t.Fatalf("rollback deadline remaining = %s, bounded=%v", remaining, rollbackBounded)
	}
	if overlayControlRollbackTimeout != 2*time.Second {
		t.Fatalf("rollback timeout = %s", overlayControlRollbackTimeout)
	}
	assertOverlayStates(t, manager, false, false)
}

func TestNewOverlayControlRejectsNilManager(t *testing.T) {
	if _, err := NewOverlayControl(nil); err == nil {
		t.Fatal("NewOverlayControl(nil) succeeded")
	}
}

func newTestOverlayControl(t *testing.T, manager overlayManagerOperations) *OverlayControl {
	t.Helper()
	control, err := newOverlayControl(manager, nil)
	if err != nil {
		t.Fatal(err)
	}
	return control
}

type overlayManagerStub struct {
	enabled     map[overlay.Source]bool
	fail        map[string]error
	calls       []string
	contexts    map[string][]context.Context
	contextHook map[string]func(context.Context) error
}

func newOverlayManagerStub() *overlayManagerStub {
	return &overlayManagerStub{enabled: map[overlay.Source]bool{}, fail: map[string]error{},
		contexts: map[string][]context.Context{}, contextHook: map[string]func(context.Context) error{}}
}

func (manager *overlayManagerStub) EnableContext(ctx context.Context, source overlay.Source) error {
	return manager.mutateContext(ctx, "enable", source, true)
}

func (manager *overlayManagerStub) DisableContext(ctx context.Context, source overlay.Source) error {
	return manager.mutateContext(ctx, "disable", source, false)
}

func (manager *overlayManagerStub) IsEnabledContext(ctx context.Context, source overlay.Source) (bool, error) {
	key := "is-enabled:" + string(source)
	manager.recordContext(key, ctx)
	if err := manager.runContextHook(key, ctx); err != nil {
		return false, err
	}
	return manager.enabled[source], manager.fail[key]
}

func (manager *overlayManagerStub) mutateContext(ctx context.Context, operation string, source overlay.Source, enabled bool) error {
	key := operation + ":" + string(source)
	manager.recordContext(key, ctx)
	if err := manager.runContextHook(key, ctx); err != nil {
		return err
	}
	if err := manager.fail[key]; err != nil {
		return err
	}
	manager.enabled[source] = enabled
	return nil
}

func (manager *overlayManagerStub) recordContext(key string, ctx context.Context) {
	manager.calls = append(manager.calls, key)
	manager.contexts[key] = append(manager.contexts[key], ctx)
}

func (manager *overlayManagerStub) runContextHook(key string, ctx context.Context) error {
	if hook := manager.contextHook[key]; hook != nil {
		return hook(ctx)
	}
	return nil
}

func assertOverlayStates(t *testing.T, manager *overlayManagerStub, claude, codex bool) {
	t.Helper()
	if manager.enabled[overlay.Claude] != claude || manager.enabled[overlay.Codex] != codex {
		t.Fatalf("states = claude:%v codex:%v, want claude:%v codex:%v",
			manager.enabled[overlay.Claude], manager.enabled[overlay.Codex], claude, codex)
	}
}

func assertOverlayCalls(t *testing.T, manager *overlayManagerStub, want ...string) {
	t.Helper()
	if fmt.Sprint(manager.calls) != fmt.Sprint(want) {
		t.Fatalf("calls = %v, want %v", manager.calls, want)
	}
}

func assertSameContext(t *testing.T, manager *overlayManagerStub, key string, want context.Context) {
	t.Helper()
	if got := onlyContext(t, manager, key); got != want {
		t.Fatalf("%s context was not caller context", key)
	}
}

func onlyContext(t *testing.T, manager *overlayManagerStub, key string) context.Context {
	t.Helper()
	values := manager.contexts[key]
	if len(values) != 1 {
		t.Fatalf("%s contexts = %d, want 1", key, len(values))
	}
	return values[0]
}
