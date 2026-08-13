//go:build darwin

package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

const launchctlPrintNotFound, launchctlBootoutNotFound = 113, 3

type command struct {
	name string
	args []string
}
type darwinInstaller struct {
	homeDir func() (string, error)
	userID  func() int
	run     func(context.Context, command) ([]byte, error)
}
type darwinRegistration struct {
	home, path, name, domain, target string
}
type registrationSnapshot struct {
	data               []byte
	existed, ownerOnly bool
}

func newPlatformInstaller() platformInstaller {
	return &darwinInstaller{os.UserHomeDir, os.Getuid, runCommand}
}
func (i *darwinInstaller) Install(ctx context.Context, spec InstallSpec) error {
	registration, err := i.registration()
	if err != nil {
		return err
	}
	actual, installed, err := i.query(ctx, registration)
	if err != nil {
		return err
	}
	previous, err := readDarwinRegistration(registration)
	if err != nil {
		return err
	}
	payload, err := MarshalDarwinLaunchAgent(spec)
	if err != nil {
		return err
	}
	state := darwinInstallState{registration: registration, spec: spec, actual: actual,
		local: previous, desired: payload, installed: installed}
	return i.applyInstall(ctx, state)
}
func (i *darwinInstaller) rollback(ctx context.Context, plan darwinRepairPlan) error {
	stopErr := i.bootout(ctx, plan.registration)
	if err := restoreDarwinFile(plan.registration, plan.rollback); err != nil {
		return errors.Join(stopErr, err)
	}
	if !plan.installed {
		return stopErr
	}
	if err := i.bootstrap(ctx, plan.registration); err != nil {
		return errors.Join(stopErr, fmt.Errorf("restore previous usage LaunchAgent: %w", err))
	}
	return errors.Join(stopErr, i.kickstart(ctx, plan.registration))
}
func (i *darwinInstaller) bootout(ctx context.Context, registration darwinRegistration) error {
	_, err := i.run(ctx, command{"/bin/launchctl", []string{"bootout", registration.target}})
	code, hasCode := processExitCode(err)
	if err == nil || hasCode && code == launchctlBootoutNotFound {
		return nil
	}
	return fmt.Errorf("stop usage LaunchAgent: %w", err)
}
func (i *darwinInstaller) bootstrap(ctx context.Context, registration darwinRegistration) error {
	return i.bootstrapPath(ctx, registration, registration.path)
}
func (i *darwinInstaller) bootstrapPath(ctx context.Context, registration darwinRegistration, path string) error {
	args := []string{"bootstrap", registration.domain, path}
	if _, err := i.run(ctx, command{"/bin/launchctl", args}); err != nil {
		return fmt.Errorf("bootstrap usage LaunchAgent: %w", err)
	}
	return nil
}
func (i *darwinInstaller) kickstart(ctx context.Context, registration darwinRegistration) error {
	args := []string{"kickstart", "-k", registration.target}
	if _, err := i.run(ctx, command{"/bin/launchctl", args}); err != nil {
		return fmt.Errorf("start usage LaunchAgent: %w", err)
	}
	return nil
}

// Restart uses kickstart -k so launchd kills the process still holding the
// previous binary and execs the freshly installed one.
func (i *darwinInstaller) Restart(ctx context.Context) error {
	registration, err := i.registration()
	if err != nil {
		return err
	}
	return i.kickstart(ctx, registration)
}

