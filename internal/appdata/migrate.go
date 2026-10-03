package appdata

import (
	"log/slog"
	"sync"
)

// ensureAssistantHomeOnce 是测试注入点,生产上恒为 ensureAssistantLayout。
var (
	ensureAssistantHomeOnce = ensureAssistantLayout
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
// 它包含整层建目录与逐级 Fchmod —— 一次性 bootstrap 的成本。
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
	// 存量安装的根目录是 0755 建的,里面直接躺着含明文 API Key 的 config.yaml。
	// fail-open:收紧失败只记日志,绝不阻塞启动。
	if err := tightenRootPermissions(); err != nil {
		slog.Warn("收紧应用根目录权限失败", "path", root, "error", err)
	}
	assistantHomeReadyRoot = root
	return nil
}
