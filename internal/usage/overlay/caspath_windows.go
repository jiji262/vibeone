//go:build windows

package overlay

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

type windowsClaimRequest struct {
	parent   windows.Handle
	path     string
	name     string
	expected fileSnapshot
	limit    int64
}

type windowsInstallRequest struct {
	parent    windows.Handle
	path      string
	name      string
	temporary *os.File
	claim     *os.File
	claimName string
	target    fileSnapshot
}

type windowsAbortRequest struct {
	parent     windows.Handle
	path       string
	name       string
	claim      *os.File
	installErr error
}

func replaceSnapshotAtomic(request snapshotReplaceRequest) error {
	parent, name, err := openSafeParent(request.path, true)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(parent)
	temporary, temporaryName, err := stageSnapshotWindows(parent, request.target)
	if err != nil {
		return err
	}
	if temporary != nil {
		defer temporary.Close()
		defer removeChildIfPresent(parent, temporaryName)
	}
	if request.verify != nil {
		if err := request.verify(); err != nil {
			return err
		}
	}
	claim, claimName, err := claimExpectedWindows(windowsClaimRequest{
		parent: parent, path: request.path, name: name, expected: request.expected, limit: request.limit,
	})
	if err != nil {
		return err
	}
	return installSnapshotWindows(windowsInstallRequest{
		parent: parent, path: request.path, name: name, temporary: temporary,
		claim: claim, claimName: claimName, target: request.target,
	})
}

func stageSnapshotWindows(parent windows.Handle, target fileSnapshot) (*os.File, string, error) {
	if !target.Exists {
		return nil, "", nil
	}
	temporary, name, err := createTempAt(parent)
	if err != nil {
		return nil, "", err
	}
	if _, err := temporary.Write(target.Data); err != nil {
		temporary.Close()
		removeChildIfPresent(parent, name)
		return nil, "", err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		removeChildIfPresent(parent, name)
		return nil, "", err
	}
	return temporary, name, nil
}

func claimExpectedWindows(request windowsClaimRequest) (*os.File, string, error) {
	if !request.expected.Exists {
		return nil, "", nil
	}
	handle, err := ntOpenOverlayFile(request.parent, request.name, windows.FILE_OPEN, windows.FILE_GENERIC_READ|windows.DELETE)
	if err != nil {
		return nil, "", errors.Join(journalDrift(request.path), normalizeNTNotExist(err))
	}
	claimName := casClaimName(request.name)
	if err := renameOverlayHandle(handle, request.parent, claimName, false); err != nil {
		windows.CloseHandle(handle)
		return nil, "", errors.Join(journalDrift(request.path), err)
	}
	claim := os.NewFile(uintptr(handle), claimName)
	claimPath := filepath.Join(filepath.Dir(request.path), claimName)
	claimed, err := snapshotPathContext(context.Background(), claimPath, request.limit)
	if err == nil && snapshotMatches(claimed, request.expected) {
		return claim, claimName, nil
	}
	restoreErr := renameOverlayHandle(handle, request.parent, request.name, false)
	if restoreErr != nil {
		err = errors.Join(err, fmt.Errorf("preserve claimed edit at %s: %w", claimPath, restoreErr))
	}
	claim.Close()
	return nil, "", errors.Join(journalDrift(request.path), err)
}

func installSnapshotWindows(request windowsInstallRequest) error {
	if request.target.Exists {
		err := renameOverlayHandle(windows.Handle(request.temporary.Fd()), request.parent, request.name, false)
		if err != nil {
			return abortClaimWindows(windowsAbortRequest{
				parent: request.parent, path: request.path, name: request.name, claim: request.claim, installErr: err,
			})
		}
	} else if existsChildWindows(request.parent, request.name) {
		return errors.Join(journalDrift(request.path), discardClaimWindows(request.claim))
	}
	return discardClaimWindows(request.claim)
}

func abortClaimWindows(request windowsAbortRequest) error {
	if isNTExists(request.installErr) {
		return errors.Join(journalDrift(request.path), discardClaimWindows(request.claim))
	}
	if request.claim == nil {
		return request.installErr
	}
	if err := renameOverlayHandle(windows.Handle(request.claim.Fd()), request.parent, request.name, false); err != nil {
		return errors.Join(request.installErr, fmt.Errorf("preserve previous file in claim: %w", err), request.claim.Close())
	}
	return errors.Join(request.installErr, request.claim.Close())
}

func discardClaimWindows(claim *os.File) error {
	if claim == nil {
		return nil
	}
	err := deleteOverlayHandle(windows.Handle(claim.Fd()))
	return errors.Join(err, claim.Close())
}

func existsChildWindows(parent windows.Handle, name string) bool {
	handle, err := ntOpenOverlayFile(parent, name, windows.FILE_OPEN, windows.FILE_GENERIC_READ)
	if err != nil {
		return !isNTNotExist(err)
	}
	windows.CloseHandle(handle)
	return true
}

func restoreClaimEntry(path string) error {
	parent, name, err := openSafeParent(path, true)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(parent)
	handle, err := ntOpenOverlayFile(parent, casClaimName(name), windows.FILE_OPEN, windows.DELETE)
	if err != nil {
		return normalizeNTNotExist(err)
	}
	defer windows.CloseHandle(handle)
	return renameOverlayHandle(handle, parent, name, false)
}