func (i *darwinInstaller) Uninstall(ctx context.Context) error {
	registration, err := i.registration()
	if err != nil {
		return err
	}
	installed, err := i.IsInstalled(ctx)
	if err != nil {
		return err
	}
	if installed {
		if err := i.bootout(ctx, registration); err != nil {
			return err
		}
	}
	return removeDarwinRegistration(registration)
}
func (i *darwinInstaller) IsInstalled(ctx context.Context) (bool, error) {
	registration, err := i.registration()
	if err != nil {
		return false, err
	}
	_, installed, err := i.query(ctx, registration)
	return installed, err
}
func (i *darwinInstaller) registration() (darwinRegistration, error) {
	home, err := i.homeDir()
	if err != nil {
		return darwinRegistration{}, fmt.Errorf("locate user home for LaunchAgent: %w", err)
	}
	if home == "" {
		return darwinRegistration{}, fmt.Errorf("locate user home for LaunchAgent: empty path")
	}
	domain := "gui/" + strconv.Itoa(i.userID())
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	return darwinRegistration{home: home, path: path, name: MacLaunchAgentFilename,
		domain: domain, target: domain + "/" + MacLaunchAgentLabel}, nil
}
func readDarwinRegistration(registration darwinRegistration) (registrationSnapshot, error) {
	directory, err := openLaunchAgentsDirectory(registration.home)
	if err != nil {
		return registrationSnapshot{}, err
	}
	defer directory.Close()
	fd, err := unix.Openat(int(directory.Fd()), registration.name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return registrationSnapshot{}, nil
	}
	if err != nil {
		return registrationSnapshot{}, err
	}
	file := os.NewFile(uintptr(fd), registration.name)
	defer file.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || int(stat.Uid) != os.Geteuid() {
		return registrationSnapshot{}, fmt.Errorf("usage LaunchAgent definition is not an owner file")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRegistrationBytes+1))
	if err != nil || len(data) > maxRegistrationBytes {
		return registrationSnapshot{}, fmt.Errorf("read usage LaunchAgent definition: invalid size or content")
	}
	return registrationSnapshot{data: data, existed: true, ownerOnly: stat.Mode&0o077 == 0}, nil
}
func restoreDarwinFile(registration darwinRegistration, snapshot registrationSnapshot) error {
	if snapshot.existed {
		return writeDarwinRegistration(registration, snapshot.data)
	}
	return removeDarwinRegistration(registration)
}
func writeDarwinRegistration(registration darwinRegistration, payload []byte) error {
	directory, err := openLaunchAgentsDirectory(registration.home)
	if err != nil {
		return err
	}
	defer directory.Close()
	name, file, err := createDarwinTemp(directory)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(int(directory.Fd()), name, 0)
	if err := writeSyncedOwnerFile(file, payload); err != nil {
		return err
	}
	if err := unix.Renameat(int(directory.Fd()), name, int(directory.Fd()), registration.name); err != nil {
		return err
	}
	return unix.Fsync(int(directory.Fd()))
}
func createDarwinTemp(directory *os.File) (string, *os.File, error) {
	for range 32 {
		buffer := make([]byte, 8)
		if _, err := rand.Read(buffer); err != nil {
			return "", nil, err
		}
		// launchctl bootstrap fails with "5: Input/output error" unless the path
		// ends in .plist, and repair() bootstraps this candidate before commit.
		// The leading dot keeps a crash leftover out of launchd's login scan.
		name := fmt.Sprintf(".usage-agent-%x.plist", buffer)
		fd, err := unix.Openat(int(directory.Fd()), name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0o600)
		if errors.Is(err, unix.EEXIST) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		return name, os.NewFile(uintptr(fd), name), nil
	}
	return "", nil, fmt.Errorf("create usage LaunchAgent temp: exhausted names")
}
func writeSyncedOwnerFile(file *os.File, payload []byte) error {
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return err
	}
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
func removeDarwinRegistration(registration darwinRegistration) error {
	directory, err := openLaunchAgentsDirectory(registration.home)
	if err != nil {
		return err
	}
	defer directory.Close()
	err = unix.Unlinkat(int(directory.Fd()), registration.name, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	return unix.Fsync(int(directory.Fd()))
}
func openLaunchAgentsDirectory(home string) (*os.File, error) {
	root, err := openAbsoluteDirectory(home)
	if err != nil {
		return nil, err
	}
	current := root
	for _, name := range []string{"Library", "LaunchAgents"} {
		mkdirErr := unix.Mkdirat(int(current.Fd()), name, 0o700)
		if mkdirErr != nil && !errors.Is(mkdirErr, unix.EEXIST) {
			current.Close()
			return nil, mkdirErr
		}
		if mkdirErr == nil {
			if err := unix.Fsync(int(current.Fd())); err != nil {
				current.Close()
				return nil, fmt.Errorf("sync LaunchAgents parent: %w", err)
			}
		}
		fd, err := unix.Openat(int(current.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		current.Close()
		if err != nil {
			return nil, err
		}
		current = os.NewFile(uintptr(fd), name)
	}
	var stat unix.Stat_t
	if err := unix.Fstat(int(current.Fd()), &stat); err != nil || int(stat.Uid) != os.Geteuid() {
		current.Close()
		return nil, fmt.Errorf("LaunchAgents directory is not owned by current user")
	}
	return current, nil
}
