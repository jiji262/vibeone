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

func TestDarwinFastPathRequiresLiveActualRegistration(t *testing.T) {
	desired, _ := NewInstallSpec("/Applications/CursorHub.app/Contents/MacOS/cursorhub")
	old, _ := NewInstallSpec("/Applications/OldCursorHub.app/Contents/MacOS/cursorhub")
	for _, test := range []struct {
		name    string
		actual  InstallSpec
		running bool
	}{{"old-loaded-definition", old, true}, {"stopped-service", desired, false}} {
		t.Run(test.name, func(t *testing.T) {
			home := darwinTestHome(t)
			path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			payload, _ := MarshalDarwinLaunchAgent(desired)
			if err := os.WriteFile(path, payload, 0o600); err != nil {
				t.Fatal(err)
			}
			recorder := &recordingCommands{output: darwinPrintFixture(test.actual, test.running)}
			installer := &darwinInstaller{homeDir: func() (string, error) { return home, nil }, userID: func() int { return 501 }, run: recorder.run}
			if err := installer.Install(context.Background(), desired); err != nil {
				t.Fatal(err)
			}
			want := []string{"print", "bootout", "bootstrap", "kickstart"}
			if got := commandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
				t.Fatalf("commands = %#v, want %#v", got, want)
			}
		})
	}
}

func assertDarwinInstallCommands(t *testing.T, commands []command, canonical string) {
	t.Helper()
	if got := commandVerbs(commands); !reflect.DeepEqual(got, []string{"print", "bootstrap", "kickstart"}) {
		t.Fatalf("commands = %#v", commands)
	}
	staged := commands[1].args[2]
	// launchctl bootstrap rejects any path that does not end in .plist with
	// "Bootstrap failed: 5: Input/output error", so the staged candidate must
	// keep the extension even though it is a hidden pre-commit file.
	if filepath.Dir(staged) != filepath.Dir(canonical) || filepath.Ext(staged) != ".plist" {
		t.Fatalf("bootstrap path = %q", staged)
	}
}

func darwinPrintFixture(spec InstallSpec, running bool) []byte {
	state := "exited"
	if running {
		state = "running"
	}
	return []byte("state = " + state + "\nprogram = " + spec.Executable + "\narguments = {\n" +
		spec.Executable + "\n" + UsageAgentRunArgument + "\n}\n")
}

func TestDarwinRepairRestoresLoadedDefinitionOnFailure(t *testing.T) {
	home := darwinTestHome(t)
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	desired, _ := NewInstallSpec("/Applications/CursorHub.app/Contents/MacOS/cursorhub")
	old, _ := NewInstallSpec("/Applications/OldCursorHub.app/Contents/MacOS/cursorhub")
	desiredPayload, _ := MarshalDarwinLaunchAgent(desired)
	if err := os.WriteFile(path, desiredPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	commands, bootstrapCalls := []command{}, 0
	run := func(_ context.Context, next command) ([]byte, error) {
		commands = append(commands, next)
		if next.args[0] == "print" {
			return darwinPrintFixture(old, true), nil
		}
		if next.args[0] == "bootstrap" {
			bootstrapCalls++
			if bootstrapCalls == 1 {
				return nil, errors.New("boom")
			}
		}
		return nil, nil
	}
	installer := &darwinInstaller{homeDir: func() (string, error) { return home, nil }, userID: func() int { return 501 }, run: run}
	if err := installer.Install(context.Background(), desired); err == nil {
		t.Fatal("bootstrap failure hidden")
	}
	oldPayload, _ := MarshalDarwinLaunchAgent(old)
	actual, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(actual, oldPayload) {
		t.Fatalf("rollback definition = %q, err=%v", actual, err)
	}
	want := []string{"print", "bootout", "bootstrap", "bootout", "bootstrap", "kickstart"}
	if got := commandVerbs(commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestDarwinRecoversLoadedRegistrationWithoutReceipt(t *testing.T) {
	home := darwinTestHome(t)
	spec, _ := NewInstallSpec("/Applications/CursorHub.app/Contents/MacOS/cursorhub")
	recorder := &recordingCommands{output: darwinPrintFixture(spec, true)}
	installer := &darwinInstaller{homeDir: func() (string, error) { return home, nil }, userID: func() int { return 501 }, run: recorder.run}
	if err := installer.Install(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(home, "Library", "LaunchAgents", MacLaunchAgentFilename)
	desired, _ := MarshalDarwinLaunchAgent(spec)
	actual, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(actual, desired) {
		t.Fatalf("recovered receipt = %q, err=%v", actual, err)
	}
	if got := commandVerbs(recorder.commands); !reflect.DeepEqual(got, []string{"print"}) {
		t.Fatalf("commands = %#v", got)
	}
}
