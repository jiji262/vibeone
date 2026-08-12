package overlay

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJournalReconcilesTornEnableToOriginalState(t *testing.T) {
	var crashed bool
	manager, paths := newTestManager(t, nil)
	manager.casError = func(path string) error {
		if crashed {
			return errors.New("simulated crash")
		}
		if path == paths.ClaudeManifest {
			crashed = true
			return errors.New("simulated crash")
		}
		return nil
	}
	original := []byte(`{"env":{"KEEP":"yes"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	if err := manager.Enable(Claude); err == nil {
		t.Fatal("torn enable should fail")
	}
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("durable journal missing: %v", err)
	}

	recovered := newManagerForPaths(t, paths, nil)
	enabled, err := recovered.IsEnabled(Claude)
	if err != nil || enabled {
		t.Fatalf("reconciled enabled=%v err=%v", enabled, err)
	}
	assertFileBytes(t, paths.ClaudeSettings, original)
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); !os.IsNotExist(err) {
		t.Fatalf("journal remained after reconcile: %v", err)
	}
}

func TestJournalReconcileDoesNotOverwriteExternalEdit(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{"KEEP":"yes"}}`))
	crashed := false
	manager.casError = func(path string) error {
		if crashed {
			return errors.New("simulated crash")
		}
		if path == paths.ClaudeManifest {
			crashed = true
			return errors.New("simulated crash")
		}
		return nil
	}
	if err := manager.Enable(Claude); err == nil {
		t.Fatal("torn enable should fail")
	}
	external := []byte(`{"env":{"USER_EDIT":"keep"}}`)
	if err := AtomicWrite(paths.ClaudeSettings, external); err != nil {
		t.Fatal(err)
	}
	recovered := newManagerForPaths(t, paths, nil)
	if _, err := recovered.IsEnabled(Claude); err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("reconcile error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, external)
}

func TestStateTransactionReportsPrimaryAndRollbackErrors(t *testing.T) {
	primary := errors.New("manifest write failed")
	rollback := errors.New("config rollback failed")
	manager, paths := newTestManager(t, nil)
	writeTestFile(t, paths.ClaudeSettings, []byte(`{"env":{}}`))
	configWrites := 0
	manager.casError = func(path string) error {
		switch path {
		case paths.ClaudeManifest:
			return primary
		case paths.ClaudeSettings:
			configWrites++
			if configWrites > 1 {
				return rollback
			}
		}
		return nil
	}
	err := manager.Enable(Claude)
	if !errors.Is(err, primary) || !errors.Is(err, rollback) {
		t.Fatalf("transaction error = %v", err)
	}
}

