package appdata

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func ensureAssistantHome() error {
	migrateLegacyAssistantHome()
	if err := os.MkdirAll(RootDir(), 0o755); err != nil {
		return fmt.Errorf("create assistant home: %w", err)
	}
	if err := os.MkdirAll(DataRootPath(), 0o755); err != nil {
		return fmt.Errorf("create data root: %w", err)
	}
	if err := os.MkdirAll(HistoryRootPath(), 0o755); err != nil {
		return fmt.Errorf("create history root: %w", err)
	}
	if err := os.MkdirAll(RulesRootPath(), 0o755); err != nil {
		return fmt.Errorf("create rules root: %w", err)
	}
	if err := os.MkdirAll(LogsRootPath(), 0o755); err != nil {
		return fmt.Errorf("create logs root: %w", err)
	}
	return nil
}

func EnsureAssistantHome() error {
	return ensureAssistantHome()
}

// migrateLegacyAssistantHome 在首次以新目录名启动时，把最近一个历史目录整体迁移过来。
//
// 这里刻意整目录搬迁而不是挑几个文件拷贝：目录里除了 config.yaml，还有历史会话、
// CA 证书、激活凭据和日志，逐项挑选迁移一旦漏掉某一项，用户就会在升级后凭空丢数据。
// 优先用 rename（同一文件系统下原子且瞬时，360MB 也不用等），失败再退回递归复制。
func migrateLegacyAssistantHome() {
	root := RootDir()
	if _, err := os.Stat(root); err == nil {
		// 新目录已存在，说明迁移过了或用户已在新目录上工作，不再触碰历史目录。
		return
	}

	for _, legacyRoot := range legacyRootDirs() {
		info, err := os.Stat(legacyRoot)
		if err != nil || !info.IsDir() {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
			return
		}
		if err := os.Rename(legacyRoot, root); err == nil {
			return
		}
		// 跨文件系统等情况下 rename 会失败，退回复制；复制成功后保留旧目录，
		// 让用户自己确认无误再删，避免复制中途出错却已经把原始数据清掉。
		if err := copyLegacyTree(legacyRoot, root); err == nil {
			return
		}
		return
	}
}

// copyLegacyTree 递归复制整个历史目录。
func copyLegacyTree(sourceRoot string, targetRoot string) error {
	return filepath.Walk(sourceRoot, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil {
			return err
		}
		rel, relErr := filepath.Rel(sourceRoot, path)
		if relErr != nil {
			return relErr
		}
		targetPath := filepath.Join(targetRoot, rel)
		if info.IsDir() {
			return os.MkdirAll(targetPath, info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			// 符号链接、socket 等跳过，不影响可用性。
			return nil
		}
		copyLegacyFile(path, targetPath)
		return nil
	})
}

func copyLegacyFile(sourcePath string, targetPath string) {
	sourceFile, err := os.Open(sourcePath)
	if err != nil {
		return
	}
	defer sourceFile.Close()

	info, err := sourceFile.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return
	}
	targetFile, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return
	}
	defer targetFile.Close()
	_, _ = io.Copy(targetFile, sourceFile)
}
