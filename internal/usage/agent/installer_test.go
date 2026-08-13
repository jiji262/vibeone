package agent

import (
	"context"
	"errors"
	"testing"
)

type fakePlatformInstaller struct {
	installed []InstallSpec
	removed   int
	restarted int
	present   bool
	err       error
}

type testCommandExit int

func (e testCommandExit) Error() string { return "command failed" }
func (e testCommandExit) ExitCode() int { return int(e) }

func (f *fakePlatformInstaller) Install(_ context.Context, spec InstallSpec) error {
	f.installed = append(f.installed, spec)
	return f.err
}
func (f *fakePlatformInstaller) Uninstall(context.Context) error { f.removed++; return f.err }
func (f *fakePlatformInstaller) IsInstalled(context.Context) (bool, error) {
	return f.present, f.err
}
func (f *fakePlatformInstaller) Restart(context.Context) error { f.restarted++; return f.err }

func TestInstallerResolvesCurrentExecutableOnEveryInstall(t *testing.T) {
	platform := new(fakePlatformInstaller)
	calls := 0
	installer := &Installer{platform: platform, prepare: func() error { return nil }, executable: func() (string, error) {
		calls++
		return "/tmp/cursorhub", nil
	}}
	if err := installer.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := installer.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(platform.installed) != 2 {
		t.Fatalf("executable calls=%d installs=%d", calls, len(platform.installed))
	}
}

func TestInstallerSetEnabledUsesLocalRegistration(t *testing.T) {
	platform := &fakePlatformInstaller{present: true}
	installer := &Installer{platform: platform, prepare: func() error { return nil }, executable: func() (string, error) {
		return "/tmp/cursorhub", nil
	}}
	if err := installer.SetEnabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if platform.removed != 1 {
		t.Fatalf("uninstall calls = %d", platform.removed)
	}
	platform.err = errors.New("install failed")
	if err := installer.SetEnabled(context.Background(), true); err == nil {
		t.Fatal("install error hidden")
	}
}

func TestInstallerRollbackContextSurvivesCallerCancellation(t *testing.T) {
	caller, cancelCaller := context.WithCancel(context.Background())
	cancelCaller()
	rollback, cancelRollback := installerRollbackContext(caller)
	defer cancelRollback()
	if err := rollback.Err(); err != nil {
		t.Fatalf("rollback inherited caller cancellation: %v", err)
	}
}
