//go:build windows

package appdata

import (
	"os"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestUsageNTDispositionDefersTruncationUntilValidation(t *testing.T) {
	if got := usageNTDisposition(os.O_RDWR | os.O_CREATE | os.O_TRUNC); got != windows.FILE_OPEN_IF {
		t.Fatalf("create+truncate disposition = %d, want FILE_OPEN_IF", got)
	}
	if got := usageNTDisposition(os.O_RDWR | os.O_CREATE | os.O_EXCL); got != windows.FILE_CREATE {
		t.Fatalf("exclusive create disposition = %d, want FILE_CREATE", got)
	}
}

func TestUsageRenameBufferAnchorsTargetDirectory(t *testing.T) {
	const targetParent windows.Handle = 42
	buffer, err := usageRenameBuffer(targetParent, "final.db")
	if err != nil {
		t.Fatal(err)
	}
	info := (*usageFileRenameInformation)(unsafe.Pointer(&buffer[0]))
	if info.RootDirectory != targetParent || info.ReplaceIfExists&windows.FILE_RENAME_REPLACE_IF_EXISTS == 0 {
		t.Fatalf("rename buffer = %#v", info)
	}
	if got := windows.UTF16ToString(info.fileNameSlice()); got != "final.db" {
		t.Fatalf("rename target = %q", got)
	}
}

func TestUsageDispositionBufferMarksHandleForDeletion(t *testing.T) {
	buffer := usageDeleteBuffer()
	if len(buffer) != 1 || buffer[0] != 1 {
		t.Fatalf("delete buffer = %v", buffer)
	}
}

func TestUsageLinkBufferAnchorsTargetWithoutReplace(t *testing.T) {
	const targetParent windows.Handle = 84
	buffer, err := usageLinkBuffer(targetParent, "ipc.token")
	if err != nil {
		t.Fatal(err)
	}
	info := (*usageFileRenameInformation)(unsafe.Pointer(&buffer[0]))
	if info.RootDirectory != targetParent || info.ReplaceIfExists != 0 {
		t.Fatalf("link buffer = %#v", info)
	}
}

func TestSecureUsagePartsRejectsAlternateDataStreams(t *testing.T) {
	if _, err := secureUsageParts(`tmp\file:stream`, false); err == nil {
		t.Fatal("secureUsageParts accepted an alternate data stream")
	}
}

func TestNormalizeUsageNTErrorPreservesFilesystemSemantics(t *testing.T) {
	for _, status := range []error{
		windows.STATUS_OBJECT_NAME_NOT_FOUND,
		windows.STATUS_OBJECT_PATH_NOT_FOUND,
		windows.STATUS_NO_SUCH_FILE,
	} {
		if err := normalizeUsageNTError(status); !os.IsNotExist(err) {
			t.Fatalf("normalized missing error = %v", err)
		}
	}
	if err := normalizeUsageNTError(windows.STATUS_OBJECT_NAME_COLLISION); !os.IsExist(err) {
		t.Fatalf("normalized collision error = %v", err)
	}
	if !usageNTNameExists(os.ErrExist) {
		t.Fatal("usageNTNameExists must recognize normalized os.ErrExist")
	}
}
