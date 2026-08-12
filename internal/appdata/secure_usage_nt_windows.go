//go:build windows

package appdata

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type usageFileRenameInformation struct {
	ReplaceIfExists uint32
	RootDirectory   windows.Handle
	FileNameLength  uint32
	FileName        [1]uint16
}

type usageNTChildOptions struct {
	Parent         windows.Handle
	Name           string
	Access         uint32
	Disposition    uint32
	Kind           uint32
	ValidationRoot string
	OwnerOnly      bool
}

func (info *usageFileRenameInformation) fileNameSlice() []uint16 {
	length := int(info.FileNameLength / 2)
	return (*[windows.MAX_LONG_PATH]uint16)(unsafe.Pointer(&info.FileName[0]))[:length:length]
}

func usageNTDisposition(flag int) uint32 {
	if flag&os.O_CREATE == 0 {
		return windows.FILE_OPEN
	}
	if flag&os.O_EXCL != 0 {
		return windows.FILE_CREATE
	}
	return windows.FILE_OPEN_IF
}

func usageRenameBuffer(targetParent windows.Handle, name string) ([]byte, error) {
	encoded, err := windows.UTF16FromString(name)
	if err != nil {
		return nil, err
	}
	nameLength := (len(encoded) - 1) * 2
	var sample usageFileRenameInformation
	buffer := make([]byte, int(unsafe.Offsetof(sample.FileName))+nameLength)
	info := (*usageFileRenameInformation)(unsafe.Pointer(&buffer[0]))
	info.ReplaceIfExists = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.RootDirectory = targetParent
	info.FileNameLength = uint32(nameLength)
	copy(info.fileNameSlice(), encoded[:len(encoded)-1])
	return buffer, nil
}

func usageLinkBuffer(targetParent windows.Handle, name string) ([]byte, error) {
	buffer, err := usageRenameBuffer(targetParent, name)
	if err != nil {
		return nil, err
	}
	info := (*usageFileRenameInformation)(unsafe.Pointer(&buffer[0]))
	info.ReplaceIfExists = 0
	return buffer, nil
}

func usageDeleteBuffer() []byte { return []byte{1} }

func secureUsageRootHandle() (windows.Handle, error) {
	path := UsageDataRootPath()
	handle, err := openUsageDirectoryHandle(path)
	if err != nil {
		return 0, err
	}
	if err := validateSecureUsageHandle(handle, path); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func secureUsageParts(relativePath string, allowRoot bool) ([]string, error) {
	if _, err := secureUsageWindowsPath(relativePath, allowRoot); err != nil {
		return nil, err
	}
	if relativePath == "." {
		return nil, nil
	}
	parts := strings.Split(relativePath, string(filepath.Separator))
	for _, part := range parts {
		if part == "" || strings.ContainsAny(part, `<>:"|?*`) || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") {
			return nil, fmt.Errorf("invalid usage path component %q", part)
		}
	}
	return parts, nil
}

func secureUsageDirectoryHandle(relativeDir string) (windows.Handle, error) {
	parts, err := secureUsageParts(relativeDir, true)
	if err != nil {
		return 0, err
	}
	current, err := secureUsageRootHandle()
	if err != nil {
		return 0, err
	}
	for _, part := range parts {
		next, openErr := ntOpenUsageDirectory(current, part, false)
		windows.CloseHandle(current)
		if openErr != nil {
			return 0, openErr
		}
		current = next
	}
	return current, nil
}

func secureUsageParentHandle(relativePath string) (windows.Handle, string, error) {
	parts, err := secureUsageParts(relativePath, false)
	if err != nil {
		return 0, "", err
	}
	parent := "."
	if len(parts) > 1 {
		parent = filepath.Join(parts[:len(parts)-1]...)
	}
	handle, err := secureUsageDirectoryHandle(parent)
	if err != nil {
		return 0, "", err
	}
	return handle, parts[len(parts)-1], nil
}

func ntOpenUsageDirectory(parent windows.Handle, name string, create bool) (windows.Handle, error) {
	disposition := uint32(windows.FILE_OPEN)
	if create {
		disposition = windows.FILE_OPEN_IF
	}
	access := uint32(windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.READ_CONTROL | windows.WRITE_DAC)
	return ntOpenUsageChild(usageNTChildOptions{
		Parent: parent, Name: name, Access: access,
		Disposition: disposition, Kind: windows.FILE_DIRECTORY_FILE,
		ValidationRoot: UsageDataRootPath(), OwnerOnly: true,
	})
}

