package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cursor/internal/appdata"
)

const (
	UsageAgentInstallArgument   = "--usage-agent-install"
	UsageAgentUninstallArgument = "--usage-agent-uninstall"
	cleanupRollbackTimeout      = 10 * time.Second
)

// OverlayRestorer removes every CursorHub-owned OTel layer while preserving
// unrelated user configuration. The overlay package is adapted at composition.
type OverlayRestorer interface {
	RestoreUsageOverlays(context.Context) error
}

type overlayReapplier interface{ ReapplyUsageOverlays(context.Context) error }

// OverlayRestoreFunc adapts the application's shared overlay manager.
type OverlayRestoreFunc func(context.Context) error

func (restore OverlayRestoreFunc) RestoreUsageOverlays(ctx context.Context) error {
	return restore(ctx)
}

// Cleanup owns delivery-time agent cleanup. It never removes usage facts.
type Cleanup struct {
	installer            *Installer
	intent               *IntentStore
	overlay              OverlayRestorer
	paths                IPCPaths
	registeredExecutable func() (string, error)
	stat                 func(string) (os.FileInfo, error)
}

func NewCleanup(restorer OverlayRestorer) (*Cleanup, error) {
	if restorer == nil {
		return nil, fmt.Errorf("usage overlay restorer is required")
	}
	paths, err := DefaultIPCPaths()
	if err != nil {
		return nil, err
	}
	return &Cleanup{
		installer: NewInstaller(), intent: NewIntentStore(), overlay: restorer, paths: paths,
		registeredExecutable: registeredUsageExecutable, stat: os.Lstat,
	}, nil
}

// Install performs a local registration; it does not depend on agent IPC.
func (cleanup *Cleanup) Install(ctx context.Context) error {
	return cleanup.SetEnabled(ctx, true)
}

func InstallUsageAgent(ctx context.Context) error {
	return installUsageAgent(ctx, NewIntentStore(), NewInstaller())
}

func installUsageAgent(ctx context.Context, intent *IntentStore, installer *Installer) error {
	if intent == nil || installer == nil {
		return fmt.Errorf("usage agent installer is not configured")
	}
	return intent.withControlLock(ctx, func() error {
		if err := intent.writeLocked(true); err != nil {
			return err
		}
		return installer.Install(ctx)
	})
}

func (cleanup *Cleanup) SetEnabled(ctx context.Context, enabled bool) error {
	return cleanup.withControl(ctx, func() error {
		if err := cleanup.intent.writeLocked(enabled); err != nil {
			return fmt.Errorf("persist usage agent intent: %w", err)
		}
		return cleanup.reconcileLocked(ctx, enabled)
	})
}

// Uninstall stops and unregisters the agent, restores overlays, then removes
// transient ownership files. SQLite, CAS, raw evidence, and spools are kept.
func (cleanup *Cleanup) Uninstall(ctx context.Context) error {
	return cleanup.SetEnabled(ctx, false)
}

// Reconcile converges registration and overlays to the durable desired state.
func (cleanup *Cleanup) Reconcile(ctx context.Context) error {
	return cleanup.withControl(ctx, func() error {
		desired, err := cleanup.intent.desiredLocked()
		if err != nil {
			return err
		}
		return cleanup.reconcileLocked(ctx, desired)
	})
}

func (cleanup *Cleanup) reconcileLocked(ctx context.Context, desired bool) error {
	if !desired {
		return cleanup.uninstallLocked(ctx)
	}
	if err := cleanup.installer.Install(ctx); err != nil {
		return err
	}
	if err := cleanup.restartStaleAgent(ctx); err != nil {
		return err
	}
	return cleanup.reapplyOverlay(ctx)
}

// restartStaleAgent relaunches the registered agent when the installed binary
// changed. Install() takes a fast path whenever the registration still matches,
// so an in-place app replacement would otherwise leave launchd running the old
// process — and the old RPC behaviour — until the user logs out.
func (cleanup *Cleanup) restartStaleAgent(ctx context.Context) error {
	executable, err := cleanup.installer.executable()
	if err != nil {
		return err
	}
	receipt, statErr := currentExecutableReceipt(executable)
	if statErr != nil {
		// 读不到自身可执行文件时无法判断是否过期；registration 本身已经收敛，
		// 这里降级为不重启，而不是让整个 reconcile 失败。
		return nil
	}
	if !executableChanged(receipt) {
		return nil
	}
	if err := cleanup.installer.Restart(ctx); err != nil {
		return err
	}
	return storeExecutableReceipt(receipt)
}

func (cleanup *Cleanup) uninstallLocked(ctx context.Context) error {
	installed, err := cleanup.installer.IsInstalled(ctx)
	if err != nil {
		return fmt.Errorf("inspect usage agent registration: %w", err)
	}
	return cleanup.uninstallKnownLocked(ctx, installed)
}

