//go:build darwin

package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type darwinCandidate struct {
	directory  *os.File
	name, path string
}

type darwinInstallState struct {
	registration darwinRegistration
	spec         InstallSpec
	actual       []byte
	local        registrationSnapshot
	desired      []byte
	installed    bool
}

type darwinRepairPlan struct {
	registration darwinRegistration
	desired      []byte
	rollback     registrationSnapshot
	installed    bool
}

func (i *darwinInstaller) applyInstall(ctx context.Context, state darwinInstallState) error {
	if state.installed && darwinPrintMatches(state.actual, state.spec) {
		if state.local.ownerOnly && bytes.Equal(state.local.data, state.desired) {
			return nil
		}
		return writeDarwinRegistration(state.registration, state.desired)
	}
	rollback := darwinRollbackSnapshot(state.actual, state.local, state.installed)
	if state.installed && !rollback.existed {
		return fmt.Errorf("registered usage LaunchAgent has no definition to roll back")
	}
	plan := darwinRepairPlan{state.registration, state.desired, rollback, state.installed}
	return i.repair(ctx, plan)
}

func (i *darwinInstaller) repair(ctx context.Context, plan darwinRepairPlan) error {
	candidate, err := stageDarwinRegistration(plan.registration, plan.desired)
	if err != nil {
		return err
	}
	defer candidate.close()
	if plan.installed {
		if err := i.bootout(ctx, plan.registration); err != nil {
			return errors.Join(err, i.rollbackDetached(ctx, plan))
		}
	}
	if err := i.bootstrapPath(ctx, plan.registration, candidate.path); err != nil {
		return errors.Join(err, i.rollbackDetached(ctx, plan))
	}
	if err := i.kickstart(ctx, plan.registration); err != nil {
		return errors.Join(err, i.rollbackDetached(ctx, plan))
	}
	if err := candidate.commit(plan.registration); err != nil {
		return errors.Join(err, i.rollbackDetached(ctx, plan))
	}
	return nil
}

func (i *darwinInstaller) rollbackDetached(ctx context.Context, plan darwinRepairPlan) error {
	rollbackCtx, cancel := installerRollbackContext(ctx)
	defer cancel()
	return i.rollback(rollbackCtx, plan)
}

func stageDarwinRegistration(registration darwinRegistration, payload []byte) (*darwinCandidate, error) {
	directory, err := openLaunchAgentsDirectory(registration.home)
	if err != nil {
		return nil, err
	}
	name, file, err := createDarwinTemp(directory)
	if err != nil {
		directory.Close()
		return nil, err
	}
	if err := writeSyncedOwnerFile(file, payload); err != nil {
		_ = unix.Unlinkat(int(directory.Fd()), name, 0)
		directory.Close()
		return nil, err
	}
	path := filepath.Join(filepath.Dir(registration.path), name)
	return &darwinCandidate{directory: directory, name: name, path: path}, nil
}

func (candidate *darwinCandidate) commit(registration darwinRegistration) error {
	fd := int(candidate.directory.Fd())
	if err := unix.Renameat(fd, candidate.name, fd, registration.name); err != nil {
		return err
	}
	return unix.Fsync(fd)
}

func (candidate *darwinCandidate) close() {
	_ = unix.Unlinkat(int(candidate.directory.Fd()), candidate.name, 0)
	_ = candidate.directory.Close()
}
