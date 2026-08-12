package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage/overlay"
)

const overlayControlRollbackTimeout = 2 * time.Second

var overlaySources = []overlay.Source{overlay.Claude, overlay.Codex}

type overlayManagerOperations interface {
	EnableContext(context.Context, overlay.Source) error
	DisableContext(context.Context, overlay.Source) error
	IsEnabledContext(context.Context, overlay.Source) (bool, error)
}

type overlayTarget struct {
	source  overlay.Source
	enabled bool
}

type overlayRollback struct {
	changed []overlayTarget
	initial map[overlay.Source]bool
}

// OverlayControl adapts one shared overlay manager to runtime and agent
// lifecycle boundaries. Cross-tool changes are serialized and compensated.
type OverlayControl struct {
	manager      *overlay.Manager
	operations   overlayManagerOperations
	gate         chan struct{}
	pending      map[overlay.Source]bool
	sourceTokens map[overlay.Source]string
}

func NewOverlayControl(manager *overlay.Manager) (*OverlayControl, error) {
	if manager == nil {
		return nil, errors.New("usage overlay manager is required")
	}
	return newOverlayControl(manager, manager)
}

func newOverlayControl(operations overlayManagerOperations, manager *overlay.Manager) (*OverlayControl, error) {
	if operations == nil {
		return nil, errors.New("usage overlay manager is required")
	}
	control := &OverlayControl{
		manager: manager, operations: operations,
		gate: make(chan struct{}, 1), pending: map[overlay.Source]bool{},
	}
	control.gate <- struct{}{}
	return control, nil
}

// Manager returns the single manager shared with Relay configuration adapters.
func (control *OverlayControl) Manager() *overlay.Manager { return control.manager }

// SourceTokens returns detached receiver credentials for the same OTel layer.
func (control *OverlayControl) SourceTokens() map[overlay.Source]string {
	if control == nil || control.sourceTokens == nil {
		return nil
	}
	return map[overlay.Source]string{
		overlay.Claude: control.sourceTokens[overlay.Claude],
		overlay.Codex:  control.sourceTokens[overlay.Codex],
	}
}

func (control *OverlayControl) ApplyOTel(ctx context.Context) error {
	return control.withGate(ctx, func() error {
		_, err := control.setTargets(ctx, targetsForAll(true))
		if err == nil {
			clear(control.pending)
		}
		return err
	})
}

func (control *OverlayControl) RestoreOTel(ctx context.Context) error {
	return control.withGate(ctx, func() error {
		_, err := control.setTargets(ctx, targetsForAll(false))
		return err
	})
}

func (control *OverlayControl) RestoreUsageOverlays(ctx context.Context) error {
	return control.withGate(ctx, func() error {
		initial, err := control.setTargets(ctx, targetsForAll(false))
		if err != nil {
			return err
		}
		for source, enabled := range initial {
			if enabled {
				control.pending[source] = true
			}
		}
		return nil
	})
}

func (control *OverlayControl) ReapplyUsageOverlays(ctx context.Context) error {
	return control.withGate(ctx, func() error {
		targets := pendingTargets(control.pending)
		if len(targets) == 0 {
			return nil
		}
		if _, err := control.setTargets(ctx, targets); err != nil {
			return err
		}
		for _, target := range targets {
			delete(control.pending, target.source)
		}
		return nil
	})
}

func (control *OverlayControl) withGate(ctx context.Context, operation func() error) error {
	if ctx == nil {
		return errors.New("usage overlay context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-control.gate:
		defer func() { control.gate <- struct{}{} }()
		if err := ctx.Err(); err != nil {
			return err
		}
		return operation()
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (control *OverlayControl) setTargets(ctx context.Context, targets []overlayTarget) (map[overlay.Source]bool, error) {
	initial, err := control.snapshot(ctx, targets)
	if err != nil {
		return nil, err
	}
	rollback := overlayRollback{initial: initial, changed: make([]overlayTarget, 0, len(targets))}
	for _, target := range targets {
		if err := ctx.Err(); err != nil {
			return nil, control.rollback(ctx, rollback, err)
		}
		if err := control.set(ctx, target); err != nil {
			return nil, control.rollback(ctx, rollback,
				fmt.Errorf("set %s usage overlay: %w", target.source, err))
		}
		if initial[target.source] != target.enabled {
			rollback.changed = append(rollback.changed, target)
		}
	}
	return initial, nil
}

func (control *OverlayControl) snapshot(ctx context.Context, targets []overlayTarget) (map[overlay.Source]bool, error) {
	initial := make(map[overlay.Source]bool, len(targets))
	for _, target := range targets {
		if _, seen := initial[target.source]; seen {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		enabled, err := control.operations.IsEnabledContext(ctx, target.source)
		if err != nil {
			return nil, fmt.Errorf("inspect %s usage overlay: %w", target.source, err)
		}
		initial[target.source] = enabled
	}
	return initial, nil
}

func (control *OverlayControl) rollback(parent context.Context, rollback overlayRollback, primary error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), overlayControlRollbackTimeout)
	defer cancel()
	failures := []error{primary}
	for index := len(rollback.changed) - 1; index >= 0; index-- {
		source := rollback.changed[index].source
		if err := control.set(ctx, overlayTarget{source: source, enabled: rollback.initial[source]}); err != nil {
			failures = append(failures, fmt.Errorf("restore %s usage overlay: %w", source, err))
		}
	}
	return errors.Join(failures...)
}

func (control *OverlayControl) set(ctx context.Context, target overlayTarget) error {
	if target.enabled {
		return control.operations.EnableContext(ctx, target.source)
	}
	return control.operations.DisableContext(ctx, target.source)
}

func targetsForAll(enabled bool) []overlayTarget {
	targets := make([]overlayTarget, 0, len(overlaySources))
	for _, source := range overlaySources {
		targets = append(targets, overlayTarget{source: source, enabled: enabled})
	}
	return targets
}

func pendingTargets(pending map[overlay.Source]bool) []overlayTarget {
	targets := make([]overlayTarget, 0, len(pending))
	for _, source := range overlaySources {
		if pending[source] {
			targets = append(targets, overlayTarget{source: source, enabled: true})
		}
	}
	return targets
}
