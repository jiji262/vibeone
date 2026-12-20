package app

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/testhome"
)

// 探针 / 基准共用的隔离工具。硬规则见 docs/spec/common-mistakes.md:
// 真实 ~/.vibeone 只允许 stat,绝不打开、读取或写入。

const captureSpoolProbeEnv = "VIBEONE_PROBE_CAPTURE_SPOOL"

// isolateProbeHome 必须在任何 appdata / logger 调用之前执行:logger 用 sync.Once
// 在首次调用时把 app.log 与 crash.log(接管 fd 2)定到当时的 HOME 下。
func isolateProbeHome(tb testing.TB) string {
	tb.Helper()
	home := tb.TempDir()
	tb.Setenv("HOME", home)
	tb.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	tb.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	tb.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	realVibeone := filepath.Join(realHomeBeforeIsolation(), ".vibeone")
	for _, path := range []string{appdata.RootDir(), appdata.LogsRootPath(),
		appdata.UsageCaptureSpoolRootPath(), appdata.UsageDatabasePath(), appdata.UsageProducerStateRootPath()} {
		if !strings.HasPrefix(path, home+string(filepath.Separator)) || strings.HasPrefix(path, realVibeone) {
			tb.Fatalf("isolation: appdata path %q escapes temp HOME %q", path, home)
		}
	}
	return home
}

// realHomeBeforeIsolation 返回 testhome.Main 隔离前记录的主目录;本进程未经 Main 隔离时为空。
func realHomeBeforeIsolation() string {
	return strings.TrimSpace(os.Getenv(testhome.RealHomeEnv))
}

// realDataSnapshot 只记录 size/mtime/mode,不打开任何真实文件。
func realDataSnapshot(realHome string) map[string]string {
	root := filepath.Join(realHome, ".vibeone")
	targets := []string{
		filepath.Join(root, "logs", "app.log"), filepath.Join(root, "logs", "crash.log"),
	}
	for _, name := range []string{"ledger.db", "ledger.db-wal", "usage.db"} {
		targets = append(targets, filepath.Join(root, "data", "usage", name))
	}
	for _, dir := range []string{
		filepath.Join(root, "data", "usage", "capture-spool"), filepath.Join(root, "data", "usage", "producer-state"),
	} {
		targets = append(targets, dir)
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			targets = append(targets, filepath.Join(dir, entry.Name()))
		}
	}
	snapshot := make(map[string]string, len(targets))
	for _, path := range targets {
		info, err := os.Lstat(path)
		if err != nil {
			snapshot[path] = "missing"
			continue
		}
		snapshot[path] = info.Mode().String() + "|" + formatInt(info.Size()) + "|" + formatInt(info.ModTime().UnixNano())
	}
	return snapshot
}

// guardRealData 在最开始登记对比;t.Cleanup 按 LIFO 执行,因此它最后运行。
func guardRealData(tb testing.TB) {
	tb.Helper()
	realHome := realHomeBeforeIsolation()
	if realHome == "" {
		tb.Logf("PROBE %s 未设置(本进程未经 testhome.Main 隔离),跳过真实 ~/.vibeone 未改动的对照", testhome.RealHomeEnv)
		return
	}
	before := realDataSnapshot(realHome)
	for _, path := range slices.Sorted(maps.Keys(before)) {
		tb.Logf("PROBE real-before %s = %s", path, before[path])
	}
	tb.Cleanup(func() {
		after := realDataSnapshot(realHome)
		if maps.Equal(before, after) {
			tb.Logf("PROBE real-after unchanged (%d entries)", len(after))
			return
		}
		for _, path := range slices.Sorted(maps.Keys(after)) {
			if before[path] != after[path] {
				tb.Errorf("isolation violated: %s before=%q after=%q", path, before[path], after[path])
			}
		}
		for path := range before {
			if _, ok := after[path]; !ok {
				tb.Errorf("isolation violated: %s disappeared", path)
			}
		}
	})
}

func formatInt(value int64) string { return strconv.FormatInt(value, 10) }

// dirTotalBytes 统计探针自己临时目录下的普通文件字节数。
func dirTotalBytes(root string) (int64, map[string]int64) {
	files := map[string]int64{}
	var total int64
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		info, statErr := entry.Info()
		if statErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		relative, _ := filepath.Rel(root, path)
		files[relative] = info.Size()
		total += info.Size()
		return nil
	})
	return total, files
}
