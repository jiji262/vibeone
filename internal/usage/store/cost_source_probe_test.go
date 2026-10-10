package store

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// costSourceProbeEnv 指向 usage.db 副本。按 live 库探测协议把 usage.db、-wal、-shm
// 三件套 cp 到临时目录后再指过来;外部连接直接打开 live 库会让应用 SIGBUS。
const costSourceProbeEnv = "VIBEONE_PROBE_COST_SOURCE_DB"

// 默认跳过,只能用 -run '^TestProbeCostSourceMigrationRealCopy$' 单独运行。
func TestProbeCostSourceMigrationRealCopy(t *testing.T) {
	path := os.Getenv(costSourceProbeEnv)
	if path == "" {
		t.Skip("set " + costSourceProbeEnv + "=<usage.db copy> to rehearse migration 015")
	}
	path = costSourceProbeCopyPath(t, path)
	// 副本不存在时 Open 会新建空库,探针会在空库上假通过。
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("%s=%s: %v", costSourceProbeEnv, path, err)
	}
	started := time.Now()
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	opened := time.Since(started)
	db.AwaitStartupMaintenance()
	var legacy, catalog, community, unknown, total int64
	row := db.db.QueryRow(`SELECT
		COALESCE(SUM(cost_covered=1 AND cost_source=''),0),
		COALESCE(SUM(cost_covered=1 AND cost_source='catalog'),0),
		COALESCE(SUM(cost_covered=1 AND cost_source='litellm'),0),
		COALESCE(SUM(cost_source NOT IN ('','catalog','litellm')),0),
		COUNT(*) FROM network_attempts`)
	if err := row.Scan(&legacy, &catalog, &community, &unknown, &total); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// 015 不回填:迁移前定的价保持空来源(legacy),之后摄入的才写 catalog / litellm。
	t.Logf("open+migrate took %s; attempts=%d priced: legacy=%d catalog=%d litellm=%d",
		opened, total, legacy, catalog, community)
	if unknown != 0 {
		t.Fatalf("%d attempts carry an unknown cost_source", unknown)
	}
}

// costSourceProbeCopyPath 解析符号链接后,拒绝任何一段是 .vibeone 的路径:
// 探针只许打开拷出来的副本,软链接绕回 live 库同样拒绝。
func costSourceProbeCopyPath(t *testing.T, path string) string {
	t.Helper()
	absolute, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		t.Fatalf("%s=%s: %v", costSourceProbeEnv, path, err)
	}
	for _, candidate := range []string{absolute, resolved} {
		if costSourceProbeUnderLiveData(candidate) {
			t.Fatalf("%s=%s 指向 .vibeone 下的 live 数据,先把 usage.db 与 -wal/-shm 拷到临时目录", costSourceProbeEnv, path)
		}
	}
	return resolved
}

// costSourceProbeUnderLiveData 判断路径里是否有一段是 live 数据目录 .vibeone。
// 不区分大小写:macOS 默认的 APFS 上 .VIBEONE、.VibeOne 就是 live 目录,EvalSymlinks 也不会把大小写规范化。
func costSourceProbeUnderLiveData(path string) bool {
	return slices.ContainsFunc(strings.Split(filepath.ToSlash(path), "/"), func(segment string) bool {
		return strings.EqualFold(segment, ".vibeone")
	})
}

// macOS 默认的 APFS 不区分大小写,.VIBEONE、.VibeOne 指向的就是 live 目录,
// EvalSymlinks 又不会把大小写规范化,所以守卫必须按不区分大小写比对路径段。
func TestCostSourceProbeGuardMatchesLiveDataCaseInsensitively(t *testing.T) {
	for _, path := range []string{
		"/Users/u/.vibeone/data/usage/usage.db",
		"/Users/u/.VIBEONE/data/usage/usage.db",
		"/Users/u/.VibeOne/data/usage/usage.db",
		"/Users/u/.vibeone",
	} {
		if !costSourceProbeUnderLiveData(path) {
			t.Errorf("%s 在 live 数据目录下,应被拒绝", path)
		}
	}
	for _, path := range []string{
		"/tmp/probe-copy/usage.db",
		"/Users/u/vibeone/data/usage/usage.db",
		"/Users/u/.vibeone-copy/usage.db",
		"/Users/u/backup.vibeone/usage.db",
	} {
		if costSourceProbeUnderLiveData(path) {
			t.Errorf("%s 不在 live 数据目录下,不应被拒绝", path)
		}
	}
}
