package overlay

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestReconcileRestoresClaimWhenTargetWasNotInstalled(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	before := fileSnapshot{Exists: true, Data: []byte(`{"before":true}`)}
	after := fileSnapshot{Exists: true, Data: []byte(`{"after":true}`)}
	writeTestFile(t, paths.ClaudeSettings, before.Data)
	writeClaimJournal(t, paths.ClaudeManifest+".journal", before, after)
	claim := claimPathFor(paths.ClaudeSettings)
	if err := os.Rename(paths.ClaudeSettings, claim); err != nil {
		t.Fatal(err)
	}
	if err := manager.reconcile(Claude); err != nil {
		t.Fatalf("reconcile claimed before-image: %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, before.Data)
}

func TestReconcileRemovesClaimBeforeRollingBackInstalledTarget(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	before := fileSnapshot{Exists: true, Data: []byte(`{"before":true}`)}
	after := fileSnapshot{Exists: true, Data: []byte(`{"after":true}`)}
	writeTestFile(t, paths.ClaudeSettings, after.Data)
	claim := claimPathFor(paths.ClaudeSettings)
	writeTestFile(t, claim, before.Data)
	writeClaimJournal(t, paths.ClaudeManifest+".journal", before, after)
	if err := manager.reconcile(Claude); err != nil {
		t.Fatalf("reconcile installed target: %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, before.Data)
	if _, err := os.Stat(claim); !os.IsNotExist(err) {
		t.Fatalf("claim remains: %v", err)
	}
}

func TestCommittedReconcileCleansDurableClaim(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	before := fileSnapshot{Exists: true, Data: []byte(`{"before":true}`)}
	after := fileSnapshot{Exists: true, Data: []byte(`{"after":true}`)}
	writeTestFile(t, paths.ClaudeSettings, after.Data)
	claim := claimPathFor(paths.ClaudeSettings)
	writeTestFile(t, claim, before.Data)
	journal := &stateJournal{Version: journalVersion, Source: Claude, Committed: true,
		ConfigBefore: before, ConfigAfter: after}
	data, err := encodeJournal(journal)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, paths.ClaudeManifest+".journal", data)
	if err := manager.reconcile(Claude); err != nil {
		t.Fatalf("reconcile committed target: %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, after.Data)
	if _, err := os.Stat(claim); !os.IsNotExist(err) {
		t.Fatalf("claim remains: %v", err)
	}
}

func claimPathFor(path string) string {
	return filepath.Join(filepath.Dir(path), casClaimName(filepath.Base(path)))
}

func writeClaimJournal(t *testing.T, path string, before, after fileSnapshot) {
	t.Helper()
	journal := &stateJournal{Version: journalVersion, Source: Claude, ConfigBefore: before, ConfigAfter: after}
	data, err := encodeJournal(journal)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, bytes.Clone(data))
}
