package clients

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"cursor/internal/logger"
)

// atomicWrite 同目录临时文件 + rename 原子替换。失败语义:rename 是最后一步,
// 之前任何环节失败都不会触碰目标文件——双文件回滚逻辑依赖这一保证。
// Go 的 os.Rename 在 Windows 上自带 replace-existing 语义,无需先删目标。
func atomicWrite(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("创建目录 %s 失败: %w", dir, err)
	}
	tmp := filepath.Join(dir, fmt.Sprintf("%s.tmp.%d", filepath.Base(path), time.Now().UnixNano()))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("写入临时文件失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("原子替换 %s 失败: %w", path, err)
	}
	return nil
}

// backupFile 写盘前把现有文件拷进备份目录。尽力而为:备份失败只记日志,
// 绝不阻塞主写入流程(少一份历史记录不影响正确性)。
func backupFile(path string, tag string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return // 文件不存在(首次写入)或读不了,都无备份可做
	}
	dir := backupsDirPath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		logger.Errorf("创建备份目录失败 dir=%s err=%v", dir, err)
		return
	}
	dest := filepath.Join(dir, fmt.Sprintf("%s-%d.bak", tag, time.Now().UnixNano()))
	if err := os.WriteFile(dest, data, 0o600); err != nil {
		logger.Errorf("备份 %s 失败 err=%v", path, err)
	}
}

// encodeJSONFile 统一 JSON 落盘编码:两空格缩进、不转义 HTML(base_url 常含 &)、
// 末尾换行。map 键由标准库自动按字母序输出,同样内容永远产出字节一致的文件。
func encodeJSONFile(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return nil, fmt.Errorf("序列化 JSON 失败: %w", err)
	}
	return buffer.Bytes(), nil
}
