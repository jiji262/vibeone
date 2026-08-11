package cursor

import (
	"fmt"
	"os"
	"path/filepath"
)

// writeSettingsFileAtomic 以临时文件 + rename 的方式原子写入 Cursor 配置。
//
// 临时文件名必须唯一：注入（WriteUserProxySettings）与清理（ClearUserProxySettings）
// 是两条独立的写路径，自动启动与手动启动并发时会同时进入。共用固定的
// settings.json.tmp 会让先完成的一方把临时文件 rename 走，后完成的一方
// 必然拿到 ENOENT，进而触发调用侧的回滚停服。
func writeSettingsFileAtomic(settingsPath string, encoded []byte) error {
	tempFile, err := os.CreateTemp(filepath.Dir(settingsPath), filepath.Base(settingsPath)+".*.tmp")
	if err != nil {
		return fmt.Errorf("写入 Cursor 配置临时文件失败: %w", err)
	}
	tempPath := tempFile.Name()
	cleanup := func(cause error) error {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("写入 Cursor 配置临时文件失败: %w", cause)
	}
	if _, err := tempFile.Write(encoded); err != nil {
		return cleanup(err)
	}
	// os.CreateTemp 建出来是 0600，Cursor 侧沿用 0644，这里显式对齐。
	if err := tempFile.Chmod(0o644); err != nil {
		return cleanup(err)
	}
	if err := tempFile.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("写入 Cursor 配置临时文件失败: %w", err)
	}
	if err := os.Rename(tempPath, settingsPath); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("保存 Cursor 配置失败: %w", err)
	}
	return nil
}