func ntOpenUsageFile(parent windows.Handle, name string, flag int) (windows.Handle, error) {
	access := uint32(windows.FILE_GENERIC_READ | windows.READ_CONTROL | windows.WRITE_DAC | windows.DELETE)
	if flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0 {
		access |= windows.FILE_GENERIC_WRITE
	}
	handle, err := ntOpenUsageChild(usageNTChildOptions{
		Parent: parent, Name: name, Access: access,
		Disposition: usageNTDisposition(flag), Kind: windows.FILE_NON_DIRECTORY_FILE,
		ValidationRoot: UsageDataRootPath(), OwnerOnly: true,
	})
	if err != nil {
		return 0, err
	}
	if flag&os.O_TRUNC != 0 {
		if err := windows.SetEndOfFile(handle); err != nil {
			windows.CloseHandle(handle)
			return 0, err
		}
	}
	if flag&os.O_APPEND != 0 {
		if _, err := windows.SetFilePointer(handle, 0, nil, windows.FILE_END); err != nil {
			windows.CloseHandle(handle)
			return 0, err
		}
	}
	return handle, nil
}

func ntOpenUsageChild(options usageNTChildOptions) (windows.Handle, error) {
	if options.Name == "" || options.Name == "." || options.Name == ".." || strings.ContainsAny(options.Name, `/\`) {
		return 0, fmt.Errorf("invalid usage child name %q", options.Name)
	}
	objectName, err := windows.NewNTUnicodeString(options.Name)
	if err != nil {
		return 0, err
	}
	attributes := windows.OBJECT_ATTRIBUTES{
		Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})), RootDirectory: options.Parent,
		ObjectName: objectName, Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	var status windows.IO_STATUS_BLOCK
	var allocation int64
	var handle windows.Handle
	fileAttributes := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if options.Kind == windows.FILE_DIRECTORY_FILE {
		fileAttributes = windows.FILE_ATTRIBUTE_DIRECTORY
	}
	err = windows.NtCreateFile(&handle, options.Access, &attributes, &status, &allocation, fileAttributes,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, options.Disposition,
		options.Kind|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return 0, normalizeUsageNTError(err)
	}
	if err := validateUsageNTChild(handle, options); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func validateUsageNTChild(handle windows.Handle, options usageNTChildOptions) error {
	attributes, err := usageHandleAttributes(handle)
	if err != nil {
		return err
	}
	if attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fmt.Errorf("usage path is a reparse point: %s", options.Name)
	}
	finalPath, err := usageFinalPath(handle)
	if err != nil {
		return err
	}
	if !usagePathWithinRoot(options.ValidationRoot, finalPath) {
		return fmt.Errorf("usage path resolves outside trusted root: %s", options.Name)
	}
	if options.OwnerOnly {
		return applyUsageDACL(handle)
	}
	return nil
}

func normalizeUsageNTError(err error) error {
	switch err {
	case windows.STATUS_OBJECT_NAME_NOT_FOUND, windows.STATUS_OBJECT_PATH_NOT_FOUND, windows.STATUS_NO_SUCH_FILE:
		return os.ErrNotExist
	case windows.STATUS_OBJECT_NAME_COLLISION:
		return os.ErrExist
	default:
		return err
	}
}

func usageNTNameExists(err error) bool {
	return errors.Is(err, os.ErrExist) || err == windows.STATUS_OBJECT_NAME_COLLISION || errors.Is(err, windows.STATUS_OBJECT_NAME_COLLISION)
}

func renameUsageHandle(source, targetParent windows.Handle, targetName string) error {
	buffer, err := usageRenameBuffer(targetParent, targetName)
	if err != nil {
		return err
	}
	var status windows.IO_STATUS_BLOCK
	return normalizeUsageNTError(windows.NtSetInformationFile(source, &status, &buffer[0], uint32(len(buffer)), windows.FileRenameInformation))
}

func renameUsageHandleNoReplace(source, targetParent windows.Handle, targetName string) error {
	buffer, err := usageLinkBuffer(targetParent, targetName)
	if err != nil {
		return err
	}
	var status windows.IO_STATUS_BLOCK
	err = windows.NtSetInformationFile(source, &status, &buffer[0], uint32(len(buffer)), windows.FileRenameInformation)
	return normalizeUsageNTError(err)
}

func linkUsageHandle(source, targetParent windows.Handle, targetName string) error {
	buffer, err := usageLinkBuffer(targetParent, targetName)
	if err != nil {
		return err
	}
	var status windows.IO_STATUS_BLOCK
	return normalizeUsageNTError(windows.NtSetInformationFile(source, &status, &buffer[0], uint32(len(buffer)), windows.FileLinkInformation))
}

func deleteUsageHandle(handle windows.Handle) error {
	buffer := usageDeleteBuffer()
	var status windows.IO_STATUS_BLOCK
	if err := windows.NtSetInformationFile(handle, &status, &buffer[0], uint32(len(buffer)), windows.FileDispositionInformation); err != nil {
		return fmt.Errorf("mark usage file for deletion: %w", err)
	}
	return nil
}
