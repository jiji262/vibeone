//go:build windows

package otel

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestClaudeRawBodyRejectsWindowsAncestorJunction(t *testing.T) {
	base := newRawBodyTestRoot(t)
	actualParent := filepath.Join(base, "actual")
	actualRoot := filepath.Join(actualParent, "raw")
	if err := os.MkdirAll(actualRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRawBody(t, actualRoot, "outside")
	alias := filepath.Join(base, "alias")
	createRawBodyJunction(t, alias, actualParent)
	assertRawBodyRootRejected(t, filepath.Join(alias, "raw"))
}

func TestClaudeRawBodyRejectsWindowsRootJunction(t *testing.T) {
	base, actual := newRawBodyTestRoot(t), newRawBodyTestRoot(t)
	alias := filepath.Join(base, "raw-link")
	createRawBodyJunction(t, alias, actual)
	assertRawBodyRootRejected(t, alias)
}

func createRawBodyJunction(t *testing.T, link, target string) {
	t.Helper()
	if output, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("junction unavailable: %v: %s", err, output)
	}
}

func assertRawBodyRootRejected(t *testing.T, root string) {
	t.Helper()
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	watcher := newTestWatcher(t, root, sink, cursors, nil)
	if err := watcher.Poll(context.Background()); err == nil {
		t.Fatal("reparse point root accepted")
	}
	assertNoCapture(t, sink, cursors)
}
