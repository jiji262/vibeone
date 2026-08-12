//go:build !windows

package otel

import (
	"os"
	"testing"

	"cursor/internal/appdata"
)

func TestLoadOrCreateLocalTokenRejectsSymbolicLink(t *testing.T) {
	setOTelTokenTestHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir() + "/outside-token"
	if err := os.WriteFile(target, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, appdata.UsageOTelTokenPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreateLocalToken(); err == nil {
		t.Fatal("symbolic token file accepted")
	}
}
