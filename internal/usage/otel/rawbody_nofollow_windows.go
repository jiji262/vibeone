//go:build windows

package otel

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const rawBodyShareMode = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

type rawBodyRoot struct {
	file *os.File
	path string
	info os.FileInfo
}

func openRawBodyRoot(path string) (*rawBodyRoot, error) {
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		return nil, fmt.Errorf("raw body root must be absolute")
	}
	file, err := openRawBodyVolume(clean)
	if err != nil {
		return nil, err
	}
	for _, component := range rawBodyWindowsComponents(clean) {
		next, openErr := openRawBodyAt(file, component, true)
		file.Close()
		if openErr != nil {
			return nil, openErr
		}
		file = next
	}
	info, err := checkedRawBodyHandle(file, true)
	if err != nil {
		file.Close()
		return nil, err
	}
	return &rawBodyRoot{file: file, path: clean, info: info}, nil
}

func openRawBodyVolume(path string) (*os.File, error) {
	volume := filepath.VolumeName(path)
	if volume == "" {
		return nil, fmt.Errorf("raw body root has no volume")
	}
	rootPath := volume + string(filepath.Separator)
	pointer, err := windows.UTF16PtrFromString(rootPath)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(pointer, windows.FILE_GENERIC_READ, rawBodyShareMode, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), rootPath)
	if _, err := checkedRawBodyHandle(file, true); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func rawBodyWindowsComponents(path string) []string {
	volume := filepath.VolumeName(path)
	rest := strings.TrimLeft(strings.TrimPrefix(path, volume), `\/`)
	return strings.FieldsFunc(rest, func(character rune) bool { return character == '\\' || character == '/' })
}

func openRawBodyAt(parent *os.File, name string, directory bool) (*os.File, error) {
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attributes := &windows.OBJECT_ATTRIBUTES{Length: uint32(unsafe.Sizeof(windows.OBJECT_ATTRIBUTES{})),
		RootDirectory: windows.Handle(parent.Fd()), ObjectName: objectName, Attributes: windows.OBJ_CASE_INSENSITIVE}
	options := uint32(windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_OPEN_REPARSE_POINT)
	if directory {
		options |= windows.FILE_DIRECTORY_FILE
	} else {
		options |= windows.FILE_NON_DIRECTORY_FILE | windows.FILE_SEQUENTIAL_ONLY
	}
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, windows.FILE_GENERIC_READ, attributes, &status, nil, 0,
		rawBodyShareMode, windows.FILE_OPEN, options, 0, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), name)
	if _, err := checkedRawBodyHandle(file, directory); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}

func checkedRawBodyHandle(file *os.File, directory bool) (os.FileInfo, error) {
	var data windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &data); err != nil {
		return nil, err
	}
	if data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, errRawBodySymlink
	}
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() != directory || (!directory && !info.Mode().IsRegular()) {
		return nil, errRawBodyNotRegular
	}
	return info, nil
}

func (root *rawBodyRoot) Close() error { return root.file.Close() }

func (root *rawBodyRoot) ReadDir() ([]os.DirEntry, error) {
	process := windows.CurrentProcess()
	var duplicate windows.Handle
	err := windows.DuplicateHandle(process, windows.Handle(root.file.Fd()), process, &duplicate, 0, false,
		windows.DUPLICATE_SAME_ACCESS)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(duplicate), root.path)
	defer file.Close()
	entries, err := file.ReadDir(-1)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, err
}

func (root *rawBodyRoot) OpenRegular(name string) (*os.File, os.FileInfo, error) {
	if name == "" || name != filepath.Base(name) {
		return nil, nil, errRawBodyNotRegular
	}
	file, err := openRawBodyAt(root.file, name, false)
	if err != nil {
		return nil, nil, err
	}
	info, err := checkedRawBodyHandle(file, false)
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}

func (root *rawBodyRoot) Revalidate() error {
	current, err := openRawBodyRoot(root.path)
	if err != nil {
		return changedOrIO(err)
	}
	defer current.Close()
	if !os.SameFile(root.info, current.info) {
		return errRawBodyChanged
	}
	return nil
}

func rawBodyFileIdentity(file *os.File) (string, error) {
	var data windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &data); err != nil {
		return "", err
	}
	identity := fmt.Sprintf("%d:%d:%d", data.VolumeSerialNumber, data.FileIndexHigh, data.FileIndexLow)
	return hashRawBodyIdentity(identity), nil
}
