package updater

import (
	"context"
	"errors"
	"fmt"
)

const (
	usageInstallArgument   = "--usage-agent-install"
	usageReplacementMarker = "CURSORHUB_USAGE_REPLACE"
	usageStartMarker       = "CURSORHUB_USAGE_START"
)

// UsageUpdateLifecycle coordinates the existing Phase 1 agent registration.
type UsageUpdateLifecycle interface {
	PrepareUpdate(context.Context) (bool, error)
	RollbackUpdate(context.Context) error
}

func prepareAndSpawnUsageUpdate(ctx context.Context, lifecycle UsageUpdateLifecycle, spawn func(bool) error) error {
	if spawn == nil {
		return fmt.Errorf("update installer spawn is nil")
	}
	if lifecycle == nil {
		return spawn(false)
	}
	enabled, err := lifecycle.PrepareUpdate(ctx)
	if err != nil {
		return fmt.Errorf("prepare usage agent for update: %w", err)
	}
	if err := spawn(enabled); err != nil {
		if !enabled {
			return err
		}
		rollbackErr := lifecycle.RollbackUpdate(ctx)
		return errors.Join(err, rollbackErr)
	}
	return nil
}
