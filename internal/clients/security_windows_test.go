//go:build windows

package clients

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClientTemporaryDACLAllowsCurrentSIDOnly(t *testing.T) {
	sddl := clientCurrentUserSDDL("S-1-5-21-1234")
	if sddl != "D:P(A;;GA;;;S-1-5-21-1234)" || strings.Contains(sddl, "WD") || strings.Contains(sddl, "BU") {
		t.Fatalf("client DACL is not current-user only: %s", sddl)
	}
}

func TestAtomicWriteRejectsWindowsAncestorSwap(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "config")
	held := filepath.Join(root, "config-held")
	writeWindowsClientFixture(t, filepath.Join(parent, "settings.json"), "before")

	opened := make(chan struct{})
	resume := make(chan struct{})
	previousHook := clientPathMutationHook
	clientPathMutationHook = func(stage string) {
		if stage == "parent-opened" {
			close(opened)
			<-resume
		}
	}
	defer func() { clientPathMutationHook = previousHook }()
	done := make(chan error, 1)
	go func() { done <- atomicWrite(filepath.Join(parent, "settings.json"), []byte("after")) }()
	<-opened
	if err := os.Rename(parent, held); err != nil {
		t.Fatal(err)
	}
	writeWindowsClientFixture(t, filepath.Join(parent, "settings.json"), "replacement")
	close(resume)
	if err := <-done; err == nil {
		t.Fatal("handle-relative write accepted an ancestor swap")
	}
	assertWindowsFixture(t, filepath.Join(held, "settings.json"), "before")
	assertWindowsFixture(t, filepath.Join(parent, "settings.json"), "replacement")
}

func assertWindowsFixture(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != want {
		t.Fatalf("%s = %q, want %q", path, data, want)
	}
}
