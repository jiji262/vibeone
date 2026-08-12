//go:build darwin

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

type recordingCommands struct {
	commands []command
	fail     map[string]error
	output   []byte
}

func (r *recordingCommands) run(_ context.Context, command command) ([]byte, error) {
	r.commands = append(r.commands, command)
	if err := r.fail[command.args[0]]; err != nil {
		return nil, err
	}
	return r.output, nil
}

func TestDarwinInstallerUsesLaunchctlLifecycleAndIsIdempotent(t *testing.T) {
	home := darwinTestHome(t)
	recorder := &recordingCommands{fail: map[string]error{"print": testCommandExit(launchctlPrintNotFound)}}
	installer := &darwinInstaller{
		homeDir: func() (string, error) { return home, nil },
		userID:  func() int { return 501 },
		run:     recorder.run,
	}
	spec, _ := NewInstallSpec("/Applications/CursorHub.app/Contents/MacOS/cursorhub")
	if err := installer.Install(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("plist mode = %o", info.Mode().Perm())
	}
	assertDarwinInstallCommands(t, recorder.commands, path)
	delete(recorder.fail, "print")
	recorder.output = darwinPrintFixture(spec, true)
	if err := installer.Install(context.Background(), spec); err != nil {
		t.Fatalf("idempotent install: %v", err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(info, after) || len(recorder.commands) != 4 || recorder.commands[3].args[0] != "print" {
		t.Fatalf("healthy reinstall rewrote/restarted: commands=%#v same=%v", recorder.commands, os.SameFile(info, after))
	}
}

func TestDarwinInstallRepairsMismatchedDefinition(t *testing.T) {
	home := darwinTestHome(t)
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("stale-definition"), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := new(recordingCommands)
	installer := &darwinInstaller{homeDir: func() (string, error) { return home, nil }, userID: func() int { return 501 }, run: recorder.run}
	spec, _ := NewInstallSpec("/Applications/CursorHub.app/Contents/MacOS/cursorhub")
	if err := installer.Install(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	desired, _ := MarshalDarwinLaunchAgent(spec)
	actual, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(actual, desired) {
		t.Fatalf("definition = %q, err=%v", actual, err)
	}
	want := []string{"print", "bootout", "bootstrap", "kickstart"}
	if got := commandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestDarwinInstallRepairsMatchingDefinitionWithLooseMode(t *testing.T) {
	home := darwinTestHome(t)
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	spec, _ := NewInstallSpec("/Applications/CursorHub.app/Contents/MacOS/cursorhub")
	desired, _ := MarshalDarwinLaunchAgent(spec)
	if err := os.WriteFile(path, desired, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	recorder := &recordingCommands{output: darwinPrintFixture(spec, true)}
	installer := &darwinInstaller{homeDir: func() (string, error) { return home, nil }, userID: func() int { return 501 }, run: recorder.run}
	if err := installer.Install(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("definition mode = %v", info.Mode().Perm())
	}
	want := []string{"print"}
	if got := commandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestDarwinInstallerIgnoresAbsentRegistrationOnUninstall(t *testing.T) {
	home := darwinTestHome(t)
	recorder := &recordingCommands{fail: map[string]error{"print": testCommandExit(launchctlPrintNotFound)}}
	installer := &darwinInstaller{
		homeDir: func() (string, error) { return home, nil },
		userID:  func() int { return 502 },
		run:     recorder.run,
	}
	if err := installer.Uninstall(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(recorder.commands) != 1 || recorder.commands[0].args[0] != "print" {
		t.Fatalf("commands = %#v", recorder.commands)
	}
}

func TestDarwinBootoutTreatsNoProcessAsAbsent(t *testing.T) {
	recorder := &recordingCommands{fail: map[string]error{"bootout": testCommandExit(launchctlBootoutNotFound)}}
	installer := &darwinInstaller{run: recorder.run}
	registration := darwinRegistration{target: "gui/501/" + MacLaunchAgentLabel}
	if err := installer.bootout(context.Background(), registration); err != nil {
		t.Fatalf("absent bootout: %v", err)
	}
}

func TestDarwinUninstallPreservesRegistrationOnQueryError(t *testing.T) {
	home := darwinTestHome(t)
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("registered"), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := &recordingCommands{fail: map[string]error{"print": errors.New("access denied")}}
	installer := &darwinInstaller{
		homeDir: func() (string, error) { return home, nil },
		userID:  func() int { return 501 }, run: recorder.run,
	}
	if err := installer.Uninstall(context.Background()); err == nil {
		t.Fatal("query failure hidden")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("registration removed after query failure: %v", err)
	}
}

func TestDarwinInstallerDoesNotFollowRegistrationSymlink(t *testing.T) {
	home := darwinTestHome(t)
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, "victim"), path); err != nil {
		t.Fatal(err)
	}
	installer := &darwinInstaller{
		homeDir: func() (string, error) { return home, nil },
		userID:  func() int { return 501 },
		run:     new(recordingCommands).run,
	}
	spec, _ := NewInstallSpec("/tmp/cursorhub")
	if err := installer.Install(context.Background(), spec); err == nil {
		t.Fatal("registration symlink accepted")
	}
}

func TestDarwinInstallerPropagatesBootstrapFailure(t *testing.T) {
	recorder := &recordingCommands{fail: map[string]error{
		"print": testCommandExit(launchctlPrintNotFound), "bootstrap": errors.New("boom"),
	}}
	installer := &darwinInstaller{
		homeDir: func() (string, error) { return darwinTestHome(t), nil },
		userID:  func() int { return 501 },
		run:     recorder.run,
	}
	spec, _ := NewInstallSpec("/tmp/cursorhub")
	if err := installer.Install(context.Background(), spec); err == nil {
		t.Fatal("bootstrap failure hidden")
	}
}

func TestDarwinInstallRollsBackDefinitionOnBootstrapFailure(t *testing.T) {
	home := darwinTestHome(t)
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("previous-definition"), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := &recordingCommands{fail: map[string]error{"bootstrap": errors.New("boom")}}
	installer := &darwinInstaller{
		homeDir: func() (string, error) { return home, nil },
		userID:  func() int { return 501 }, run: recorder.run,
	}
	spec, _ := NewInstallSpec("/tmp/cursorhub")
	if err := installer.Install(context.Background(), spec); err == nil {
		t.Fatal("bootstrap failure hidden")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "previous-definition" {
		t.Fatalf("definition after rollback = %q err=%v", data, err)
	}
}

func TestDarwinRollbackBootsOutPartialRegistrationBeforeRestore(t *testing.T) {
	home := darwinTestHome(t)
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("previous-definition"), 0o600); err != nil {
		t.Fatal(err)
	}
	var commands []command
	bootstrapCalls := 0
	run := func(_ context.Context, next command) ([]byte, error) {
		commands = append(commands, next)
		if next.args[0] == "bootstrap" {
			bootstrapCalls++
			if bootstrapCalls == 1 {
				return nil, errors.New("partial registration")
			}
		}
		return nil, nil
	}
	installer := &darwinInstaller{homeDir: func() (string, error) { return home, nil }, userID: func() int { return 501 }, run: run}
	spec, _ := NewInstallSpec("/tmp/cursorhub")
	if err := installer.Install(context.Background(), spec); err == nil {
		t.Fatal("partial bootstrap failure hidden")
	}
	want := []string{"print", "bootout", "bootstrap", "bootout", "bootstrap", "kickstart"}
	if got := commandVerbs(commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func commandVerbs(commands []command) []string {
	result := make([]string, len(commands))
	for index := range commands {
		result[index] = commands[index].args[0]
	}
	return result
}

func TestDarwinInstallerRejectsLaunchAgentsAncestorSymlink(t *testing.T) {
	home := darwinTestHome(t)
	victim := darwinTestHome(t)
	if err := os.Symlink(victim, filepath.Join(home, "Library")); err != nil {
		t.Fatal(err)
	}
	recorder := &recordingCommands{fail: map[string]error{"print": testCommandExit(launchctlPrintNotFound)}}
	installer := &darwinInstaller{
		homeDir: func() (string, error) { return home, nil },
		userID:  func() int { return 501 }, run: recorder.run,
	}
	spec, _ := NewInstallSpec("/tmp/cursorhub")
	if err := installer.Install(context.Background(), spec); err == nil {
		t.Fatal("LaunchAgents ancestor symlink accepted")
	}
}

func darwinTestHome(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}
