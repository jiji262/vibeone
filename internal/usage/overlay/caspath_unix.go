//go:build !windows

package overlay

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type unixClaimRequest struct {
	parent   int
	path     string
	name     string
	expected fileSnapshot
	limit    int64
}

type unixInstallRequest struct {
	parent    int
	path      string
	name      string
	temporary string
	claim     string
	target    fileSnapshot
}

type unixAbortRequest struct {
	parent     int
	path       string
	name       string
	claim      string
	installErr error
}

func replaceSnapshotAtomic(request snapshotReplaceRequest) error {
	parent, name, err := openSafeParent(request.path, true)
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	temporary, err := stageSnapshotUnix(parent, request.target)
	if err != nil {
		return err
	}
	if temporary != "" {
		defer func() { _ = unix.Unlinkat(parent, temporary, 0) }()
	}
	if request.verify != nil {
		if err := request.verify(); err != nil {
			return err
		}
	}
	claim, err := claimExpectedUnix(unixClaimRequest{
		parent: parent, path: request.path, name: name, expected: request.expected, limit: request.limit,
	})
	if err != nil {
		return err
	}
	install := unixInstallRequest{
		parent: parent, path: request.path, name: name, temporary: temporary, claim: claim, target: request.target,
	}
	if err := installSnapshotUnix(install); err != nil {
		return err
	}
	return unix.Fsync(parent)
}

func stageSnapshotUnix(parent int, target fileSnapshot) (string, error) {
	if !target.Exists {
		return "", nil
	}
	temporary, name, err := createTempAt(parent)
	if err != nil {
		return "", err
	}
	if err := writeAndSync(temporary, target.Data); err != nil {
		_ = unix.Unlinkat(parent, name, 0)
		return "", err
	}
	return name, nil
}

func claimExpectedUnix(request unixClaimRequest) (string, error) {
	if !request.expected.Exists {
		return "", nil
	}
	claim := casClaimName(request.name)
	if err := renameNoReplace(request.parent, request.name, request.parent, claim); err != nil {
		return "", errors.Join(journalDrift(request.path), err)
	}
	claimPath := filepath.Join(filepath.Dir(request.path), claim)
	claimed, err := snapshotPathContext(context.Background(), claimPath, request.limit)
	if err == nil && snapshotMatches(claimed, request.expected) {
		return claim, nil
	}
	restoreErr := renameNoReplace(request.parent, claim, request.parent, request.name)
	if restoreErr != nil {
		err = errors.Join(err, fmt.Errorf("preserve claimed edit at %s: %w", claimPath, restoreErr))
	}
	return "", errors.Join(journalDrift(request.path), err)
}

func installSnapshotUnix(request unixInstallRequest) error {
	if request.target.Exists {
		if err := renameNoReplace(request.parent, request.temporary, request.parent, request.name); err != nil {
			return abortClaimUnix(unixAbortRequest{
				parent: request.parent, path: request.path, name: request.name, claim: request.claim, installErr: err,
			})
		}
	} else if existsAtUnix(request.parent, request.name) {
		return errors.Join(journalDrift(request.path), discardClaimUnix(request.parent, request.claim))
	}
	return discardClaimUnix(request.parent, request.claim)
}

func abortClaimUnix(request unixAbortRequest) error {
	if errors.Is(request.installErr, unix.EEXIST) {
		return errors.Join(journalDrift(request.path), discardClaimUnix(request.parent, request.claim))
	}
	if request.claim == "" {
		return request.installErr
	}
	if err := renameNoReplace(request.parent, request.claim, request.parent, request.name); err != nil {
		return errors.Join(request.installErr, fmt.Errorf("preserve previous file in claim %q: %w", request.claim, err))
	}
	return request.installErr
}

func discardClaimUnix(parent int, claim string) error {
	if claim == "" {
		return nil
	}
	return unix.Unlinkat(parent, claim, 0)
}

func existsAtUnix(parent int, name string) bool {
	var stat unix.Stat_t
	return unix.Fstatat(parent, name, &stat, unix.AT_SYMLINK_NOFOLLOW) == nil
}

func restoreClaimEntry(path string) error {
	parent, name, err := openSafeParent(path, true)
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	if err := renameNoReplace(parent, casClaimName(name), parent, name); err != nil {
		return err
	}
	return unix.Fsync(parent)
}
