package cursor

import (
	"fmt"
	"os"
	"path/filepath"
)

// writeSettingsFileAtomic 以临时文件 + rename 的方式原子写入 Cursor 配置。
//
// 每次写入使用独立的临时文件，不与其他进程或编辑器共用临时路径。
func writeSettingsFileAtomic(settingsPath string, encoded []byte) error {
	tempFile, err := os.CreateTemp(filepath.Dir(settingsPath), filepath.Base(settingsPath)+".*.tmp")
	if err != nil {
		return fmt.Errorf("写入 Grok Build 配置临时文件失败: %w", err)
	}
	tempPath := tempFile.Name()
	cleanup := func(cause error) error {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("写入 Grok Build 配置临时文件失败: %w", cause)
	}
	if _, err := tempFile.Write(encoded); err != nil {
		return cleanup(err)
	}
	// 新文件按 Cursor 默认权限创建，既有文件不放宽读写权限。
	mode, err := settingsFileMode(settingsPath)
	if err != nil {
		return cleanup(err)
	}
	if err := tempFile.Chmod(mode); err != nil {
		return cleanup(err)
	}
	if err := tempFile.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("写入 Grok Build 配置临时文件失败: %w", err)
	}
	if err := os.Rename(tempPath, settingsPath); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("保存 Grok Build 配置失败: %w", err)
	}
	return nil
}

func settingsFileMode(path string) (os.FileMode, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return 0o644, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o200 == 0 {
		return 0, fmt.Errorf("Grok Build 设置不是可写普通文件，已保留原状")
	}
	return info.Mode().Perm(), nil
}
