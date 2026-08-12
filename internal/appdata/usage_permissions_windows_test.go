//go:build windows

package appdata

import (
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestUsageDACLInheritsToFilesAndDirectories(t *testing.T) {
	sddl := usageDACLSDDL("S-1-5-21-1")
	if !strings.Contains(sddl, "OICI") || !strings.Contains(sddl, "GA;;;S-1-5-21-1") {
		t.Fatalf("DACL must inherit to child files and directories: %s", sddl)
	}
}

func TestUsageReparsePointIsRejectedBeforeDACL(t *testing.T) {
	openOriginal, attributesOriginal, closeOriginal := openUsagePathHandle, getUsageHandleAttributes, closeUsageHandle
	defer func() {
		openUsagePathHandle, getUsageHandleAttributes, closeUsageHandle = openOriginal, attributesOriginal, closeOriginal
	}()
	openUsagePathHandle = func(string) (windows.Handle, error) { return 1, nil }
	getUsageHandleAttributes = func(windows.Handle) (uint32, error) { return windows.FILE_ATTRIBUTE_REPARSE_POINT, nil }
	closeUsageHandle = func(windows.Handle) error { return nil }
	if err := rejectUsageReparseAncestors(filepath.Join(UsageBlobsRootPath(), "ab", "blob.gz")); err == nil {
		t.Fatal("usage reparse point must be rejected")
	}
}

func TestUsagePathAncestorsIncludeBlobShard(t *testing.T) {
	ancestors, err := usagePathAncestors(filepath.Join(UsageBlobsRootPath(), "ab", "blob.gz"))
	if err != nil {
		t.Fatal(err)
	}
	paths := strings.Join(ancestors, "\n")
	for _, want := range []string{UsageBlobsRootPath(), filepath.Join(UsageBlobsRootPath(), "ab")} {
		if !strings.Contains(paths, want) {
			t.Fatalf("missing usage ancestor %s in %s", want, paths)
		}
	}
}

func TestUsagePathAncestorsRejectEscape(t *testing.T) {
	if _, err := usagePathAncestors(filepath.Join(filepath.Dir(RootDir()), "outside")); err == nil {
		t.Fatal("usage path escaping RootDir must be rejected")
	}
}

func TestUsageFinalPathMustRemainUnderUsageRoot(t *testing.T) {
	if usagePathWithinRoot(UsageDataRootPath(), filepath.Join(UsageDataRootPath(), "blobs", "ab")) == false {
		t.Fatal("usage child must remain inside usage root")
	}
	if usagePathWithinRoot(UsageDataRootPath(), filepath.Join(filepath.Dir(UsageDataRootPath()), "outside")) {
		t.Fatal("outside path must be rejected")
	}
}