func (cleanup *Cleanup) uninstallKnownLocked(ctx context.Context, installed bool) error {
	if err := cleanup.installer.Uninstall(ctx); err != nil {
		return fmt.Errorf("stop and unregister usage agent: %w", err)
	}
	if err := cleanup.overlay.RestoreUsageOverlays(ctx); err != nil {
		return cleanup.rollbackRegistration(ctx, installed, fmt.Errorf("restore usage overlays: %w", err))
	}
	if err := cleanup.removeRuntimeFiles(); err != nil {
		return cleanup.rollbackRegistration(ctx, installed, err)
	}
	return nil
}

func (cleanup *Cleanup) PrepareUpdate(ctx context.Context) (bool, error) {
	var desired bool
	err := cleanup.withControl(ctx, func() error {
		var err error
		desired, err = cleanup.intent.desiredLocked()
		if err != nil {
			return err
		}
		return cleanup.uninstallLocked(ctx)
	})
	return desired, err
}

func (cleanup *Cleanup) RollbackUpdate(ctx context.Context) error {
	rollbackCtx, cancel := cleanupRollbackContext(ctx)
	defer cancel()
	return cleanup.withControl(rollbackCtx, func() error {
		desired, err := cleanup.intent.desiredLocked()
		if err != nil || !desired {
			return err
		}
		return cleanup.reconcileLocked(rollbackCtx, true)
	})
}

// CleanupOrphan removes a registration whose recorded executable disappeared.
func (cleanup *Cleanup) CleanupOrphan(ctx context.Context) (bool, error) {
	var removed bool
	err := cleanup.withControl(ctx, func() error {
		var err error
		removed, err = cleanup.cleanupOrphanLocked(ctx)
		return err
	})
	return removed, err
}

func (cleanup *Cleanup) cleanupOrphanLocked(ctx context.Context) (bool, error) {
	installed, err := cleanup.installer.IsInstalled(ctx)
	if err != nil || !installed {
		return false, err
	}
	executable, err := cleanup.registeredExecutable()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, fmt.Errorf("inspect usage registration: %w", err)
	}
	if err == nil {
		info, statErr := cleanup.stat(executable)
		if statErr == nil && info.Mode().IsRegular() {
			return false, nil
		}
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return false, fmt.Errorf("inspect registered usage executable: %w", statErr)
		}
	}
	err = cleanup.uninstallKnownLocked(ctx, true)
	return err == nil, err
}

func (cleanup *Cleanup) validate() error {
	if cleanup == nil || cleanup.installer == nil || cleanup.intent == nil || cleanup.overlay == nil {
		return fmt.Errorf("usage cleanup is not configured")
	}
	if cleanup.registeredExecutable == nil || cleanup.stat == nil {
		return fmt.Errorf("usage orphan inspection is not configured")
	}
	return nil
}

func (cleanup *Cleanup) withControl(ctx context.Context, operation func() error) error {
	if err := cleanup.validate(); err != nil {
		return err
	}
	if ctx == nil || operation == nil {
		return fmt.Errorf("usage cleanup transaction is not configured")
	}
	return cleanup.intent.withControlLock(ctx, operation)
}

func (cleanup *Cleanup) rollbackRegistration(ctx context.Context, installed bool, primary error) error {
	if !installed {
		return primary
	}
	rollbackCtx, cancel := cleanupRollbackContext(ctx)
	defer cancel()
	rollbackErr := cleanup.installer.Install(rollbackCtx)
	if rollbackErr != nil {
		rollbackErr = fmt.Errorf("restore usage agent registration: %w", rollbackErr)
		return errors.Join(primary, rollbackErr)
	}
	reapplyErr := cleanup.reapplyOverlay(rollbackCtx)
	if reapplyErr != nil {
		reapplyErr = fmt.Errorf("reapply usage overlays: %w", reapplyErr)
	}
	return errors.Join(primary, reapplyErr)
}

func (cleanup *Cleanup) reapplyOverlay(ctx context.Context) error {
	reapplier, ok := cleanup.overlay.(overlayReapplier)
	if !ok {
		return nil
	}
	return reapplier.ReapplyUsageOverlays(ctx)
}

func cleanupRollbackContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), cleanupRollbackTimeout)
}

func (cleanup *Cleanup) removeRuntimeFiles() error {
	var failures []error
	for _, path := range cleanup.runtimePaths() {
		if err := removeUsageRuntimePath(path); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (cleanup *Cleanup) runtimePaths() []string {
	paths := []string{
		cleanup.paths.Token, cleanup.paths.Leader, appdata.UsageOverlayPath(),
		appdata.UsageWindowsTaskXMLPath(),
	}
	if usagePath(cleanup.paths.Endpoint) {
		paths = append(paths, cleanup.paths.Endpoint)
	}
	for _, tool := range []string{"claude-code", "claude", "codex"} {
		state, stateErr := appdata.UsageOverlayStatePath(tool)
		lock, lockErr := appdata.UsageOverlayLockPath(tool)
		if stateErr == nil && lockErr == nil {
			paths = append(paths, state, state+".journal", lock)
		}
	}
	return paths
}

func usagePath(path string) bool {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), path)
	return err == nil && safeUsageRelative(relative)
}

func safeUsageRelative(path string) bool {
	return path != "" && path != "." && path != ".." && !filepath.IsAbs(path) &&
		!strings.HasPrefix(path, ".."+string(filepath.Separator))
}
