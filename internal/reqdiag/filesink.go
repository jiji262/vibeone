package reqdiag

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
)

const (
	// requestsLogFileMode 是 requests.log 的权限:只有本人可读写。
	requestsLogFileMode os.FileMode = 0o600
	requestsLogDirMode  os.FileMode = 0o700
)

// lineWindowFile 是按行数窗口截断的追加文件。只在 sink goroutine 内使用,不加锁;
// 与 logger 的 app.log 写入器完全独立,不触碰 logger 的任何全局状态。
type lineWindowFile struct {
	path     string
	file     *os.File
	lines    int
	maxLines int
	reserve  int
}

func openLineWindowFile(path string, maxLines int, reserve int) (*lineWindowFile, error) {
	if err := os.MkdirAll(filepath.Dir(path), requestsLogDirMode); err != nil {
		return nil, err
	}
	writer := &lineWindowFile{path: path, maxLines: maxLines, reserve: reserve}
	payload, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	writer.lines = countLines(payload)
	if writer.lines > maxLines {
		if err := writer.rewriteLastLines(payload, maxLines); err != nil {
			return nil, err
		}
	}
	if err := writer.open(); err != nil {
		return nil, err
	}
	return writer, nil
}

// writeLines 追加 lines 行;超出窗口时先把文件截到最后 (max-lines-reserve) 行。
func (writer *lineWindowFile) writeLines(payload []byte, lines int) error {
	if writer.lines+lines > writer.maxLines {
		if err := writer.trim(max(writer.maxLines-lines-writer.reserve, 0)); err != nil {
			return err
		}
	}
	if _, err := writer.file.Write(payload); err != nil {
		return err
	}
	writer.lines += lines
	return nil
}

func (writer *lineWindowFile) close() {
	if writer.file != nil {
		_ = writer.file.Close()
		writer.file = nil
	}
}

func (writer *lineWindowFile) open() error {
	file, err := os.OpenFile(writer.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, requestsLogFileMode)
	if err != nil {
		return err
	}
	// 文件可能早已以更宽的权限存在,打开后统一收紧。
	if err := file.Chmod(requestsLogFileMode); err != nil {
		_ = file.Close()
		return err
	}
	writer.file = file
	return nil
}

func (writer *lineWindowFile) trim(target int) error {
	writer.close()
	payload, err := os.ReadFile(writer.path)
	if err == nil {
		err = writer.rewriteLastLines(payload, target)
	}
	if openErr := writer.open(); openErr != nil {
		return errors.Join(err, openErr)
	}
	return err
}

// rewriteLastLines 经同目录临时文件 + rename 原子替换为最后 target 行,权限保持 0600。
func (writer *lineWindowFile) rewriteLastLines(payload []byte, target int) error {
	kept := lastLines(payload, target)
	temp, err := os.CreateTemp(filepath.Dir(writer.path), ".requests-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	_, writeErr := temp.Write(kept)
	closeErr := temp.Close()
	if err := errors.Join(writeErr, closeErr, os.Chmod(tempPath, requestsLogFileMode)); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	if err := os.Rename(tempPath, writer.path); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	writer.lines = countLines(kept)
	return nil
}

func countLines(payload []byte) int {
	if len(payload) == 0 {
		return 0
	}
	count := bytes.Count(payload, []byte{'\n'})
	if payload[len(payload)-1] != '\n' {
		count++
	}
	return count
}

func lastLines(payload []byte, target int) []byte {
	if target <= 0 {
		return nil
	}
	drop := countLines(payload) - target
	offset := 0
	for ; drop > 0; drop-- {
		next := bytes.IndexByte(payload[offset:], '\n')
		if next < 0 {
			return nil
		}
		offset += next + 1
	}
	return append([]byte(nil), payload[offset:]...)
}
