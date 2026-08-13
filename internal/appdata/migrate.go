package appdata

import (
	"io"
	"os"
	"path/filepath"
	"sync"
)

func ensureAssistantHome() error {
	if err := migrateLegacyAssistantHome(); err != nil {
		return err
	}
	return ensureAssistantLayout()
}

// ensureAssistantHomeOnce 是测试注入点,生产上恒为 ensureAssistantHome。
var (
	ensureAssistantHomeOnce = ensureAssistantHome
	assistantHomeMu         sync.Mutex
	assistantHomeReadyRoot  string
)

func resetAssistantHomeMemo() {
	assistantHomeMu.Lock()
	defer assistantHomeMu.Unlock()
	assistantHomeReadyRoot = ""
}

// EnsureAssistantHome 建立应用目录布局,每个 root 只做一次。
//
// 它包含 legacy 目录迁移检查、整层建目录与逐级 Fchmod —— 一次性 bootstrap 的成本。
// 但 store.prepareBlobPut 对每一次 blob 写入都调它:真机全量扫描的 CPU 剖析里,
// appdata.openDirAt 吃掉 Openat 系统调用的 59%、ensureDirsAt 吃掉几乎全部 Fchmod,
// 合计约 9s 的阻塞式文件生命周期系统调用。
//
// 按解析出的 root 记忆化:HOME 变了就是另一个 root,自然重跑(测试隔离依赖这点)。
// 只缓存成功——失败若被缓存,一次瞬时故障会让之后所有写入都跳过 bootstrap。
//
// 不削弱防护:每次写入自身仍会用 openDirAt(O_NOFOLLOW|O_DIRECTORY)逐级遍历,
// 符号链接攻击由 SecureCreateTemp/openUsageRoot 这条路径拦截,不依赖本函数重跑。
func EnsureAssistantHome() error {
	root := RootDir()
	assistantHomeMu.Lock()
	defer assistantHomeMu.Unlock()
	if assistantHomeReadyRoot == root {
		return nil
	}
	if err := ensureAssistantHomeOnce(); err != nil {
		return err
	}
	assistantHomeReadyRoot = root
	return nil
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
