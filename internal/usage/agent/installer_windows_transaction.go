//go:build windows

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"cursor/internal/appdata"
)

type windowsTaskCandidate struct {
	path, relative string
}

type windowsInstallState struct {
	spec      InstallSpec
	userID    string
	actual    []byte
	local     windowsRegistrationSnapshot
	desired   []byte
	installed bool
}

type windowsRepairPlan struct {
	desired   []byte
	rollback  windowsRegistrationSnapshot
	installed bool
}

func (i *windowsInstaller) applyInstall(ctx context.Context, state windowsInstallState) error {
	matches := state.installed && windowsTaskMatches(state.actual, state.spec, state.userID)
	if state.local.existed && bytes.Equal(state.local.data, state.desired) && matches {
		return nil
	}
	if matches {
		return i.adopt(ctx, state.desired)
	}
	rollback, err := windowsRollbackSnapshot(state.actual, state.local, state.installed)
	if err != nil {
		return err
	}
	return i.repair(ctx, windowsRepairPlan{state.desired, rollback, state.installed})
}

func (i *windowsInstaller) repair(ctx context.Context, plan windowsRepairPlan) error {
	candidate, err := stageWindowsTask(plan.desired)
	if err != nil {
		return err
	}
	defer candidate.remove()
	if plan.installed {
		if err := i.stop(ctx); err != nil {
			return errors.Join(err, i.rollbackDetached(ctx, plan))
		}
	}
	if err := i.create(ctx, candidate.path); err != nil {
		return errors.Join(err, i.rollbackDetached(ctx, plan))
	}
	if err := i.run(ctx, []string{"/Run", "/TN", WindowsTaskName}); err != nil {
		failure := fmt.Errorf("start usage agent task: %w", err)
		return errors.Join(failure, i.rollbackDetached(ctx, plan))
	}
	if err := writeWindowsOwnerFile(appdata.UsageWindowsTaskXMLPath(), plan.desired); err != nil {
		return errors.Join(err, i.rollbackDetached(ctx, plan))
	}
	return nil
}

func (i *windowsInstaller) rollbackDetached(ctx context.Context, plan windowsRepairPlan) error {
	rollbackCtx, cancel := installerRollbackContext(ctx)
	defer cancel()
	return i.rollback(rollbackCtx, plan.rollback, plan.installed)
}

func (i *windowsInstaller) adopt(ctx context.Context, payload []byte) error {
	if err := i.run(ctx, []string{"/Run", "/TN", WindowsTaskName}); err != nil {
		return fmt.Errorf("start recovered usage agent task: %w", err)
	}
	return writeWindowsOwnerFile(appdata.UsageWindowsTaskXMLPath(), payload)
}

func stageWindowsTask(payload []byte) (windowsTaskCandidate, error) {
	file, relative, err := appdata.SecureCreateTemp(".", "usage-agent-task")
	if err != nil {
		return windowsTaskCandidate{}, err
	}
	candidate := windowsTaskCandidate{path: file.Name(), relative: relative}
	if err := writeWindowsTemp(file, payload); err != nil {
		_ = appdata.SecureRemove(relative)
		return windowsTaskCandidate{}, err
	}
	return candidate, nil
}

func (candidate windowsTaskCandidate) remove() {
	_ = appdata.SecureRemove(candidate.relative)
}
