package client

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"cursor/internal/logger"
)

const (
	// modelTestStoreMaxFileBytes 是读盘上限;300 条正常远小于它,超出按损坏处理。
	modelTestStoreMaxFileBytes = 4 << 20
	// modelTestStoreFileMode 与 license.json 同级:只给本人读写。
	modelTestStoreFileMode = 0o600
	// modelTestStoreDirMode 只在 data 目录缺失时用于新建。
	modelTestStoreDirMode = 0o700
)

// readModelTestStoreFile 读出落盘条目;任何读不懂的情况都返回空并只记日志,绝不阻断调用方。
func readModelTestStoreFile(path string) []storedModelTestResult {
	file, err := os.Open(path)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			logger.Errorf("读取模型测速结果失败 path=%s: %v", path, err)
		}
		return nil
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, modelTestStoreMaxFileBytes+1))
	if err != nil || len(data) > modelTestStoreMaxFileBytes {
		logger.Errorf("忽略模型测速结果文件 path=%s bytes=%d: %v", path, len(data), err)
		return nil
	}
	var payload modelTestStoreFile
	if err := json.Unmarshal(data, &payload); err != nil || payload.Version != modelTestStoreVersion {
		logger.Infof("忽略无法识别的模型测速结果文件 path=%s version=%d: %v", path, payload.Version, err)
		return nil
	}
	return payload.Results
}

// writeModelTestStoreFile 写临时文件再 rename,权限 0600。不调用 Sync(macOS 上是 F_FULLFSYNC):
// 这是可重测的缓存,掉电最多丢最近几条,重测即可补回。
func writeModelTestStoreFile(path string, payload []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), modelTestStoreDirMode); err != nil {
		return err
	}
	tempPath := path + ".tmp"
	if err := os.Remove(tempPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	file, err := os.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, modelTestStoreFileMode)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(payload)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return err
	}
	return nil
}
