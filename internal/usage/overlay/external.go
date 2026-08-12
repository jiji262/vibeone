package overlay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
)

type externalState struct {
	config   fileSnapshot
	manifest fileSnapshot
	state    *manifest
}

// ComposeExternal exposes the unowned base to a Relay transaction, then reapplies OTel.
func (m *Manager) ComposeExternal(source Source, operation, rollback func() error) error {
	if operation == nil || rollback == nil {
		return fmt.Errorf("external overlay transaction callbacks are required")
	}
	return m.withLock(source, func() error {
		if err := m.reconcile(source); err != nil {
			return err
		}
		before, err := m.captureExternalState(source)
		if err != nil {
			return err
		}
		if before.state != nil && before.state.Active {
			return m.composeActiveExternal(source, before, operation, rollback)
		}
		if err := runExternalOperation("callback", operation); err != nil {
			return m.rollbackExternal(source, before, rollback, err)
		}
		return nil
	})
}

func (m *Manager) captureExternalState(source Source) (externalState, error) {
	return m.captureExternalStateContext(context.Background(), source)
}

func (m *Manager) captureExternalStateContext(ctx context.Context, source Source) (externalState, error) {
	config, err := m.snapshotManagedPath(ctx, m.configPath(source))
	if err != nil {
		return externalState{}, err
	}
	manifestSnapshot, err := m.snapshotManagedPath(ctx, m.manifestPath(source))
	if err != nil {
		return externalState{}, err
	}
	state, err := decodeManifestSnapshot(source, manifestSnapshot)
	if err == nil && (state == nil || !state.Active) {
		err = requireOverlaySize("config", config.Data, overlayConfigReadLimit)
	}
	return externalState{config: config, manifest: manifestSnapshot, state: state}, err
}

func (m *Manager) composeActiveExternal(source Source, before externalState, operation, rollback func() error) error {
	if err := m.validate(source, before.config.Data); err != nil {
		return err
	}
	if err := m.ensureNoOwnedDrift(source, before.config.Data, before.state, false); err != nil {
		return err
	}
	base, baseExists, conflicts, err := m.disableTarget(source, before.config.Data, before.state)
	if err != nil {
		return err
	}
	if len(conflicts) != 0 {
		return &DriftError{Source: source, Fields: conflicts}
	}
	baseTarget := fileSnapshot{Exists: baseExists, Data: bytes.Clone(base)}
	suspended := *before.state
	suspended.Suspended = true
	suspendedBytes, err := encodeManifest(&suspended)
	if err != nil {
		return err
	}
	suspendedTarget := fileSnapshot{Exists: true, Data: suspendedBytes}
	beforeFiles := stateFiles{config: before.config, manifest: before.manifest}
	afterFiles := stateFiles{config: baseTarget, manifest: suspendedTarget}
	if err := m.commitStateExpected(source, beforeFiles, afterFiles); err != nil {
		return err
	}
	if err := runExternalOperation("callback", operation); err != nil {
		return m.rollbackExternal(source, before, rollback, err, baseTarget)
	}
	if err := m.finishActiveExternal(source); err != nil {
		var drift *journalDriftError
		if errors.As(err, &drift) {
			return err
		}
		return m.rollbackExternal(source, before, rollback, err, baseTarget)
	}
	return nil
}

func (m *Manager) finishActiveExternal(source Source) error {
	base, err := m.snapshot(m.configPath(source))
	if err != nil {
		return err
	}
	manifestBefore, err := m.snapshot(m.manifestPath(source))
	if err != nil {
		return err
	}
	if err := m.validate(source, base.Data); err != nil {
		return err
	}
	if err := requireOverlaySize("config", base.Data, overlayConfigReadLimit); err != nil {
		return err
	}
	overlaid, owned, err := m.apply(source, base.Data)
	if err != nil {
		return err
	}
	state := newManifest(source, base, owned)
	state.OriginalOwnedFingerprint, err = ownedFingerprints(source, base.Data)
	if err != nil {
		return err
	}
	state.OverlayFingerprint = fingerprint(overlaid)
	beforeFiles := stateFiles{config: base, manifest: manifestBefore}
	return m.writeStateExpected(source, beforeFiles, stateWrite{config: overlaid, state: state})
}

func (m *Manager) rollbackExternal(source Source, before externalState, rollback func() error, primary error, allowed ...fileSnapshot) error {
	failedConfig, configErr := m.snapshot(m.configPath(source))
	failedManifest, manifestErr := m.snapshot(m.manifestPath(source))
	callbackErr := runExternalOperation("rollback", rollback)
	var restoreErr error
	if configErr == nil && manifestErr == nil {
		liveConfig, liveConfigErr := m.snapshot(m.configPath(source))
		liveManifest, liveManifestErr := m.snapshot(m.manifestPath(source))
		configErr = errors.Join(configErr, liveConfigErr)
		manifestErr = errors.Join(manifestErr, liveManifestErr)
		if liveConfigErr == nil && liveManifestErr == nil {
			expectedConfig := rollbackExpected(liveConfig, failedConfig, before.config, allowed)
			expectedManifest := rollbackExpected(liveManifest, failedManifest, before.manifest, nil)
			configTarget, manifestTarget := withoutVersion(before.config), withoutVersion(before.manifest)
			beforeFiles := stateFiles{config: expectedConfig, manifest: expectedManifest}
			afterFiles := stateFiles{config: configTarget, manifest: manifestTarget}
			restoreErr = m.commitStateExpected(source, beforeFiles, afterFiles)
		}
	}
	return errors.Join(primary, configErr, manifestErr, callbackErr, restoreErr)
}

func rollbackExpected(live, failed, target fileSnapshot, allowed []fileSnapshot) fileSnapshot {
	if equalSnapshot(live, target) {
		return live
	}
	for _, candidate := range allowed {
		if equalSnapshot(live, candidate) {
			return live
		}
	}
	return failed
}

func withoutVersion(snapshot fileSnapshot) fileSnapshot {
	snapshot.version = snapshotVersion{}
	return snapshot
}

func (m *Manager) resumeSuspended(source Source) error {
	return m.resumeSuspendedContext(context.Background(), source)
}

func (m *Manager) resumeSuspendedContext(ctx context.Context, source Source) error {
	state, err := m.loadManifestContext(ctx, source)
	if err != nil || state == nil || !state.Active || !state.Suspended {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.finishActiveExternal(source)
}

func runExternalOperation(label string, operation func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("relay %s panic", label)
		}
	}()
	return operation()
}
