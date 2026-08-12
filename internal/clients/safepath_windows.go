//go:build windows

package clients

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

const clientTempAttempts = 32

func atomicWriteConfig(path string, data []byte) error {
	parent, name, err := openSafeParent(path, true)
	if err != nil {
		return fmt.Errorf("准备客户端配置目录失败: %w", err)
	}
	defer windows.CloseHandle(parent)
	clientPathMutationHook("parent-opened")
	if err := verifyRegularChild(parent, name, true); err != nil {
		return err
	}
	temporary, temporaryName, err := createTempAt(parent)
	if err != nil {
		return fmt.Errorf("创建客户端配置临时文件失败: %w", err)
	}
	defer removeChildIfPresent(parent, temporaryName)
	if err := writeClientTemporary(temporary, data); err != nil {
		return err
	}
	if err := verifyParentUnchanged(path, parent); err != nil {
		return err
	}
	if err := renameClientHandle(windows.Handle(temporary.Fd()), parent, name); err != nil {
		_ = temporary.Close()
		return fmt.Errorf("原子替换 %s 失败: %w", path, err)
	}
	return temporary.Close()
}

func verifyParentUnchanged(path string, held windows.Handle) error {
	current, _, err := openSafeParent(path, false)
	if err != nil {
		return fmt.Errorf("客户端配置父目录已变化: %w", err)
	}
	defer windows.CloseHandle(current)
	var heldInfo, currentInfo windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(held, &heldInfo); err != nil {
		return err
	}
	if err := windows.GetFileInformationByHandle(current, &currentInfo); err != nil {
		return err
	}
	if heldInfo.VolumeSerialNumber != currentInfo.VolumeSerialNumber ||
		heldInfo.FileIndexHigh != currentInfo.FileIndexHigh || heldInfo.FileIndexLow != currentInfo.FileIndexLow {
		return fmt.Errorf("客户端配置父目录在写入期间被替换")
	}
	return nil
}

func writeClientTemporary(file *os.File, data []byte) error {
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return nil
}

func openConfigNoFollow(path string) (*os.File, error) {
	parent, name, err := openSafeParent(path, false)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(parent)
	handle, err := ntOpenClientFile(parent, name, windows.FILE_OPEN, windows.FILE_GENERIC_READ)
	if err != nil {
		return nil, normalizeClientNTNotExist(err)
	}
	return os.NewFile(uintptr(handle), filepath.Base(path)), nil
}

func removeConfigNoFollow(path string) error {
	parent, name, err := openSafeParent(path, false)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(parent)
	handle, err := ntOpenClientFile(parent, name, windows.FILE_OPEN, windows.DELETE|windows.FILE_GENERIC_WRITE)
	if err != nil {
		return normalizeClientNTNotExist(err)
	}
	defer windows.CloseHandle(handle)
	return deleteClientHandle(handle)
}

func openSafeParent(path string, create bool) (windows.Handle, string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return 0, "", err
	}
	anchor := safePathAnchor(absolute)
	current, err := openClientAnchor(anchor)
	if err != nil {
		return 0, "", err
	}
	parts, err := relativeParts(anchor, filepath.Dir(absolute))
	if err != nil {
		windows.CloseHandle(current)
		return 0, "", err
	}
	for _, part := range parts {
		next, openErr := ntOpenClientDirectory(current, part, create)
		windows.CloseHandle(current)
		if openErr != nil {
			return 0, "", normalizeClientNTNotExist(openErr)
		}
		current = next
	}
	return current, filepath.Base(absolute), nil
}

func createTempAt(parent windows.Handle) (*os.File, string, error) {
	for range clientTempAttempts {
		buffer := make([]byte, 8)
		if _, err := rand.Read(buffer); err != nil {
			return nil, "", err
		}
		name := ".cursorhub-client-" + hex.EncodeToString(buffer)
		handle, err := ntOpenClientFile(parent, name, windows.FILE_CREATE,
			windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE|windows.DELETE|windows.WRITE_DAC)
		if isClientNTExists(err) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		if err := applyClientCurrentUserDACL(handle); err != nil {
			windows.CloseHandle(handle)
			return nil, "", err
		}
		return os.NewFile(uintptr(handle), name), name, nil
	}
	return nil, "", fmt.Errorf("客户端配置临时文件名已耗尽")
}

func verifyRegularChild(parent windows.Handle, name string, missingOK bool) error {
	handle, err := ntOpenClientFile(parent, name, windows.FILE_OPEN, windows.FILE_GENERIC_READ)
	if missingOK && isClientNTNotExist(err) {
		return nil
	}
	if err != nil {
		return normalizeClientNTNotExist(err)
	}
	return windows.CloseHandle(handle)
}

func removeChildIfPresent(parent windows.Handle, name string) {
	handle, err := ntOpenClientFile(parent, name, windows.FILE_OPEN, windows.DELETE|windows.FILE_GENERIC_WRITE)
	if err != nil {
		return
	}
	_ = deleteClientHandle(handle)
	_ = windows.CloseHandle(handle)
}

func relativeParts(anchor, directory string) ([]string, error) {
	relative, err := filepath.Rel(anchor, directory)
	if err != nil || relative == ".." || filepath.IsAbs(relative) ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return nil, fmt.Errorf("客户端配置路径逃逸可信锚点")
	}
	if relative == "." {
		return nil, nil
	}
	return strings.Split(relative, string(filepath.Separator)), nil
}

func safePathAnchor(path string) string {
	for _, candidate := range []string{userHome(), os.TempDir()} {
		if insidePath(candidate, path) {
			return filepath.Clean(candidate)
		}
	}
	return filepath.VolumeName(path) + string(filepath.Separator)
}

func userHome() string { home, _ := os.UserHomeDir(); return home }

func insidePath(root, path string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err == nil && relative != ".." && !filepath.IsAbs(relative) &&
		!strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
