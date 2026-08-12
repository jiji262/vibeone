package overlay

import (
	"bytes"
	"os"
	"testing"
)

func TestReadOriginalConfigUsesManifestWhileOverlayActive(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"OTEL_LOGS_EXPORTER":"otlp"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	mustEnable(t, manager, Claude)

	snapshot, err := manager.ReadOriginalConfig(Claude)
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Exists || !bytes.Equal(snapshot.Data, original) {
		t.Fatalf("original config = %#v", snapshot)
	}
	snapshot.Data[0] = 'X'
	again, err := manager.ReadOriginalConfig(Claude)
	if err != nil || !bytes.Equal(again.Data, original) {
		t.Fatalf("original config was aliased: %#v, err=%v", again, err)
	}
	live, _ := os.ReadFile(paths.ClaudeSettings)
	if bytes.Equal(live, original) {
		t.Fatal("test did not install the overlay")
	}
}

func TestReadOriginalConfigUsesLiveConfigWhenInactive(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	live := []byte("model = \"gpt\"\n")
	writeTestFile(t, paths.CodexConfig, live)

	snapshot, err := manager.ReadOriginalConfig(Codex)
	if err != nil {
		t.Fatal(err)
	}
	if !snapshot.Exists || !bytes.Equal(snapshot.Data, live) {
		t.Fatalf("live config = %#v", snapshot)
	}
}

func TestReadOriginalConfigPreservesMissingOriginalWhileActive(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	mustEnable(t, manager, Claude)

	snapshot, err := manager.ReadOriginalConfig(Claude)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Exists || len(snapshot.Data) != 0 {
		t.Fatalf("missing original config = %#v", snapshot)
	}
	if _, err := os.Stat(paths.ClaudeSettings); err != nil {
		t.Fatalf("active overlay was not installed: %v", err)
	}
}

func TestReadOriginalConfigRejectsUnknownSource(t *testing.T) {
	manager, _ := newTestManager(t, nil)
	if _, err := manager.ReadOriginalConfig(Source("other")); err == nil {
		t.Fatal("unknown source accepted")
	}
}