func TestMalformedJournalBlocksMutationWithoutConfigWrite(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	writeTestFile(t, paths.ClaudeManifest+".journal", []byte(`{"broken":`))
	err := manager.Enable(Claude)
	if err == nil || !strings.Contains(err.Error(), "journal") {
		t.Fatalf("enable error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, original)
}

func TestCommittedJournalDetectsExternalEditBeforeRemoval(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"KEEP":"yes"}}`)
	external := []byte(`{"env":{"EXTERNAL":"keep"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	manager.write = func(path string, data []byte) error {
		if path == paths.ClaudeManifest+".journal" && bytes.Contains(data, []byte(`"committed": true`)) {
			if err := AtomicWrite(paths.ClaudeSettings, external); err != nil {
				return err
			}
		}
		return AtomicWrite(path, data)
	}

	err := manager.Enable(Claude)
	if err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("enable error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, external)
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("drift journal missing: %v", err)
	}
}

func TestCommitCASDoesNotOverwriteExternalConfigEdit(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"KEEP":"yes"}}`)
	external := []byte(`{"env":{"EXTERNAL":"keep"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	injected := false
	manager.beforeCAS = func(path string) {
		if path != paths.ClaudeSettings || injected {
			return
		}
		injected = true
		if err := AtomicWrite(path, external); err != nil {
			t.Fatalf("external edit: %v", err)
		}
	}

	err := manager.Enable(Claude)
	if err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("enable error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, external)
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("drift journal missing: %v", err)
	}
}

func TestCommitCASStagesBeforeWriterWindow(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"KEEP":"yes"}}`)
	external := []byte(`{"env":{"EXTERNAL":"keep"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	writerCalled := false
	manager.write = func(path string, data []byte) error {
		if path == paths.ClaudeSettings {
			writerCalled = true
		}
		return AtomicWrite(path, data)
	}
	manager.beforeCAS = func(path string) {
		if path == paths.ClaudeSettings {
			if err := AtomicWrite(path, external); err != nil {
				t.Fatalf("external edit: %v", err)
			}
		}
	}

	err := manager.Enable(Claude)
	if err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("enable error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, external)
	if writerCalled {
		t.Fatal("CAS replacement used the unstaged target writer")
	}
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("drift journal missing: %v", err)
	}
}

func TestSnapshotNameVerificationDetectsRename(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, []byte(`{"old":true}`))
	file, err := openOverlayFile(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := file.Stat()
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	replacement := path + ".replacement"
	writeTestFile(t, replacement, []byte(`{"external":true}`))
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	if err := verifySnapshotName(path, info); err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("rename verification error = %v", err)
	}
	assertFileBytes(t, path, []byte(`{"external":true}`))
}

func TestManifestDriftRollsBackConfigWithoutOverwritingExternalManifest(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"KEEP":"yes"}}`)
	externalManifest := []byte(`{"external":"keep"}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	injected := false
	manager.beforeCAS = func(path string) {
		if path == paths.ClaudeManifest && !injected {
			injected = true
			if err := AtomicWrite(path, externalManifest); err != nil {
				t.Fatalf("external manifest edit: %v", err)
			}
		}
	}

	err := manager.Enable(Claude)
	if err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("enable error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, original)
	assertFileBytes(t, paths.ClaudeManifest, externalManifest)
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("drift journal missing: %v", err)
	}
}

func TestConfigDriftDuringManifestCASRestoresUneditedManifest(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	original := []byte(`{"env":{"KEEP":"yes"}}`)
	external := []byte(`{"env":{"EXTERNAL":"keep"}}`)
	writeTestFile(t, paths.ClaudeSettings, original)
	injected := false
	manager.beforeCAS = func(path string) {
		if path != paths.ClaudeManifest || injected {
			return
		}
		injected = true
		if err := AtomicWrite(paths.ClaudeSettings, external); err != nil {
			t.Fatalf("external config edit: %v", err)
		}
	}

	err := manager.Enable(Claude)
	if err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("enable error = %v", err)
	}
	assertFileBytes(t, paths.ClaudeSettings, external)
	if _, err := os.Stat(paths.ClaudeManifest); !os.IsNotExist(err) {
		t.Fatalf("manifest was not rolled back: %v", err)
	}
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("drift journal missing: %v", err)
	}
}

func TestCommittedJournalDoesNotRollForwardExternallyRestoredFile(t *testing.T) {
	manager, paths := newTestManager(t, nil)
	config := []byte(`{"env":{"KEEP":"yes"}}`)
	manifestAfter := []byte(`{"version":3,"source":"claude","active":false}`)
	writeTestFile(t, paths.ClaudeSettings, config)
	journal := &stateJournal{
		Version: journalVersion, Source: Claude, Committed: true,
		ConfigBefore:  fileSnapshot{Exists: true, Data: config},
		ConfigAfter:   fileSnapshot{Exists: true, Data: config},
		ManifestAfter: fileSnapshot{Exists: true, Data: manifestAfter},
	}
	encoded, err := encodeJournal(journal)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, paths.ClaudeManifest+".journal", encoded)

	if _, err := manager.IsEnabled(Claude); err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("reconcile error = %v", err)
	}
	if _, err := os.Stat(paths.ClaudeManifest); !os.IsNotExist(err) {
		t.Fatalf("external manifest restore was overwritten: %v", err)
	}
	if _, err := os.Stat(paths.ClaudeManifest + ".journal"); err != nil {
		t.Fatalf("committed drift journal missing: %v", err)
	}
}
