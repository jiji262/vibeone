package overlay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

func (m *Manager) Enable(source Source) error {
	return m.EnableContext(context.Background(), source)
}

func (m *Manager) EnableContext(ctx context.Context, source Source) error {
	return m.withLockContext(ctx, source, func() error {
		if err := m.reconcileContext(ctx, source); err != nil {
			return err
		}
		if source == Claude {
			if relative, inside := usageRelative(m.options.RawBodyRoot); inside {
				if err := appdata.EnsureUsageSubdir(relative); err != nil {
					return fmt.Errorf("prepare Claude raw body root: %w", err)
				}
			}
		}
		before, err := m.captureExternalStateContext(ctx, source)
		if err != nil {
			return err
		}
		current, existing := before.config.Data, before.state
		if existing != nil && existing.Active {
			if err := m.ensureNoOwnedDrift(source, current, existing, false); err != nil {
				return m.downgradeLegacyCodexPrompt(ctx, before, err)
			}
		}
		overlaid, owned, err := m.apply(source, current)
		if err != nil {
			return err
		}
		state := existing
		// 文件恰好是上次的 overlay 输出(如旧版本写入)时刷新指纹,Disable 才能继续走逐字节快路径;
		// 不等时说明有用户改动,保留旧指纹让 Disable 走合并恢复。
		if state != nil && state.Active && fingerprint(current) == state.OverlayFingerprint {
			state.OverlayFingerprint = fingerprint(overlaid)
		}
		if state == nil || !state.Active {
			state = newManifest(source, before.config, owned)
			state.OriginalOwnedFingerprint, err = ownedFingerprints(source, current)
			if err != nil {
				return err
			}
			state.OverlayFingerprint = fingerprint(overlaid)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		return m.writeStateExpected(source, stateFiles{config: before.config, manifest: before.manifest},
			stateWrite{config: overlaid, state: state})
	})
}

func (m *Manager) Disable(source Source) error {
	return m.DisableContext(context.Background(), source)
}

func (m *Manager) DisableContext(ctx context.Context, source Source) error {
	return m.withLockContext(ctx, source, func() error {
		if err := m.reconcileContext(ctx, source); err != nil {
			return err
		}
		before, err := m.captureExternalStateContext(ctx, source)
		if err != nil || before.state == nil {
			return err
		}
		state, current := before.state, before.config.Data
		if err := m.validate(source, current); err != nil {
			return err
		}
		if !state.Active {
			return nil
		}
		target, targetExists, conflicts, err := m.disableTarget(source, current, state)
		if err != nil {
			return err
		}
		manifestTarget := fileSnapshot{}
		if len(conflicts) == 0 {
			manifestTarget.Exists = false
		} else {
			encoded, encodeErr := encodeManifest(newConflictManifest(source, conflicts))
			if encodeErr != nil {
				return encodeErr
			}
			manifestTarget = fileSnapshot{Exists: true, Data: encoded}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		beforeFiles := stateFiles{config: before.config, manifest: before.manifest}
		afterFiles := stateFiles{config: fileSnapshot{Exists: targetExists, Data: target}, manifest: manifestTarget}
		return m.commitStateExpected(source, beforeFiles, afterFiles)
	})
}

// Compose serializes a Relay mutation with the OTel overlay and reapplies OTel.
func (m *Manager) Compose(source Source, mutation Mutation) error {
	if mutation == nil {
		return fmt.Errorf("overlay mutation is nil")
	}
	return m.withLock(source, func() error {
		if err := m.reconcile(source); err != nil {
			return err
		}
		before, err := m.captureExternalState(source)
		if err != nil {
			return err
		}
		current := before.config.Data
		if err := m.validate(source, current); err != nil {
			return err
		}
		mutated, err := mutation(bytes.Clone(current))
		if err != nil {
			return err
		}
		if err := m.validate(source, mutated); err != nil {
			return err
		}
		state := before.state
		if state == nil || !state.Active {
			beforeFiles := stateFiles{config: before.config, manifest: before.manifest}
			afterFiles := stateFiles{config: fileSnapshot{Exists: true, Data: mutated}, manifest: before.manifest}
			return m.commitStateExpected(source, beforeFiles, afterFiles)
		}
		if err := m.ensureNoOwnedDrift(source, current, state, false); err != nil {
			return err
		}
		if err := m.ensureNoOwnedDrift(source, mutated, state, true); err != nil {
			return err
		}
		composed, _, err := m.apply(source, mutated)
		if err != nil {
			return err
		}
		return m.writeStateExpected(source, stateFiles{config: before.config, manifest: before.manifest},
			stateWrite{config: composed, state: state})
	})
}

func (m *Manager) IsEnabled(source Source) (bool, error) {
	return m.IsEnabledContext(context.Background(), source)
}

func (m *Manager) IsEnabledContext(ctx context.Context, source Source) (bool, error) {
	var enabled bool
	err := m.withLockContext(ctx, source, func() error {
		if err := m.reconcileContext(ctx, source); err != nil {
			return err
		}
		state, err := m.loadManifestContext(ctx, source)
		enabled = state != nil && state.Active
		return err
	})
	return enabled, err
}

func (m *Manager) withLock(source Source, operation func() error) (err error) {
	return m.withLockContext(context.Background(), source, operation)
}

func (m *Manager) withLockContext(ctx context.Context, source Source, operation func() error) (err error) {
	path := m.lockPath(source)
	lock, err := acquireManagerLockContext(ctx, path)
	if err != nil {
		return err
	}
	defer func() {
		if recover() != nil {
			err = errors.Join(err, errors.New("overlay operation panic"))
		}
		err = errors.Join(err, lock.Release())
	}()
	return operation()
}

func acquireManagerLock(path string) (*filelock.Lock, error) {
	return acquireManagerLockContext(context.Background(), path)
}

func acquireManagerLockContext(ctx context.Context, path string) (*filelock.Lock, error) {
	if ctx == nil {
		return nil, fmt.Errorf("overlay context is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	relative, inside := usageRelative(path)
	if !inside {
		return filelock.AcquireContext(ctx, path)
	}
	if err := appdata.EnsureUsageSubdir(filepath.Dir(relative)); err != nil {
		return nil, fmt.Errorf("prepare overlay lock directory: %w", err)
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDWR|os.O_CREATE, appdata.UsageFileMode())
	if err != nil {
		return nil, fmt.Errorf("open secure overlay lock: %w", err)
	}
	lock, acquireErr := filelock.AcquireFileContext(ctx, file)
	closeErr := file.Close()
	if acquireErr != nil {
		return nil, errors.Join(acquireErr, closeErr)
	}
	if closeErr != nil {
		_ = lock.Release()
		return nil, closeErr
	}
	return lock, nil
}
