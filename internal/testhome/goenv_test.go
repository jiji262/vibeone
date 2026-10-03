package testhome

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// goToolchainKeys 是默认值随主目录变化的 go 工具链变量。
var goToolchainKeys = []string{"GOCACHE", "GOPATH", "GOMODCACHE", "GOENV"}

// printGoEnv 报告子进程里 exec 的 go 命令实际使用的缓存与配置位置。
func printGoEnv(t *testing.T) {
	t.Helper()
	out, err := exec.Command("go", append([]string{"env"}, goToolchainKeys...)...).Output()
	if err != nil {
		t.Fatalf("go env: %v", err)
	}
	values := strings.Split(strings.TrimSpace(string(out)), "\n")
	report := map[string]string{}
	for i, key := range goToolchainKeys {
		if i < len(values) {
			report[key] = strings.TrimSpace(values[i])
		}
	}
	report[goTelemetryChildEnv] = os.Getenv(goTelemetryChildEnv)
	printJSON(t, goenvPrefix, report)
}

// makeReadOnlyModuleCache 模拟 go 在主目录下留下的只读模块缓存。
func makeReadOnlyModuleCache(t *testing.T) {
	t.Helper()
	dir := filepath.Join(os.Getenv("HOME"), "go", "pkg", "mod", "example.com", "m@v1.0.0")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "m.go"), []byte("package m\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	for current := dir; current != os.Getenv("HOME"); current = filepath.Dir(current) {
		if err := os.Chmod(current, 0o555); err != nil {
			t.Fatal(err)
		}
	}
}

// 隔离后测试里 exec 的 go 命令须沿用开发者原有的缓存与配置,不能落进临时主目录(冷缓存、go env -w 失效)。
func TestMainKeepsGoToolchainOutsideIsolatedHome(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("PATH 中没有 go")
	}
	drop := append([]string{"XDG_CACHE_HOME", goTelemetryChildEnv}, goToolchainKeys...)
	run := runHelperSpec(t, helperSpec{mode: "goenv", drop: drop})
	if run.err != nil || run.goenv == nil {
		t.Fatalf("helper 失败: %v\n%s", run.err, run.output)
	}
	for _, key := range goToolchainKeys {
		value := run.goenv[key]
		if strings.HasPrefix(value, run.report["HOME"]) || !strings.HasPrefix(value, run.markerRoot) {
			t.Errorf("%s = %q:须位于隔离前的主目录 %s 下,而不是临时主目录 %s", key, value, run.markerRoot, run.report["HOME"])
		}
	}
	// 遥测上传子进程脱离测试进程运行,会在收尾删除之后重新建出临时主目录下的遥测目录。
	if got := run.goenv[goTelemetryChildEnv]; got != "2" {
		t.Errorf("%s = %q, want \"2\"(禁止派生遥测上传子进程)", goTelemetryChildEnv, got)
	}
}

// 临时主目录里有只读目录(如 go 模块缓存)时,收尾仍须删干净,不能泄漏到 $TMPDIR。
func TestMainRemovesReadOnlyDirectories(t *testing.T) {
	tmp := t.TempDir()
	t.Cleanup(func() { makeTreeWritable(tmp) })
	run := runHelperSpec(t, helperSpec{mode: "readonly", extra: tempDirEnv(tmp)})
	if run.err != nil {
		t.Fatalf("helper 失败: %v\n%s", run.err, run.output)
	}
	assertRemoved(t, run.report["HOME"])
}

// tempDirEnv 把子进程的临时目录指向 dir(覆盖各平台 os.TempDir 读取的变量)。
func tempDirEnv(dir string) func(map[string]string) []string {
	return func(map[string]string) []string {
		return []string{"TMPDIR=" + dir, "TMP=" + dir, "TEMP=" + dir}
	}
}

// makeTreeWritable 让失败用例残留的只读目录可被 t.TempDir 清理。
func makeTreeWritable(root string) {
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, 0o755)
		}
		return nil
	})
}
