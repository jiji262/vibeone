//go:build windows

package appdata

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestEnsureAssistantHomeRejectsRootJunctionWithoutOutsideWrites(t *testing.T) {
	setUsageTestHome(t)
	external := t.TempDir()
	if err := createUsageTestJunction(RootDir(), external); err != nil {
		t.Skipf("junction creation unavailable: %v", err)
	}

	if err := ensureAssistantLayout(); err == nil {
		t.Fatal("assistant root junction must be rejected")
	}
	if _, err := os.Stat(filepath.Join(external, "data")); !os.IsNotExist(err) {
		t.Fatalf("usage bootstrap wrote through root junction: %v", err)
	}
}

func TestEnsureAssistantHomeRejectsUsageAncestorJunctions(t *testing.T) {
	tests := []struct {
		name    string
		prepare func() error
		outside string
	}{
		{name: "data", prepare: func() error { return os.Mkdir(RootDir(), 0o755) }, outside: "usage"},
		{name: "usage", prepare: func() error { return os.MkdirAll(DataRootPath(), 0o755) }, outside: "blobs"},
		{name: "blobs", prepare: func() error { return os.MkdirAll(UsageDataRootPath(), 0o700) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			setUsageTestHome(t)
			if err := test.prepare(); err != nil {
				t.Fatal(err)
			}
			external := t.TempDir()
			link := map[string]string{"data": DataRootPath(), "usage": UsageDataRootPath(), "blobs": UsageBlobsRootPath()}[test.name]
			if err := createUsageTestJunction(link, external); err != nil {
				t.Skipf("junction creation unavailable: %v", err)
			}
			if err := ensureAssistantLayout(); err == nil {
				t.Fatal("usage ancestor junction must be rejected")
			}
			if test.outside != "" {
				if _, err := os.Stat(filepath.Join(external, test.outside)); !os.IsNotExist(err) {
					t.Fatalf("usage bootstrap wrote through junction: %v", err)
				}
			}
		})
	}
}

func createUsageTestJunction(link, target string) error {
	output, err := exec.Command("cmd.exe", "/c", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		return &usageJunctionError{err: err, output: string(output)}
	}
	return nil
}

type usageJunctionError struct {
	err    error
	output string
}

func (err *usageJunctionError) Error() string { return err.err.Error() + ": " + err.output }
