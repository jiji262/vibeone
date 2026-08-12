//go:build windows

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"cursor/internal/appdata"
	"golang.org/x/sys/windows"
)

type windowsCommandRecorder struct {
	commands [][]string
	err      error
	fail     map[string]error
	failOnce map[string]error
	output   []byte
}

func TestWindowsUninstallPreservesDefinitionOnQueryError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	path := appdata.UsageWindowsTaskXMLPath()
	if err := os.WriteFile(path, []byte("registered"), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := &windowsCommandRecorder{err: errors.New("access denied")}
	installer := &windowsInstaller{run: recorder.run, userID: func() (string, error) { return "S-1", nil }}
	if err := installer.Uninstall(context.Background()); err == nil {
		t.Fatal("query failure hidden")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("task definition removed after query failure: %v", err)
	}
	if len(recorder.commands) != 1 || recorder.commands[0][0] != "/Query" {
		t.Fatalf("commands after failed query = %#v", recorder.commands)
	}
}

func (r *windowsCommandRecorder) run(_ context.Context, arguments []string) error {
	r.commands = append(r.commands, append([]string(nil), arguments...))
	if r.fail != nil && r.fail[arguments[0]] != nil {
		return r.fail[arguments[0]]
	}
	if err := r.failOnce[arguments[0]]; err != nil {
		delete(r.failOnce, arguments[0])
		return err
	}
	return r.err
}

func (r *windowsCommandRecorder) query(ctx context.Context, arguments []string) ([]byte, error) {
	return r.output, r.run(ctx, arguments)
}

func TestWindowsInstallerDistinguishesMissingTaskFromQueryFailure(t *testing.T) {
	missing := &windowsCommandRecorder{err: testCommandExit(int(windowsTaskNotFound))}
	installer := &windowsInstaller{run: missing.run, userID: func() (string, error) { return "S-1", nil }}
	installed, err := installer.IsInstalled(context.Background())
	if err != nil || installed {
		t.Fatalf("missing task: installed=%v err=%v", installed, err)
	}
	failed := &windowsCommandRecorder{err: errors.New("access denied")}
	installer.run = failed.run
	if installed, err = installer.IsInstalled(context.Background()); err == nil || installed {
		t.Fatalf("query failure: installed=%v err=%v", installed, err)
	}
}

func TestWindowsUninstallStopsThenDeletesRegisteredTask(t *testing.T) {
	windowsTestHome(t)
	recorder := new(windowsCommandRecorder)
	installer := &windowsInstaller{run: recorder.run, userID: func() (string, error) { return "S-1", nil }}
	if err := installer.Uninstall(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"/Query", "/TN", WindowsTaskName, "/HRESULT"},
		{"/End", "/TN", WindowsTaskName, "/HRESULT"},
		{"/Delete", "/TN", WindowsTaskName, "/F"},
	}
	if !reflect.DeepEqual(recorder.commands, want) {
		t.Fatalf("commands = %#v", recorder.commands)
	}
}

func TestWindowsUninstallOnlyIgnoresTaskNotRunning(t *testing.T) {
	windowsTestHome(t)
	notRunning := &windowsCommandRecorder{fail: map[string]error{
		"/End": testCommandExit(int(windowsTaskNotRunning)),
	}}
	installer := &windowsInstaller{run: notRunning.run, userID: func() (string, error) { return "S-1", nil }}
	if err := installer.Uninstall(context.Background()); err != nil {
		t.Fatalf("TaskNotRunning should be idempotent: %v", err)
	}
	denied := &windowsCommandRecorder{fail: map[string]error{"/End": errors.New("access denied")}}
	installer.run = denied.run
	if err := installer.Uninstall(context.Background()); err == nil {
		t.Fatal("End access error hidden")
	}
	if len(denied.commands) != 2 || denied.commands[1][0] != "/End" {
		t.Fatalf("commands after failed End = %#v", denied.commands)
	}
}

func TestWindowsUninstallToleratesTaskDisappearing(t *testing.T) {
	windowsTestHome(t)
	recorder := &windowsCommandRecorder{fail: map[string]error{
		"/End":    testCommandExit(int(windowsTaskNotFound)),
		"/Delete": testCommandExit(int(windowsTaskNotFound)),
	}}
	installer := &windowsInstaller{run: recorder.run, userID: func() (string, error) { return "S-1", nil }}
	if err := installer.Uninstall(context.Background()); err != nil {
		t.Fatalf("task disappearing during uninstall: %v", err)
	}
	if len(recorder.commands) != 3 || recorder.commands[2][0] != "/Delete" {
		t.Fatalf("commands = %#v", recorder.commands)
	}
}

func windowsTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	return home
}

func TestWindowsMatchingHealthyInstallIsNoOp(t *testing.T) {
	windowsTestHome(t)
	spec, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	desired, _ := MarshalWindowsTask(spec, "S-1-5-21-1234")
	path := appdata.UsageWindowsTaskXMLPath()
	if err := os.WriteFile(path, desired, 0o600); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(path)
	recorder := new(windowsCommandRecorder)
	recorder.output = desired
	installer := &windowsInstaller{run: recorder.run, query: recorder.query, userID: func() (string, error) { return "S-1-5-21-1234", nil }}
	if err := installer.Install(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(path)
	want := [][]string{{"/Query", "/TN", WindowsTaskName, "/XML", "/HRESULT"}}
	if !os.SameFile(before, after) || !reflect.DeepEqual(recorder.commands, want) {
		t.Fatalf("healthy reinstall rewrote/restarted: commands=%#v same=%v", recorder.commands, os.SameFile(before, after))
	}
}

func TestWindowsInstallRepairsMismatchedDefinition(t *testing.T) {
	windowsTestHome(t)
	path := appdata.UsageWindowsTaskXMLPath()
	if err := os.WriteFile(path, []byte("stale-definition"), 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := new(windowsCommandRecorder)
	spec, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	old, _ := NewInstallSpec(`C:\Program Files\OldCursorHub\CursorHub.exe`)
	recorder.output, _ = MarshalWindowsTask(old, "S-1-5-21-1234")
	installer := &windowsInstaller{run: recorder.run, query: recorder.query, userID: func() (string, error) { return "S-1-5-21-1234", nil }}
	if err := installer.Install(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	desired, _ := MarshalWindowsTask(spec, "S-1-5-21-1234")
	actual, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(actual, desired) {
		t.Fatalf("definition = %q, err=%v", actual, err)
	}
	want := []string{"/Query", "/End", "/Create", "/Run"}
	if got := windowsCommandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestWindowsInstallRepairsUnhealthyMatchingDefinition(t *testing.T) {
	windowsTestHome(t)
	spec, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	desired, _ := MarshalWindowsTask(spec, "S-1-5-21-1234")
	if err := os.WriteFile(appdata.UsageWindowsTaskXMLPath(), desired, 0o600); err != nil {
		t.Fatal(err)
	}
	recorder := &windowsCommandRecorder{fail: map[string]error{"/Query": testCommandExit(int(windowsTaskNotFound))}}
	installer := &windowsInstaller{run: recorder.run, query: recorder.query, userID: func() (string, error) { return "S-1-5-21-1234", nil }}
	if err := installer.Install(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	want := []string{"/Query", "/Create", "/Run"}
	if got := windowsCommandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func windowsCommandVerbs(commands [][]string) []string {
	result := make([]string, len(commands))
	for index := range commands {
		result[index] = commands[index][0]
	}
	return result
}

func TestWindowsInstallRollsBackTaskXMLOnRunFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	path := appdata.UsageWindowsTaskXMLPath()
	if err := os.WriteFile(path, []byte("previous-definition"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	old, _ := NewInstallSpec(`C:\Program Files\OldCursorHub\CursorHub.exe`)
	oldPayload, _ := MarshalWindowsTask(old, "S-1-5-21-1234")
	recorder := &windowsCommandRecorder{output: oldPayload, failOnce: map[string]error{"/Run": errors.New("boom")}}
	installer := &windowsInstaller{run: recorder.run, query: recorder.query, userID: func() (string, error) { return "S-1-5-21-1234", nil }}
	if err := installer.Install(context.Background(), spec); err == nil {
		t.Fatal("Run failure hidden")
	}
	data, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(data, oldPayload) {
		t.Fatalf("task XML after rollback = %q err=%v", data, err)
	}
	want := []string{"/Query", "/End", "/Create", "/Run", "/End", "/Delete", "/Create", "/Run"}
	if got := windowsCommandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestTaskCommandUsesSystem32(t *testing.T) {
	directory, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	path, err := taskCommandPath()
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(directory, "schtasks.exe") {
		t.Fatalf("task command = %q", path)
	}
}
