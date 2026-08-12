package overlay

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadManifestRejectsFileOverManifestLimit(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	state := newConflictManifest(Claude, []string{
		strings.Repeat("x", overlayManifestReadLimit),
	})
	encoded, err := encodeManifest(state)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(encoded)) <= overlayManifestReadLimit {
		t.Fatalf("test manifest size = %d", len(encoded))
	}
	writeTestFile(t, paths.ClaudeManifest, encoded)

	if _, err := manager.loadManifest(Claude); err == nil {
		t.Fatal("oversize overlay manifest accepted")
	}
}

func TestEnableRejectsExternalConfigOverOriginalLimit(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	payload := bytes.Repeat([]byte{'x'}, overlayConfigReadLimit)
	config := append([]byte(`{"padding":"`), payload...)
	config = append(config, []byte(`"}`)...)
	writeTestFile(t, paths.ClaudeSettings, config)

	if err := manager.Enable(Claude); err == nil {
		t.Fatal("oversize external config accepted")
	}
	assertFileBytes(t, paths.ClaudeSettings, config)
}

func TestReconcileRejectsSparseJournalOverTransactionLimit(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	path := paths.ClaudeManifest + ".journal"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Truncate(overlayTransactionReadLimit + 1); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}

	if err := manager.reconcile(Claude); err == nil {
		t.Fatal("oversize transaction journal accepted")
	}
}

func TestWriteJournalPreflightRejectsOversizeState(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	shared := bytes.Repeat([]byte{'x'}, overlayManifestReadLimit)
	snapshot := fileSnapshot{Exists: true, Data: shared}
	journal := &stateJournal{Version: journalVersion, Source: Claude,
		ConfigBefore: snapshot, ManifestBefore: snapshot,
		ConfigAfter: snapshot, ManifestAfter: snapshot}

	if err := manager.writeJournal(Claude, journal); err == nil {
		t.Fatal("oversize transaction journal encoded")
	}
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); !os.IsNotExist(err) {
		t.Fatalf("oversize journal was written: %v", err)
	}
}

func TestBoundedReadObservesContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	reader := &cancelingReader{cancel: cancel, data: bytes.Repeat([]byte{'x'}, 1024)}

	bounds := overlayReadBounds{size: int64(len(reader.data)), limit: int64(len(reader.data))}
	_, err := readOverlayBounded(ctx, reader, bounds)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("bounded read error = %v", err)
	}
}

func TestNearLimitActiveComposeJournalReconciles(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	payload := bytes.Repeat([]byte{'x'}, overlayConfigReadLimit-(32<<10))
	original := append([]byte(`{"padding":"`), payload...)
	original = append(original, []byte(`","env":{}}`)...)
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)

	configCAS := 0
	manager.casError = func(path string) error {
		if path != paths.ClaudeSettings {
			return nil
		}
		configCAS++
		if configCAS > 1 {
			return errors.New("simulated rollback crash")
		}
		return nil
	}
	manager.write = func(path string, data []byte) error {
		if path == paths.ClaudeManifest+".journal" && bytes.Contains(data, []byte(`"committed": true`)) {
			return errors.New("simulated committed-journal crash")
		}
		return AtomicWrite(path, data)
	}
	if err := manager.Compose(Claude, setClaudeEnv("EXTERNAL_EDIT", "temporary")); err == nil {
		t.Fatal("torn near-limit compose succeeded")
	}
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("near-limit recovery journal missing: %v", err)
	}

	recovered := newManagerForPaths(t, paths, nil)
	enabled, err := recovered.IsEnabled(Claude)
	if err != nil || !enabled {
		t.Fatalf("reconcile near-limit overlay: enabled=%t err=%v", enabled, err)
	}
	if err := recovered.Disable(Claude); err != nil {
		t.Fatal(err)
	}
	assertFileBytes(t, paths.ClaudeSettings, original)
}

type cancelingReader struct {
	cancel context.CancelFunc
	data   []byte
}

func (reader *cancelingReader) Read(target []byte) (int, error) {
	if len(reader.data) == 0 {
		return 0, nil
	}
	target[0] = reader.data[0]
	reader.data = reader.data[1:]
	reader.cancel()
	return 1, nil
}
