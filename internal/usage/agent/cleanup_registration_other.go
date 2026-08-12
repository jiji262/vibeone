//go:build !darwin && !windows

package agent

import "os"

func registeredUsageExecutable() (string, error) { return "", os.ErrNotExist }
