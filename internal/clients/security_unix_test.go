//go:build !windows

package clients

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicWriteRejectsSymlinkTargetAndParent(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.json")
	writeFixture(t, target, `{"secret":"kept"}`)
	link := filepath.Join(root, "settings.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(link, []byte(`{"changed":true}`)); err == nil {
		t.Fatal("atomicWrite accepted a symlink target")
	}
	assertFixtureBytes(t, target, []byte(`{"secret":"kept"}`))

	realParent := filepath.Join(root, "real-parent")
	if err := os.Mkdir(realParent, 0o700); err != nil {
		t.Fatal(err)
	}
	linkedParent := filepath.Join(root, "linked-parent")
	if err := os.Symlink(realParent, linkedParent); err != nil {
		t.Fatal(err)
	}
	if err := atomicWrite(filepath.Join(linkedParent, "config.toml"), []byte("changed")); err == nil {
		t.Fatal("atomicWrite accepted a symlink parent")
	}
	if _, err := os.Stat(filepath.Join(realParent, "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("atomicWrite wrote through symlink parent: %v", err)
	}
}

func TestRollbackRejectsSymlinkInsteadOfOverwritingTarget(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.json")
	writeFixture(t, target, `{"secret":"kept"}`)
	link := filepath.Join(root, "settings.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	err := restoreSnapshots([]fileSnapshot{{path: link, content: []byte(`{"rollback":true}`)}})
	if err == nil {
		t.Fatal("rollback accepted a symlink target")
	}
	assertFixtureBytes(t, target, []byte(`{"secret":"kept"}`))
}

func TestStrictConfigReadRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target.json")
	writeFixture(t, target, `{"keep":true}`)
	link := filepath.Join(root, "settings.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readJSONObjectStrict(link); err == nil {
		t.Fatal("strict config read followed a symlink")
	}
}

func TestAtomicWriteUsesHeldParentAcrossAncestorSwap(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "config")
	outside := filepath.Join(root, "outside")
	writeFixture(t, filepath.Join(parent, "settings.json"), "before")
	writeFixture(t, filepath.Join(outside, "settings.json"), "outside")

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
	held := filepath.Join(root, "config-held")
	if err := os.Rename(parent, held); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, parent); err != nil {
		t.Fatal(err)
	}
	close(resume)
	if err := <-done; err == nil {
		t.Fatal("handle-relative write accepted an ancestor swap")
	}
	assertFixtureBytes(t, filepath.Join(held, "settings.json"), []byte("before"))
	assertFixtureBytes(t, filepath.Join(outside, "settings.json"), []byte("outside"))
}

func writeFixture(t *testing.T, path, value string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertFixtureBytes(t *testing.T, path string, expected []byte) {
	t.Helper()
	actual, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(actual) != string(expected) {
		t.Fatalf("%s = %q, want %q", path, actual, expected)
	}
}
