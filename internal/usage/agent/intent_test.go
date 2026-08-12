package agent

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

func TestIntentMissingDefaultsEnabledAndMaterializesAtomically(t *testing.T) {
	isolateAgentTestHome(t)
	store := NewIntentStore()
	desired, err := store.Desired(context.Background())
	if err != nil || !desired {
		t.Fatalf("desired=%v err=%v", desired, err)
	}
	data, err := os.ReadFile(appdata.UsageAgentIntentPath())
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "{\"version\":1,\"enabled\":true}\n"; got != want {
		t.Fatalf("materialized intent = %q, want %q", got, want)
	}
	assertPrivateIntentFile(t, appdata.UsageAgentIntentPath())
	assertPrivateIntentFile(t, appdata.UsageAgentControlLockPath())
	entries, err := os.ReadDir(appdata.UsageDataRootPath())
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "agent-intent-") {
			t.Fatalf("intent temp remains after atomic publish: %s", entry.Name())
		}
	}
}

func TestIntentSetDesiredPersistsAcrossStoreInstances(t *testing.T) {
	isolateAgentTestHome(t)
	if err := NewIntentStore().SetDesired(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	desired, err := NewIntentStore().Desired(context.Background())
	if err != nil || desired {
		t.Fatalf("desired=%v err=%v", desired, err)
	}
}

func TestIntentRejectsCorruptDocumentsFailClosed(t *testing.T) {
	for name, content := range map[string]string{
		"unknown":    `{"version":1,"enabled":true,"extra":1}`,
		"duplicate":  `{"version":1,"enabled":true,"enabled":false}`,
		"trailing":   `{"version":1,"enabled":true} {}`,
		"version":    `{"version":2,"enabled":true}`,
		"missing":    `{"version":1}`,
		"wrong type": `{"version":1,"enabled":1}`,
		"null":       `{"version":1,"enabled":null}`,
		"secret":     `{"version":1,"enabled":"TOP_SECRET"}`,
		"oversize":   strings.Repeat(" ", intentDocumentMaxBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			isolateAgentTestHome(t)
			writeIntentFixture(t, content)
			if _, err := NewIntentStore().Desired(context.Background()); err == nil {
				t.Fatal("corrupt intent accepted")
			} else if strings.Contains(err.Error(), "TOP_SECRET") {
				t.Fatal("intent error leaked document content")
			}
		})
	}
}

func TestIntentDoesNotFollowSymlink(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("Windows symlink creation requires an elevated token")
	}
	isolateAgentTestHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "outside.json")
	if err := os.WriteFile(target, []byte(`{"version":1,"enabled":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, appdata.UsageAgentIntentPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := NewIntentStore().Desired(context.Background()); err == nil {
		t.Fatal("intent reader followed a symlink")
	}
}

func TestIntentControlLockDoesNotFollowSymlink(t *testing.T) {
	if os.PathSeparator == '\\' {
		t.Skip("Windows symlink creation requires an elevated token")
	}
	isolateAgentTestHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "outside.lock")
	if err := os.WriteFile(target, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, appdata.UsageAgentControlLockPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := NewIntentStore().Desired(context.Background()); err == nil {
		t.Fatal("intent control lock followed a symlink")
	}
	data, err := os.ReadFile(target)
	if err != nil || string(data) != "outside" {
		t.Fatalf("outside lock changed: data=%q err=%v", data, err)
	}
}

func TestSetDesiredPublishesBeforeReconcileFailure(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(map[bool]string{false: "disable", true: "enable"}[enabled], func(t *testing.T) {
			isolateAgentTestHome(t)
			platform := &fakePlatformInstaller{err: errors.New("registration failed")}
			cleaner := cleanupForTest(t, platform, new(cleanupOverlay))
			if err := cleaner.SetEnabled(context.Background(), enabled); err == nil {
				t.Fatal("registration failure hidden")
			}
			desired, err := NewIntentStore().Desired(context.Background())
			if err != nil || desired != enabled {
				t.Fatalf("desired=%v err=%v, want %v", desired, err, enabled)
			}
		})
	}
}

func TestIntentControlLockSerializesAcrossProcesses(t *testing.T) {
	home := isolateAgentTestHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	held := holdIntentControlLock(t)
	marker := filepath.Join(t.TempDir(), "started")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var output bytes.Buffer
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestIntentProcessHelper$")
	command.Env = append(os.Environ(),
		"HOME="+home, "USERPROFILE="+home,
		"CURSORHUB_INTENT_HELPER=1", "CURSORHUB_INTENT_MARKER="+marker,
	)
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		held.Release()
		t.Fatal(err)
	}
	waitForIntentMarker(t, marker)
	time.Sleep(50 * time.Millisecond)
	if _, err := os.Stat(appdata.UsageAgentIntentPath()); !errors.Is(err, os.ErrNotExist) {
		held.Release()
		t.Fatalf("helper crossed held control lock: %v", err)
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatalf("intent helper failed: %v\n%s", err, output.String())
	}
	desired, err := NewIntentStore().Desired(context.Background())
	if err != nil || desired {
		t.Fatalf("cross-process desired=%v err=%v", desired, err)
	}
}

func TestIntentControlLockHonorsContextCancellation(t *testing.T) {
	isolateAgentTestHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	held := holdIntentControlLock(t)
	defer held.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := NewIntentStore().SetDesired(ctx, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("SetDesired error = %v, want deadline exceeded", err)
	}
	if _, err := os.Stat(appdata.UsageAgentIntentPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled intent transaction published state: %v", err)
	}
}

func TestIntentProcessHelper(t *testing.T) {
	if os.Getenv("CURSORHUB_INTENT_HELPER") != "1" {
		return
	}
	if err := os.WriteFile(os.Getenv("CURSORHUB_INTENT_MARKER"), []byte("started"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := NewIntentStore().SetDesired(context.Background(), false); err != nil {
		t.Fatal(err)
	}
}

func holdIntentControlLock(t *testing.T) *filelock.Lock {
	t.Helper()
	relative, err := intentUsageRelative(appdata.UsageAgentControlLockPath())
	if err != nil {
		t.Fatal(err)
	}
	file, err := appdata.SecureOpenFile(relative, os.O_CREATE|os.O_RDWR, appdata.UsageFileMode())
	if err != nil {
		t.Fatal(err)
	}
	lock, lockErr := filelock.AcquireFileContext(context.Background(), file)
	closeErr := file.Close()
	if err := errors.Join(lockErr, closeErr); err != nil {
		t.Fatal(err)
	}
	return lock
}

func waitForIntentMarker(t *testing.T, marker string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("intent helper did not reach the held control lock")
}

func assertPrivateIntentFile(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("intent path is not regular: %s", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != appdata.UsageFileMode() {
		t.Fatalf("intent mode = %o, want %o", info.Mode().Perm(), appdata.UsageFileMode())
	}
}

func isolateAgentTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CURSORHUB_USAGE_TEST_HOME", home)
	return home
}

func writeIntentFixture(t *testing.T, content string) {
	t.Helper()
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appdata.UsageAgentIntentPath(), []byte(content), appdata.UsageFileMode()); err != nil {
		t.Fatal(err)
	}
}
