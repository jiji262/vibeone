package overlay

import (
	"bytes"
	"testing"
)

func TestReadOriginalConfigRejectsOversizeLiveConfig(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	oversize := bytes.Repeat([]byte{'x'}, OriginalExporterConfigLimit+1)
	writeTestFile(t, paths.ClaudeSettings, oversize)

	if _, err := manager.ReadOriginalConfig(Claude); err == nil {
		t.Fatal("oversize live original exporter config accepted")
	}
}

func TestReadOriginalConfigRejectsOversizeManifestOriginal(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := append([]byte(`{"padding":"`), bytes.Repeat([]byte{'x'}, OriginalExporterConfigLimit)...)
	original = append(original, []byte(`"}`)...)
	encoded, err := encodeManifest(newManifest(Claude, fileSnapshot{Exists: true, Data: original}, nil))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, paths.ClaudeManifest, encoded)

	if _, err = manager.ReadOriginalConfig(Claude); err == nil {
		t.Fatal("oversize manifest original exporter config accepted")
	}
}

func TestDecodeCodexOriginalExportersRejectsOversizeInput(t *testing.T) {
	oversize := bytes.Repeat([]byte{' '}, OriginalExporterConfigLimit+1)
	if _, err := DecodeCodexOriginalExporters(oversize); err == nil {
		t.Fatal("oversize Codex exporter config accepted")
	}
}

func TestReadOriginalConfigRoundTripsNearLimitManifest(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	payload := bytes.Repeat([]byte{'x'}, OriginalExporterConfigLimit-(1<<10))
	original := append([]byte(`{"padding":"`), payload...)
	original = append(original, []byte(`"}`)...)
	writeTestFile(t, paths.ClaudeSettings, original)

	mustEnable(t, manager, Claude)
	snapshot, err := manager.ReadOriginalConfig(Claude)
	if err != nil || !snapshot.Exists || !bytes.Equal(snapshot.Data, original) {
		t.Fatalf("near-limit original read: exists=%t size=%d err=%v", snapshot.Exists, len(snapshot.Data), err)
	}
	if err := manager.Disable(Claude); err != nil {
		t.Fatalf("disable near-limit overlay: %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, original)
}
