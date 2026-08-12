//go:build !darwin && !windows

package agent

import "context"

type unsupportedInstaller struct{}

func newPlatformInstaller() platformInstaller { return unsupportedInstaller{} }

func (unsupportedInstaller) Install(context.Context, InstallSpec) error {
	return ErrInstallerUnsupported
}

func (unsupportedInstaller) Uninstall(context.Context) error { return nil }

func (unsupportedInstaller) IsInstalled(context.Context) (bool, error) { return false, nil }
