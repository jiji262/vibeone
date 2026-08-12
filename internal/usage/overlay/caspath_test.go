package overlay

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCASClaimsVerifiedEntryBeforeReplacing(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "config.json")
	replacement := filepath.Join(directory, "external.json")
	original := []byte(`{"original":true}`)
	external := []byte(`{"external":"keep"}`)
	writeTestFile(t, path, original)
	writeTestFile(t, replacement, external)
	live, err := snapshotPath(path)
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{}
	manager.afterCAS = func(string) {
		if err := os.Rename(replacement, path); err != nil {
			t.Fatalf("external rename: %v", err)
		}
	}
	err = manager.replaceSnapshotCAS(snapshotCASRequest{
		path: path, live: live, target: fileSnapshot{Exists: true, Data: []byte(`{"target":true}`)}, alternate: live,
	})
	if err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("CAS error = %v", err)
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Equal(got, external) {
		t.Fatalf("external edit lost: got=%s err=%v", got, readErr)
	}
}

func TestCASInstallsWithNoReplaceWhenExpectedMissing(t *testing.T) {
	directory := t.TempDir()
	path := filepath.Join(directory, "manifest.json")
	replacement := filepath.Join(directory, "external.json")
	external := []byte(`{"external":"keep"}`)
	writeTestFile(t, replacement, external)
	live, err := snapshotPath(path)
	if err != nil {
		t.Fatal(err)
	}
	manager := &Manager{}
	manager.afterCAS = func(string) {
		if err := os.Rename(replacement, path); err != nil {
			t.Fatalf("external rename: %v", err)
		}
	}
	err = manager.replaceSnapshotCAS(snapshotCASRequest{
		path: path, live: live, target: fileSnapshot{Exists: true, Data: []byte(`{"target":true}`)}, alternate: live,
	})
	if err == nil || !strings.Contains(err.Error(), "journal drift") {
		t.Fatalf("CAS error = %v", err)
	}
	got, readErr := os.ReadFile(path)
	if readErr != nil || !bytes.Equal(got, external) {
		t.Fatalf("external create lost: got=%s err=%v", got, readErr)
	}
}
