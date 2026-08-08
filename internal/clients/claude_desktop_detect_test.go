package clients

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDetectClaudeDesktopPathsNotInstalled 验证正常/3p 目录都不存在时返回 ok=false,
// 绝不为不存在的 App 凭空建目录。
func TestDetectClaudeDesktopPathsNotInstalled(t *testing.T) {
	setTempHome(t)
	paths, ok := DetectClaudeDesktopPaths()
	if ok {
		t.Fatalf("两个目录都不存在时应返回 ok=false,得到 %#v", paths)
	}
	if paths != (ClaudeDesktopPaths{}) {
		t.Fatalf("ok=false 时 paths 应为零值,得到 %#v", paths)
	}
}

// TestDetectClaudeDesktopPathsNormalOnly 验证只装了正常版时仍能探测到,
// 且四个受管路径按固定规则拼出(即便 3p 目录尚不存在)。
func TestDetectClaudeDesktopPathsNormalOnly(t *testing.T) {
	setTempHome(t)
	normalDir, threePDir := claudeDesktopDataDirs()
	if err := os.MkdirAll(normalDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	paths, ok := DetectClaudeDesktopPaths()
	if !ok {
		t.Fatal("正常版目录存在时应探测到")
	}
	if paths.NormalConfig != filepath.Join(normalDir, claudeDesktopConfigFile) {
		t.Fatalf("NormalConfig = %q", paths.NormalConfig)
	}
	if paths.ThreePConfig != filepath.Join(threePDir, claudeDesktopConfigFile) {
		t.Fatalf("ThreePConfig = %q", paths.ThreePConfig)
	}
	if paths.ProfileDir != filepath.Join(threePDir, "configLibrary") {
		t.Fatalf("ProfileDir = %q", paths.ProfileDir)
	}
}

// TestDetectClaudeDesktopPathsThreePOnly 验证只装了 3p 版时也能探测到。
func TestDetectClaudeDesktopPathsThreePOnly(t *testing.T) {
	setTempHome(t)
	_, threePDir := claudeDesktopDataDirs()
	if err := os.MkdirAll(threePDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, ok := DetectClaudeDesktopPaths(); !ok {
		t.Fatal("3p 版目录存在时应探测到")
	}
}

// windowsLocalAppDataFixture 构造一个模拟 %LOCALAPPDATA% 的临时目录。
func windowsLocalAppDataFixture(t *testing.T) string {
	t.Helper()
	return t.TempDir()
}

// TestPickWindowsClaudeDirPrefersExactMatch 精确目录存在时直接返回,不扫描。
func TestPickWindowsClaudeDirPrefersExactMatch(t *testing.T) {
	localAppData := windowsLocalAppDataFixture(t)
	exact := filepath.Join(localAppData, "Claude")
	if err := os.MkdirAll(exact, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	// 即便存在其它候选目录，精确匹配优先，不受扫描排序影响。
	if err := os.MkdirAll(filepath.Join(localAppData, "Claude-Zeta"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if got := pickWindowsClaudeDir(localAppData, false); got != exact {
		t.Fatalf("pickWindowsClaudeDir = %q, want %q", got, exact)
	}
}

// TestPickWindowsClaudeDirExactMatchThreeP 3p 精确目录同理优先。
func TestPickWindowsClaudeDirExactMatchThreeP(t *testing.T) {
	localAppData := windowsLocalAppDataFixture(t)
	exact := filepath.Join(localAppData, "Claude-3p")
	if err := os.MkdirAll(exact, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if got := pickWindowsClaudeDir(localAppData, true); got != exact {
		t.Fatalf("pickWindowsClaudeDir = %q, want %q", got, exact)
	}
}

// TestPickWindowsClaudeDirScanFallsBackToSortedFirst 精确目录不存在时扫描
// Claude* 前缀目录，按名称排序取第一个，兼容带后缀的安装目录。
func TestPickWindowsClaudeDirScanFallsBackToSortedFirst(t *testing.T) {
	localAppData := windowsLocalAppDataFixture(t)
	for _, name := range []string{"Claude-Zeta", "Claude-Alpha", "Claude-Mid"} {
		if err := os.MkdirAll(filepath.Join(localAppData, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
	}
	want := filepath.Join(localAppData, "Claude-Alpha")
	if got := pickWindowsClaudeDir(localAppData, false); got != want {
		t.Fatalf("pickWindowsClaudeDir = %q, want %q(排序取首个)", got, want)
	}
}

// TestPickWindowsClaudeDirFiltersBySuffix 按 -3p 后缀区分正常/3p 候选，
// 互不串扰。
func TestPickWindowsClaudeDirFiltersBySuffix(t *testing.T) {
	localAppData := windowsLocalAppDataFixture(t)
	for _, name := range []string{"Claude-Foo", "Claude-3p-Foo"} {
		if err := os.MkdirAll(filepath.Join(localAppData, name), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", name, err)
		}
	}
	if got, want := pickWindowsClaudeDir(localAppData, false), filepath.Join(localAppData, "Claude-Foo"); got != want {
		t.Fatalf("threep=false: pickWindowsClaudeDir = %q, want %q", got, want)
	}
	if got, want := pickWindowsClaudeDir(localAppData, true), filepath.Join(localAppData, "Claude-3p-Foo"); got != want {
		t.Fatalf("threep=true: pickWindowsClaudeDir = %q, want %q", got, want)
	}
}

// TestPickWindowsClaudeDirIgnoresNonDirEntriesAndUnrelatedNames 跳过非目录条目
// 与不以 Claude 为前缀的目录。
func TestPickWindowsClaudeDirIgnoresNonDirEntriesAndUnrelatedNames(t *testing.T) {
	localAppData := windowsLocalAppDataFixture(t)
	if err := os.WriteFile(filepath.Join(localAppData, "Claude-File"), []byte("x"), 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(localAppData, "OtherApp"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	want := filepath.Join(localAppData, "Claude")
	if got := pickWindowsClaudeDir(localAppData, false); got != want {
		t.Fatalf("无匹配候选时应回退精确路径: 得到 %q 期望 %q", got, want)
	}
}

// TestPickWindowsClaudeDirNoCandidatesFallsBackToExact 扫描目录为空或不存在时
// 回退到精确路径，不 panic。
func TestPickWindowsClaudeDirNoCandidatesFallsBackToExact(t *testing.T) {
	localAppData := windowsLocalAppDataFixture(t)
	want := filepath.Join(localAppData, "Claude")
	if got := pickWindowsClaudeDir(localAppData, false); got != want {
		t.Fatalf("空目录应回退精确路径: 得到 %q 期望 %q", got, want)
	}

	missing := filepath.Join(localAppData, "does-not-exist")
	wantMissing := filepath.Join(missing, "Claude-3p")
	if got := pickWindowsClaudeDir(missing, true); got != wantMissing {
		t.Fatalf("localAppData 本身不存在时应回退精确路径: 得到 %q 期望 %q", got, wantMissing)
	}
}
