package clients

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
)

var clientPathMutationHook = func(string) {}

func atomicWrite(path string, data []byte) error {
	if relative, ok := usageRelativePath(path); ok {
		return atomicWriteUsage(relative, data)
	}
	return atomicWriteConfig(path, data)
}

func atomicWriteUsage(relative string, data []byte) error {
	directory := filepath.Dir(relative)
	temporary, temporaryRelative, err := appdata.SecureCreateTemp(directory, ".cursorhub-client")
	if err != nil {
		return fmt.Errorf("创建安全临时文件失败: %w", err)
	}
	defer func() { _ = appdata.SecureRemove(temporaryRelative) }()
	if err := writeAndSync(temporary, data); err != nil {
		return err
	}
	if err := appdata.FinalizeUsageAtomic(temporaryRelative, relative); err != nil {
		return fmt.Errorf("安全替换客户端文件失败: %w", err)
	}
	return nil
}

func writeAndSync(file *os.File, data []byte) error {
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func readFileNoFollow(path string) ([]byte, error) {
	var (
		file *os.File
		err  error
	)
	if relative, ok := usageRelativePath(path); ok {
		file, err = appdata.SecureOpenFile(relative, os.O_RDONLY, appdata.UsageFileMode())
	} else {
		file, err = openConfigNoFollow(path)
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

func removeFileNoFollow(path string) error {
	var err error
	if relative, ok := usageRelativePath(path); ok {
		err = appdata.SecureRemove(relative)
	} else {
		err = removeConfigNoFollow(path)
	}
	if errors.Is(err, os.ErrNotExist) {
		return os.ErrNotExist
	}
	return err
}

func regularFileExistsNoFollow(path string) bool {
	file, err := openConfigNoFollow(path)
	if err != nil {
		return false
	}
	return file.Close() == nil
}

func usageRelativePath(path string) (string, bool) {
	root, err := filepath.Abs(appdata.UsageDataRootPath())
	if err != nil {
		return "", false
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(absolute))
	if err != nil || relative == "." || relative == ".." || filepath.IsAbs(relative) ||
		strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", false
	}
	return relative, true
}
