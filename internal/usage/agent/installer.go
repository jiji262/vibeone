package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"cursor/internal/appdata"
)

var ErrInstallerUnsupported = fmt.Errorf("usage agent installer is unsupported on this platform")

const installerRollbackTimeout = 15 * time.Second

type commandExitCoder interface{ ExitCode() int }

func processExitCode(err error) (int, bool) {
	var coder commandExitCoder
	if !errors.As(err, &coder) {
		return 0, false
	}
	return coder.ExitCode(), true
}

func installerRollbackContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), installerRollbackTimeout)
}

type platformInstaller interface {
	Install(context.Context, InstallSpec) error
	Uninstall(context.Context) error
	IsInstalled(context.Context) (bool, error)
	Restart(context.Context) error
}

// Installer manages the current user's background usage-agent registration.
type Installer struct {
	platform   platformInstaller
	executable func() (string, error)
	prepare    func() error
}

func NewInstaller() *Installer {
	return &Installer{
		platform: newPlatformInstaller(), executable: currentExecutable,
		prepare: appdata.EnsureAssistantHome,
	}
}

func currentExecutable() (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate current executable: %w", err)
	}
	absolute, err := filepath.Abs(executable)
	if err != nil {
		return "", fmt.Errorf("resolve current executable: %w", err)
	}
	return absolute, nil
}

func (i *Installer) Install(ctx context.Context) error {
	if i == nil || i.platform == nil || i.executable == nil || i.prepare == nil {
		return fmt.Errorf("usage agent installer is not configured")
	}
	if err := i.prepare(); err != nil {
		return err
	}
	executable, err := i.executable()
	if err != nil {
		return err
	}
	spec, err := NewInstallSpec(executable)
	if err != nil {
		return err
	}
	return i.platform.Install(ctx, spec)
}

func (i *Installer) Uninstall(ctx context.Context) error {
	if i == nil || i.platform == nil {
		return fmt.Errorf("usage agent installer is not configured")
	}
	return i.platform.Uninstall(ctx)
}

func (i *Installer) IsInstalled(ctx context.Context) (bool, error) {
	if i == nil || i.platform == nil {
		return false, fmt.Errorf("usage agent installer is not configured")
	}
	return i.platform.IsInstalled(ctx)
}

// Restart relaunches the registered agent so it execs the current binary.
func (i *Installer) Restart(ctx context.Context) error {
	if i == nil || i.platform == nil {
		return fmt.Errorf("usage agent installer is not configured")
	}
	return i.platform.Restart(ctx)
}

func (i *Installer) SetEnabled(ctx context.Context, enabled bool) error {
	if enabled {
		return i.Install(ctx)
	}
	return i.Uninstall(ctx)
}
