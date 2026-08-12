package overlay

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"
)

type fakeTakeover struct {
	original []byte
}

func (takeover *fakeTakeover) enable(manager *Manager, path string) error {
	return manager.ComposeExternal(Claude, func() error {
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		takeover.original = bytes.Clone(current)
		updated, err := setClaudeEnv("TAKEOVER", "on")(current)
		if err != nil {
			return err
		}
		return AtomicWrite(path, updated)
	}, func() error { return nil })
}

func (takeover *fakeTakeover) disable(manager *Manager, path string) error {
	return manager.ComposeExternal(Claude, func() error {
		return AtomicWrite(path, takeover.original)
	}, func() error { return nil })
}

func TestUsageAndTakeoverToggleOrdersRestoreOriginal(t *testing.T) {
	t.Run("usage then takeover", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		original := []byte(`{"env":{"KEEP":"yes"}}`)
		writeTestFile(t, paths.ClaudeSettings, original)
		var takeover fakeTakeover
		mustEnable(t, manager, Claude)
		if err := takeover.enable(manager, paths.ClaudeSettings); err != nil {
			t.Fatal(err)
		}
		assertTakeoverSnapshotHasNoOverlay(t, takeover.original)
		state, err := manager.loadManifest(Claude)
		if err != nil || !bytes.Contains(state.OriginalBytes, []byte(`"TAKEOVER": "on"`)) {
			t.Fatalf("active base was not advanced: state=%+v err=%v", state, err)
		}
		if err := manager.Disable(Claude); err != nil {
			t.Fatal(err)
		}
		assertClaudeEnv(t, paths.ClaudeSettings, "TAKEOVER", "on")
		if err := takeover.disable(manager, paths.ClaudeSettings); err != nil {
			t.Fatal(err)
		}
		assertFileBytes(t, paths.ClaudeSettings, original)
	})

	t.Run("takeover then usage", func(t *testing.T) {
		manager, paths := newTestManager(t, nil)
		original := []byte(`{"env":{"KEEP":"yes"}}`)
		writeTestFile(t, paths.ClaudeSettings, original)
		var takeover fakeTakeover
		if err := takeover.enable(manager, paths.ClaudeSettings); err != nil {
			t.Fatal(err)
		}
		mustEnable(t, manager, Claude)
		if err := takeover.disable(manager, paths.ClaudeSettings); err != nil {
			t.Fatal(err)
		}
		assertClaudeOverlay(t, paths.ClaudeSettings, manager.options.RawBodyRoot)
		if err := manager.Disable(Claude); err != nil {
			t.Fatal(err)
		}
		assertFileBytes(t, paths.ClaudeSettings, original)
	})
}

func TestComposeExternalActiveCallbackUsesBaseAndFailureRollsBack(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"KEEP":"yes"}}`))
	mustEnable(t, manager, Claude)
	configBefore, _ := os.ReadFile(paths.ClaudeSettings)
	manifestBefore, _ := os.ReadFile(paths.ClaudeManifest)
	sidecar := paths.ClaudeSettings + ".relay"
	writeTestFile(t, sidecar, []byte("before"))
	sentinel := errors.New("takeover failed")
	sawOverlay := false

	err := manager.ComposeExternal(Claude, func() error {
		current, readErr := os.ReadFile(paths.ClaudeSettings)
		if readErr != nil {
			return readErr
		}
		sawOverlay = bytes.Contains(current, []byte("CLAUDE_CODE_ENABLE_TELEMETRY"))
		if writeErr := AtomicWrite(sidecar, []byte("after")); writeErr != nil {
			return writeErr
		}
		return sentinel
	}, func() error { return AtomicWrite(sidecar, []byte("before")) })
	if !errors.Is(err, sentinel) {
		t.Fatalf("compose error = %v", err)
	}
	if sawOverlay {
		t.Fatal("active external callback observed owned OTel layer")
	}
	assertFileBytes(t, paths.ClaudeSettings, configBefore)
	assertFileBytes(t, paths.ClaudeManifest, manifestBefore)
	assertFileBytes(t, sidecar, []byte("before"))
}

func TestComposeCASDoesNotOverwriteEditDuringMutation(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"KEEP":"yes"}}`))
	mustEnable(t, manager, Claude)
	external := []byte(`{"env":{"EXTERNAL":"keep"}}`)
	err := manager.Compose(Claude, func(current []byte) ([]byte, error) {
		if writeErr := AtomicWrite(paths.ClaudeSettings, external); writeErr != nil {
			return nil, writeErr
		}
		return setClaudeEnv("TAKEOVER", "on")(current)
	})
	if err == nil {
		t.Fatal("concurrent external edit was accepted")
	}
	assertFileBytes(t, paths.ClaudeSettings, external)
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("drift journal missing: %v", err)
	}
}

