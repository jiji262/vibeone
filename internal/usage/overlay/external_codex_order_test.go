package overlay

import (
	"bytes"
	"os"
	"testing"
)

type fakeCodexTakeover struct {
	original []byte
}

func (takeover *fakeCodexTakeover) enable(manager *Manager, path string) error {
	return manager.ComposeExternal(Codex, func() error {
		current, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		takeover.original = bytes.Clone(current)
		updated := append(bytes.Clone(current), []byte("model_provider = \"relay\"\n")...)
		return AtomicWrite(path, updated)
	}, func() error { return nil })
}

func (takeover *fakeCodexTakeover) disable(manager *Manager, path string) error {
	return manager.ComposeExternal(Codex, func() error {
		return AtomicWrite(path, takeover.original)
	}, func() error { return nil })
}

func TestCodexUsageAndTakeoverToggleOrdersRestoreOriginal(t *testing.T) {
	for _, usageFirst := range []bool{true, false} {
		name := "takeover then usage"
		if usageFirst {
			name = "usage then takeover"
		}
		t.Run(name, func(t *testing.T) {
			manager, paths := newTestManager(t, nil)
			original := []byte("# exact comment\nmodel = \"gpt\"\n")
			writeTestFile(t, paths.CodexConfig, original)
			var takeover fakeCodexTakeover
			if usageFirst {
				mustEnable(t, manager, Codex)
			}
			if err := takeover.enable(manager, paths.CodexConfig); err != nil {
				t.Fatal(err)
			}
			assertCodexTakeoverSnapshotHasNoOverlay(t, takeover.original)
			if !usageFirst {
				mustEnable(t, manager, Codex)
			}
			if usageFirst {
				if err := manager.Disable(Codex); err != nil {
					t.Fatal(err)
				}
			}
			if err := takeover.disable(manager, paths.CodexConfig); err != nil {
				t.Fatal(err)
			}
			if !usageFirst {
				if err := manager.Disable(Codex); err != nil {
					t.Fatal(err)
				}
			}
			assertFileBytes(t, paths.CodexConfig, original)
		})
	}
}

func assertCodexTakeoverSnapshotHasNoOverlay(t *testing.T, data []byte) {
	t.Helper()
	if bytes.Contains(data, []byte("[otel]")) || bytes.Contains(data, []byte(testToken)) {
		t.Fatalf("takeover snapshot captured Codex OTel overlay: %s", data)
	}
}
