//go:build windows

package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"cursor/internal/appdata"
	"golang.org/x/sys/windows"
)

type windowsInstaller struct {
	run    func(context.Context, []string) error
	query  func(context.Context, []string) ([]byte, error)
	userID func() (string, error)
}

type windowsRegistrationSnapshot struct {
	data    []byte
	existed bool
}

const (
	windowsTaskNotFound   = uint32(0x80070002)
	windowsTaskNotRunning = uint32(0x8004130B)
)

func newPlatformInstaller() platformInstaller {
	return &windowsInstaller{run: runTaskCommand, query: queryTaskCommand, userID: currentProcessSID}
}

func runTaskCommand(ctx context.Context, args []string) error {
	path, err := taskCommandPath()
	if err != nil {
		return err
	}
	return exec.CommandContext(ctx, path, args...).Run()
}

func taskCommandPath() (string, error) {
	directory, err := windows.GetSystemDirectory()
	if err != nil {
		return "", fmt.Errorf("locate Windows system directory: %w", err)
	}
	return filepath.Join(directory, "schtasks.exe"), nil
}

func (i *windowsInstaller) Install(ctx context.Context, spec InstallSpec) error {
	if err := appdata.EnsureAssistantHome(); err != nil {
		return err
	}
	userID, err := i.userID()
	if err != nil {
		return err
	}
	payload, err := MarshalWindowsTask(spec, userID)
	if err != nil {
		return err
	}
	actual, installed, err := i.queryForInstall(ctx)
	if err != nil {
		return err
	}
	previous, err := readWindowsTaskXML()
	if err != nil {
		return err
	}
	state := windowsInstallState{spec: spec, userID: userID, actual: actual,
		local: previous, desired: payload, installed: installed}
	return i.applyInstall(ctx, state)
}

func (i *windowsInstaller) create(ctx context.Context, path string) error {
	args := []string{"/Create", "/TN", WindowsTaskName, "/XML", path, "/F", "/HRESULT"}
	if err := i.run(ctx, args); err != nil {
		return fmt.Errorf("register usage agent task: %w", err)
	}
	return nil
}

func (i *windowsInstaller) stop(ctx context.Context) error {
	args := []string{"/End", "/TN", WindowsTaskName, "/HRESULT"}
	err := i.run(ctx, args)
	if err == nil || windowsTaskStopped(err) {
		return nil
	}
	return fmt.Errorf("stop usage agent task: %w", err)
}

func (i *windowsInstaller) rollback(ctx context.Context, previous windowsRegistrationSnapshot, installed bool) error {
	var result error
	end := []string{"/End", "/TN", WindowsTaskName, "/HRESULT"}
	if err := i.run(ctx, end); err != nil && !windowsTaskStopped(err) {
		result = errors.Join(result, err)
	}
	if err := i.delete(ctx); err != nil {
		result = errors.Join(result, err)
	}
	if err := restoreWindowsTaskXML(previous); err != nil {
		return errors.Join(result, err)
	}
	if !installed {
		return result
	}
	if err := i.create(ctx, appdata.UsageWindowsTaskXMLPath()); err != nil {
		return errors.Join(result, err)
	}
	return errors.Join(result, i.run(ctx, []string{"/Run", "/TN", WindowsTaskName}))
}

// Restart stops the scheduled task and starts it again so it execs the
// freshly installed binary.
func (i *windowsInstaller) Restart(ctx context.Context) error {
	if err := i.run(ctx, []string{"/End", "/TN", WindowsTaskName}); err != nil {
		if !isWindowsTaskExit(err, windowsTaskNotRunning) {
			return fmt.Errorf("stop usage agent task: %w", err)
		}
	}
	if err := i.run(ctx, []string{"/Run", "/TN", WindowsTaskName}); err != nil {
		return fmt.Errorf("start usage agent task: %w", err)
	}
	return nil
}

func (i *windowsInstaller) Uninstall(ctx context.Context) error {
	installed, err := i.IsInstalled(ctx)
	if err != nil {
		return err
	}
	if installed {
		if err := i.stop(ctx); err != nil {
			return err
		}
		if err := i.delete(ctx); err != nil {
			return err
		}
	}
	if err := removeWindowsTaskXML(); err != nil {
		return fmt.Errorf("remove usage task definition: %w", err)
	}
	return nil
}

func (i *windowsInstaller) IsInstalled(ctx context.Context) (bool, error) {
	err := i.run(ctx, []string{"/Query", "/TN", WindowsTaskName, "/HRESULT"})
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if err == nil {
		return true, nil
	}
	if isWindowsTaskExit(err, windowsTaskNotFound) {
		return false, nil
	}
	return false, fmt.Errorf("query usage agent task: %w", err)
}

func isWindowsTaskExit(err error, want uint32) bool {
	code, ok := processExitCode(err)
	return ok && uint32(code) == want
}

func windowsTaskStopped(err error) bool {
	return isWindowsTaskExit(err, windowsTaskNotRunning) || isWindowsTaskExit(err, windowsTaskNotFound)
}

func (i *windowsInstaller) delete(ctx context.Context) error {
	err := i.run(ctx, []string{"/Delete", "/TN", WindowsTaskName, "/F"})
	if err == nil || isWindowsTaskExit(err, windowsTaskNotFound) {
		return nil
	}
	installed, queryErr := i.IsInstalled(ctx)
	if queryErr == nil && !installed {
		return nil
	}
	return errors.Join(fmt.Errorf("remove usage agent task: %w", err), queryErr)
}

func writeWindowsOwnerFile(path string, payload []byte) error {
	finalRelative, ok := usageRelativePath(path)
	if !ok {
		return fmt.Errorf("usage task definition is outside usage root")
	}
	temp, tempRelative, err := appdata.SecureCreateTemp(".", "usage-agent-task")
	if err != nil {
		return err
	}
	defer func() { _ = appdata.SecureRemove(tempRelative) }()
	if err := writeWindowsTemp(temp, payload); err != nil {
		return err
	}
	return appdata.FinalizeUsageAtomic(tempRelative, finalRelative)
}

func removeWindowsTaskXML() error {
	relative, ok := usageRelativePath(appdata.UsageWindowsTaskXMLPath())
	if !ok {
		return fmt.Errorf("usage task definition is outside usage root")
	}
	err := appdata.SecureRemove(relative)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func readWindowsTaskXML() (windowsRegistrationSnapshot, error) {
	relative, ok := usageRelativePath(appdata.UsageWindowsTaskXMLPath())
	if !ok {
		return windowsRegistrationSnapshot{}, fmt.Errorf("usage task definition is outside usage root")
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, appdata.UsageFileMode())
	if errors.Is(err, os.ErrNotExist) {
		return windowsRegistrationSnapshot{}, nil
	}
	if err != nil {
		return windowsRegistrationSnapshot{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxRegistrationBytes+1))
	if err != nil || len(data) > maxRegistrationBytes {
		return windowsRegistrationSnapshot{}, fmt.Errorf("read usage task definition: invalid size or content")
	}
	return windowsRegistrationSnapshot{data: data, existed: true}, nil
}

func restoreWindowsTaskXML(snapshot windowsRegistrationSnapshot) error {
	if snapshot.existed {
		return writeWindowsOwnerFile(appdata.UsageWindowsTaskXMLPath(), snapshot.data)
	}
	return removeWindowsTaskXML()
}

func writeWindowsTemp(file *os.File, payload []byte) error {
	if _, err := file.Write(payload); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}
