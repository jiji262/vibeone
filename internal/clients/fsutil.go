package clients

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"cursor/internal/logger"
)

// backupFile 写盘前把现有文件拷进备份目录,写完按 tag 只保留最近若干份,返回备份路径(没写成为空)。
// 尽力而为:备份或清理失败只记日志,绝不阻塞主写入流程(少一份历史记录不影响正确性)。
func backupFile(path string, tag string) string {
	data, err := readFileNoFollow(path)
	if err != nil {
		return "" // 文件不存在(首次写入)或读不了,都无备份可做
	}
	dir := backupsDirPath()
	dest := filepath.Join(dir, fmt.Sprintf("%s-%d.bak", tag, time.Now().UnixNano()))
	if err := atomicWrite(dest, data); err != nil {
		logger.Errorf("备份 %s 失败 err=%v", path, err)
		return ""
	}
	pruneClientBackups(dir, tagBackupGroup(tag))
	return dest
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
