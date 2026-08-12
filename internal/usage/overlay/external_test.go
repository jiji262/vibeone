package overlay

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestComposeExternalReappliesOverlayAfterRelayRestore(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"KEEP":"yes"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)

	if err := manager.ComposeExternal(Claude, func() error {
		return AtomicWrite(paths.ClaudeSettings, original)
	}, func() error { return nil }); err != nil {
		t.Fatalf("compose external restore: %v", err)
	}
	assertClaudeOverlay(t, paths.ClaudeSettings, manager.options.RawBodyRoot)
	assertClaudeEnv(t, paths.ClaudeSettings, "KEEP", "yes")
}

func TestComposeExternalFailureDoesNotReapplyOrChangeManifest(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"KEEP":"yes"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)
	manifestBefore, _ := os.ReadFile(paths.ClaudeManifest)
	sentinel := errors.New("relay transaction failed")

	rolledBack := false
	err := manager.ComposeExternal(Claude, func() error {
		if writeErr := AtomicWrite(paths.ClaudeSettings, original); writeErr != nil {
			return writeErr
		}
		return sentinel
	}, func() error { rolledBack = true; return nil })
	if !errors.Is(err, sentinel) {
		t.Fatalf("compose error = %v", err)
	}
	if !rolledBack {
		t.Fatal("failed callback did not invoke rollback")
	}
	assertClaudeOverlay(t, paths.ClaudeSettings, manager.options.RawBodyRoot)
	manifestAfter, _ := os.ReadFile(paths.ClaudeManifest)
	if !bytes.Equal(manifestAfter, manifestBefore) {
		t.Fatal("failed callback changed overlay manifest")
	}
}

func TestComposeExternalReapplyFailureRestoresCallbackSnapshot(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"KEEP":"yes"}}`))
	mustEnable(t, manager, Claude)
	configBefore, _ := os.ReadFile(paths.ClaudeSettings)
	manifestBefore, _ := os.ReadFile(paths.ClaudeManifest)

	rolledBack := false
	err := manager.ComposeExternal(Claude, func() error {
		return AtomicWrite(paths.ClaudeSettings, []byte(`{"env":`))
	}, func() error { rolledBack = true; return nil })
	if err == nil {
		t.Fatal("invalid callback result should fail reapply")
	}
	if !rolledBack {
		t.Fatal("reapply failure did not invoke rollback")
	}
	assertFileBytes(t, paths.ClaudeSettings, configBefore)
	assertFileBytes(t, paths.ClaudeManifest, manifestBefore)
}

func TestComposeExternalReapplyFailureRollsBackExternalFiles(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{}}`))
	mustEnable(t, manager, Claude)
	sidecar := paths.ClaudeSettings + ".relay"
	writeTestFile(t, sidecar, []byte("before"))
	err := manager.ComposeExternal(Claude, func() error {
		if err := AtomicWrite(sidecar, []byte("after")); err != nil {
			return err
		}
		return AtomicWrite(paths.ClaudeSettings, []byte(`{"env":`))
	}, func() error {
		return AtomicWrite(sidecar, []byte("before"))
	})
	if err == nil {
		t.Fatal("invalid external transaction should fail")
	}
	assertFileBytes(t, sidecar, []byte("before"))
}

func TestComposeExternalPanicBecomesErrorAndReleasesLock(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)

	rolledBack := false
	err := manager.ComposeExternal(Claude, func() error { panic("relay panic") }, func() error { rolledBack = true; return nil })
	if err == nil || !strings.Contains(err.Error(), "relay callback panic") {
		t.Fatalf("panic error = %v", err)
	}
	if !rolledBack {
		t.Fatal("panic did not invoke rollback")
	}
	done := make(chan error, 1)
	go func() {
		done <- manager.ComposeExternal(Claude, func() error {
			return AtomicWrite(paths.ClaudeSettings, original)
		}, func() error { return nil })
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("second callback: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("panic leaked shared OS lock")
	}
}

func TestComposeMutationPanicBecomesErrorAndReleasesLock(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{}}`))
	err := manager.Compose(Claude, func([]byte) ([]byte, error) { panic("mutation panic") })
	if err == nil || !strings.Contains(err.Error(), "overlay operation panic") {
		t.Fatalf("panic error = %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- manager.Enable(Claude) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("operation after panic: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("mutation panic leaked shared OS lock")
	}
}

func TestConcurrentComposeExternalManagersDoNotLoseUpdates(t *testing.T) {
	managerA, paths := newTestManager(t, nil)
	managerB := newManagerForPaths(t, paths, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{}}`))
	mustEnable(t, managerA, Claude)
	var wait sync.WaitGroup
	wait.Add(2)

	managers := []*Manager{managerA, managerB}
	for index, entry := range []struct{ key, value string }{{"A", "one"}, {"B", "two"}} {
		manager := managers[index]
		entry := entry
		go func() {
			defer wait.Done()
			err := manager.ComposeExternal(Claude, func() error {
				current, readErr := os.ReadFile(paths.ClaudeSettings)
				if readErr != nil {
					return readErr
				}
				updated, updateErr := setClaudeEnv(entry.key, entry.value)(current)
				if updateErr != nil {
					return updateErr
				}
				return AtomicWrite(paths.ClaudeSettings, updated)
			}, func() error { return nil })
			if err != nil {
				t.Errorf("compose external: %v", err)
			}
		}()
	}
	wait.Wait()
	assertClaudeEnv(t, paths.ClaudeSettings, "A", "one")
	assertClaudeEnv(t, paths.ClaudeSettings, "B", "two")
}

func TestDisableRetryKeepsAlreadyRestoredOriginalBytes(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte("{\n \"env\": { \"KEEP\" : \"yes\" }, \"hooks\": {}\n}\n")
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)
	// Simulate a crash after restoring config but before deleting the manifest.
	if err := AtomicWrite(paths.ClaudeSettings, original); err != nil {
		t.Fatal(err)
	}
	if err := manager.Disable(Claude); err != nil {
		t.Fatal(err)
	}
	assertFileBytes(t, paths.ClaudeSettings, original)
}
