//go:build !windows

package appdata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSecureUsageMutationsRejectReplacedLeaf(t *testing.T) {
	tests := []struct {
		name string
		run  func(string) error
	}{
		{name: "finalize", run: func(source string) error {
			return FinalizeUsageAtomic(source, filepath.Join("tmp", "final"))
		}},
		{name: "publish", run: func(source string) error {
			return PublishUsageAtomicNoReplace(source, filepath.Join("tmp", "published"))
		}},
		{name: "remove", run: SecureRemove},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assertReplacedUsageLeafRejected(t, test.name, test.run)
		})
	}
}

func assertReplacedUsageLeafRejected(t *testing.T, operation string, run func(string) error) {
	t.Helper()
	setUsageTestHome(t)
	if err := EnsureUsageSubdir("tmp"); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join("tmp", "source")
	writeSecureUsageFixture(t, source, "original")
	absolute := filepath.Join(UsageDataRootPath(), source)
	originalHook := usageMutationHook
	usageMutationHook = func(name string) {
		if name != operation {
			return
		}
		if err := os.Rename(absolute, absolute+".old"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(absolute, []byte("replacement"), UsageFileMode()); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { usageMutationHook = originalHook }()
	if err := run(source); err == nil {
		t.Fatal("mutation accepted a replaced source leaf")
	}
	content, err := os.ReadFile(absolute)
	if err != nil || string(content) != "replacement" {
		t.Fatalf("replacement leaf changed: %q, %v", content, err)
	}
}
