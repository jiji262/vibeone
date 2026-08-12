//go:build !windows

package clients

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const clientTempAttempts = 32

func atomicWriteConfig(path string, data []byte) error {
	parent, name, err := openSafeParent(path, true)
	if err != nil {
		return fmt.Errorf("准备客户端配置目录失败: %w", err)
	}
	defer unix.Close(parent)
	clientPathMutationHook("parent-opened")
	if err := verifyRegularAt(parent, name, true); err != nil {
		return err
	}
	temporary, temporaryName, err := createTempAt(parent)
	if err != nil {
		return fmt.Errorf("创建客户端配置临时文件失败: %w", err)
	}
	defer func() { _ = unix.Unlinkat(parent, temporaryName, 0) }()
	if err := writeAndSync(temporary, data); err != nil {
		return err
	}
	if err := verifyParentUnchanged(path, parent); err != nil {
		return err
	}
	if err := unix.Renameat(parent, temporaryName, parent, name); err != nil {
		return fmt.Errorf("原子替换 %s 失败: %w", path, err)
	}
	return unix.Fsync(parent)
}

func verifyParentUnchanged(path string, held int) error {
	current, _, err := openSafeParent(path, false)
	if err != nil {
		return fmt.Errorf("客户端配置父目录已变化: %w", err)
	}
	defer unix.Close(current)
	var heldStat, currentStat unix.Stat_t
	if err := unix.Fstat(held, &heldStat); err != nil {
		return err
	}
	if err := unix.Fstat(current, &currentStat); err != nil {
		return err
	}
	if heldStat.Dev != currentStat.Dev || heldStat.Ino != currentStat.Ino {
		return fmt.Errorf("客户端配置父目录在写入期间被替换")
	}
	return nil
}

func openConfigNoFollow(path string) (*os.File, error) {
	parent, name, err := openSafeParent(path, false)
	if err != nil {
		return nil, err
	}
	defer unix.Close(parent)
	fd, err := unix.Openat(parent, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if err := verifyRegularFD(fd); err != nil {
		unix.Close(fd)
		return nil, err
	}
	return os.NewFile(uintptr(fd), filepath.Base(path)), nil
}

func removeConfigNoFollow(path string) error {
	parent, name, err := openSafeParent(path, false)
	if err != nil {
		return err
	}
	defer unix.Close(parent)
	if err := verifyRegularAt(parent, name, false); err != nil {
		return err
	}
	if err := unix.Unlinkat(parent, name, 0); err != nil {
		return err
	}
	return unix.Fsync(parent)
}

func openSafeParent(path string, create bool) (int, string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return -1, "", err
	}
	anchor := safePathAnchor(absolute)
	fd, err := unix.Open(anchor, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, "", err
	}
	parts, err := relativeParts(anchor, filepath.Dir(absolute))
	if err != nil {
		unix.Close(fd)
		return -1, "", err
	}
	for _, part := range parts {
		next, openErr := openDirectoryAt(fd, part, create)
		unix.Close(fd)
		if openErr != nil {
			return -1, "", openErr
		}
		fd = next
	}
	return fd, filepath.Base(absolute), nil
}

func openDirectoryAt(parent int, name string, create bool) (int, error) {
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_NOFOLLOW
	fd, err := unix.Openat(parent, name, flags, 0)
	if err == unix.ENOENT && create {
		if err = unix.Mkdirat(parent, name, 0o700); err != nil && err != unix.EEXIST {
			return -1, err
		}
		fd, err = unix.Openat(parent, name, flags, 0)
	}
	return fd, err
}

func createTempAt(parent int) (*os.File, string, error) {
	for range clientTempAttempts {
		buffer := make([]byte, 8)
		if _, err := rand.Read(buffer); err != nil {
			return nil, "", err
		}
		name := ".cursorhub-client-" + hex.EncodeToString(buffer)
		fd, err := unix.Openat(parent, name, unix.O_RDWR|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
		if err == unix.EEXIST {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		return os.NewFile(uintptr(fd), name), name, nil
	}
	return nil, "", fmt.Errorf("客户端配置临时文件名已耗尽")
}

func verifyRegularAt(parent int, name string, missingOK bool) error {
	var stat unix.Stat_t
	err := unix.Fstatat(parent, name, &stat, unix.AT_SYMLINK_NOFOLLOW)
	if err == unix.ENOENT && missingOK {
		return nil
	}
	if err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("客户端配置不是 no-follow 普通文件")
	}
	return nil
}

func verifyRegularFD(fd int) error {
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return fmt.Errorf("客户端配置不是普通文件")
	}
	return nil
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

func userHome() string {
	home, _ := os.UserHomeDir()
	return home
}

func insidePath(root, path string) bool {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(path))
	return err == nil && relative != ".." && !filepath.IsAbs(relative) &&
		!strings.HasPrefix(relative, ".."+string(filepath.Separator))
}