func TestComposeExternalCASDriftPreservesEditAndJournal(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"KEEP":"yes"}}`))
	mustEnable(t, manager, Claude)
	external := []byte(`{"env":{"EXTERNAL":"keep"}}`)
	configCAS := 0
	manager.beforeCAS = func(path string) {
		if path != paths.ClaudeSettings {
			return
		}
		configCAS++
		if configCAS == 2 {
			if err := AtomicWrite(path, external); err != nil {
				t.Fatalf("external edit: %v", err)
			}
		}
	}
	rolledBack := false
	err := manager.ComposeExternal(Claude, func() error {
		current, readErr := os.ReadFile(paths.ClaudeSettings)
		if readErr != nil {
			return readErr
		}
		updated, updateErr := setClaudeEnv("TAKEOVER", "on")(current)
		if updateErr != nil {
			return updateErr
		}
		return AtomicWrite(paths.ClaudeSettings, updated)
	}, func() error { rolledBack = true; return nil })
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("journal drift")) {
		t.Fatalf("compose error = %v", err)
	}
	if rolledBack {
		t.Fatal("CAS drift invoked callback rollback")
	}
	assertFileBytes(t, paths.ClaudeSettings, external)
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("drift journal missing: %v", err)
	}
}

func TestComposeExternalRollbackDoesNotOverwriteEditAfterFailure(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"KEEP":"yes"}}`))
	mustEnable(t, manager, Claude)
	external := []byte(`{"env":{"EXTERNAL":"keep"}}`)
	sentinel := errors.New("takeover failed")
	err := manager.ComposeExternal(Claude, func() error {
		return sentinel
	}, func() error {
		return AtomicWrite(paths.ClaudeSettings, external)
	})
	if !errors.Is(err, sentinel) || !bytes.Contains([]byte(err.Error()), []byte("journal drift")) {
		t.Fatalf("compose error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, external)
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("drift journal missing: %v", err)
	}
}

func TestComposeExternalRollbackMayAtomicallyRestorePeeledBase(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"KEEP":"yes"}}`))
	mustEnable(t, manager, Claude)
	configBefore, _ := os.ReadFile(paths.ClaudeSettings)
	manifestBefore, _ := os.ReadFile(paths.ClaudeManifest)
	var peeled []byte
	sentinel := errors.New("takeover failed")
	err := manager.ComposeExternal(Claude, func() error {
		current, readErr := os.ReadFile(paths.ClaudeSettings)
		if readErr != nil {
			return readErr
		}
		peeled = bytes.Clone(current)
		updated, updateErr := setClaudeEnv("TAKEOVER", "on")(current)
		if updateErr != nil {
			return updateErr
		}
		if writeErr := AtomicWrite(paths.ClaudeSettings, updated); writeErr != nil {
			return writeErr
		}
		return sentinel
	}, func() error { return AtomicWrite(paths.ClaudeSettings, peeled) })
	if !errors.Is(err, sentinel) || bytes.Contains([]byte(err.Error()), []byte("journal drift")) {
		t.Fatalf("compose error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, configBefore)
	assertFileBytes(t, paths.ClaudeManifest, manifestBefore)
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); !os.IsNotExist(err) {
		t.Fatalf("successful rollback left journal: %v", err)
	}
}

func TestSuspendedExternalBaseResumesOverlayAfterRestart(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"KEEP":"yes"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)
	stateBytes, _ := os.ReadFile(paths.ClaudeManifest)
	var state map[string]any
	if err := json.Unmarshal(stateBytes, &state); err != nil {
		t.Fatal(err)
	}
	state["suspended"] = true
	suspended, _ := json.MarshalIndent(state, "", "  ")
	suspended = append(suspended, '\n')
	if err := AtomicWrite(paths.ClaudeSettings, original); err != nil {
		t.Fatal(err)
	}
	if err := AtomicWrite(paths.ClaudeManifest, suspended); err != nil {
		t.Fatal(err)
	}

	restarted := newManagerForPaths(t, paths, nil)
	enabled, err := restarted.IsEnabled(Claude)
	if err != nil || !enabled {
		t.Fatalf("enabled=%v err=%v", enabled, err)
	}
	assertClaudeOverlay(t, paths.ClaudeSettings, restarted.options.RawBodyRoot)
	resumed, err := os.ReadFile(paths.ClaudeManifest)
	if err != nil || bytes.Contains(resumed, []byte(`"suspended": true`)) {
		t.Fatalf("resumed manifest=%s err=%v", resumed, err)
	}
}

func assertTakeoverSnapshotHasNoOverlay(t *testing.T, data []byte) {
	t.Helper()
	if bytes.Contains(data, []byte("CLAUDE_CODE_ENABLE_TELEMETRY")) || bytes.Contains(data, []byte(testClaudeToken)) {
		t.Fatalf("takeover snapshot captured OTel overlay: %s", data)
	}
}
