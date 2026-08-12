//go:build windows

package agent

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"reflect"
	"testing"
	"unicode/utf16"

	"cursor/internal/appdata"
)

func TestWindowsFastPathRequiresActualTaskMatch(t *testing.T) {
	desired, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	old, _ := NewInstallSpec(`C:\Program Files\OldCursorHub\CursorHub.exe`)
	local, _ := MarshalWindowsTask(desired, windowsTestSID)
	loadedOld, _ := MarshalWindowsTask(old, windowsTestSID)
	weakDACL := bytes.Replace(local, []byte(windowsTaskSDDL(windowsTestSID)), []byte("D:"), 1)
	extraExec := bytes.Replace(local, []byte("<Exec>"), []byte("<Exec><Command>OTHER.exe</Command></Exec><Exec>"), 1)
	extraTrigger := bytes.Replace(local, []byte("</Triggers>"), []byte("<TimeTrigger><Enabled>true</Enabled></TimeTrigger></Triggers>"), 1)
	workingDirectory := bytes.Replace(local, []byte("</Exec>"), []byte("<WorkingDirectory>C:\\Other</WorkingDirectory></Exec>"), 1)
	cases := map[string][]byte{"old-loaded-definition": loadedOld, "weak-task-dacl": weakDACL,
		"extra-exec": extraExec, "extra-trigger": extraTrigger, "working-directory": workingDirectory}
	for name, actual := range cases {
		t.Run(name, func(t *testing.T) {
			windowsTestHome(t)
			if err := os.WriteFile(appdata.UsageWindowsTaskXMLPath(), local, 0o600); err != nil {
				t.Fatal(err)
			}
			recorder := &windowsCommandRecorder{output: actual}
			installer := newWindowsTestInstaller(recorder)
			if err := installer.Install(context.Background(), desired); err != nil {
				t.Fatal(err)
			}
			want := []string{"/Query", "/End", "/Create", "/Run"}
			if got := windowsCommandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
				t.Fatalf("commands = %#v, want %#v", got, want)
			}
		})
	}
}

func TestWindowsRecoversTaskCreatedBeforeReceipt(t *testing.T) {
	windowsTestHome(t)
	spec, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	desired, _ := MarshalWindowsTask(spec, windowsTestSID)
	recorder := &windowsCommandRecorder{output: desired}
	if err := newWindowsTestInstaller(recorder).Install(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(appdata.UsageWindowsTaskXMLPath())
	if err != nil || !bytes.Equal(actual, desired) {
		t.Fatalf("recovered receipt = %q, err=%v", actual, err)
	}
	want := []string{"/Query", "/Run"}
	if got := windowsCommandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestWindowsRepairsLoadedOldTaskWithoutReceipt(t *testing.T) {
	windowsTestHome(t)
	desired, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	old, _ := NewInstallSpec(`C:\Program Files\OldCursorHub\CursorHub.exe`)
	desiredPayload, _ := MarshalWindowsTask(desired, windowsTestSID)
	oldPayload, _ := MarshalWindowsTask(old, windowsTestSID)
	recorder := &windowsCommandRecorder{output: oldPayload}
	if err := newWindowsTestInstaller(recorder).Install(context.Background(), desired); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(appdata.UsageWindowsTaskXMLPath())
	if err != nil || !bytes.Equal(actual, desiredPayload) {
		t.Fatalf("repaired receipt = %q, err=%v", actual, err)
	}
	want := []string{"/Query", "/End", "/Create", "/Run"}
	if got := windowsCommandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestWindowsRepairRestoresLoadedDefinitionOnFailure(t *testing.T) {
	windowsTestHome(t)
	desired, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	old, _ := NewInstallSpec(`C:\Program Files\OldCursorHub\CursorHub.exe`)
	oldPayload, _ := MarshalWindowsTask(old, windowsTestSID)
	recorder := new(windowsCommandRecorder)
	createCalls := 0
	run := func(ctx context.Context, args []string) error {
		recorder.commands = append(recorder.commands, append([]string(nil), args...))
		if args[0] == "/Create" {
			createCalls++
			if createCalls == 1 {
				return errors.New("boom")
			}
		}
		return nil
	}
	query := func(ctx context.Context, args []string) ([]byte, error) {
		return oldPayload, run(ctx, args)
	}
	installer := &windowsInstaller{run: run, query: query, userID: func() (string, error) { return windowsTestSID, nil }}
	if err := installer.Install(context.Background(), desired); err == nil {
		t.Fatal("Create failure hidden")
	}
	actual, err := os.ReadFile(appdata.UsageWindowsTaskXMLPath())
	if err != nil || !bytes.Equal(actual, oldPayload) {
		t.Fatalf("rollback definition = %q, err=%v", actual, err)
	}
	want := []string{"/Query", "/End", "/Create", "/End", "/Delete", "/Create", "/Run"}
	if got := windowsCommandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestWindowsRepairRollsBackOnStopError(t *testing.T) {
	windowsTestHome(t)
	desired, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	old, _ := NewInstallSpec(`C:\Program Files\OldCursorHub\CursorHub.exe`)
	oldPayload, _ := MarshalWindowsTask(old, windowsTestSID)
	recorder, endCalls := new(windowsCommandRecorder), 0
	run := func(_ context.Context, args []string) error {
		recorder.commands = append(recorder.commands, append([]string(nil), args...))
		if args[0] == "/End" {
			endCalls++
			if endCalls == 1 {
				return errors.New("access denied")
			}
		}
		return nil
	}
	query := func(ctx context.Context, args []string) ([]byte, error) { return oldPayload, run(ctx, args) }
	installer := &windowsInstaller{run: run, query: query, userID: func() (string, error) { return windowsTestSID, nil }}
	if err := installer.Install(context.Background(), desired); err == nil {
		t.Fatal("End failure hidden")
	}
	actual, err := os.ReadFile(appdata.UsageWindowsTaskXMLPath())
	if err != nil || !bytes.Equal(actual, oldPayload) {
		t.Fatalf("rollback definition = %q, err=%v", actual, err)
	}
	want := []string{"/Query", "/End", "/End", "/Delete", "/Create", "/Run"}
	if got := windowsCommandVerbs(recorder.commands); !reflect.DeepEqual(got, want) {
		t.Fatalf("commands = %#v, want %#v", got, want)
	}
}

func TestWindowsTaskMatcherAcceptsUTF16Output(t *testing.T) {
	spec, _ := NewInstallSpec(`C:\Program Files\CursorHub\CursorHub.exe`)
	desired, _ := MarshalWindowsTask(spec, windowsTestSID)
	if !windowsTaskMatches(utf16LE(desired), spec, windowsTestSID) {
		t.Fatal("UTF-16 Task Scheduler XML did not match")
	}
}

const windowsTestSID = "S-1-5-21-1234"

func newWindowsTestInstaller(recorder *windowsCommandRecorder) *windowsInstaller {
	return &windowsInstaller{run: recorder.run, query: recorder.query,
		userID: func() (string, error) { return windowsTestSID, nil }}
}

func utf16LE(data []byte) []byte {
	words := utf16.Encode([]rune(string(data)))
	result := make([]byte, 2+len(words)*2)
	result[0], result[1] = 0xff, 0xfe
	for index, word := range words {
		binary.LittleEndian.PutUint16(result[2+index*2:], word)
	}
	return result
}
