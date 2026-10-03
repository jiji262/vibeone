package appdata

import (
	"os"
	"runtime"
	"testing"
)

// TestEnsureAssistantHomeTightensRoot 钉住:~/.vibeone 根目录是 owner-only。
// config.yaml(全部渠道 API Key 明文)就直接躺在根下,根目录 0755 等于把它
// 暴露给同机其他用户。
func TestEnsureAssistantHomeTightensRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 无 chmod 语义,访问控制走 DACL")
	}
	isolatedHome(t)

	if err := EnsureAssistantHome(); err != nil {
		t.Fatalf("EnsureAssistantHome: %v", err)
	}
	info, err := os.Stat(RootDir())
	if err != nil {
		t.Fatalf("stat root: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o700 {
		t.Fatalf("根目录权限为 %#o,期望 0700", mode)
	}
}

// TestEnsureAssistantHomeSurvivesTightenFailure 钉住 fail-open:收紧失败只记日志,
// 绝不阻塞启动。
func TestEnsureAssistantHomeSurvivesTightenFailure(t *testing.T) {
	isolatedHome(t)
	original := ensureAssistantHomeOnce
	// 布局「成功」但根目录并不存在,tightenRootPermissions 必然失败。
	ensureAssistantHomeOnce = func() error { return nil }
	t.Cleanup(func() { ensureAssistantHomeOnce = original })

	if err := EnsureAssistantHome(); err != nil {
		t.Fatalf("收紧权限失败不得阻塞启动: %v", err)
	}
}
