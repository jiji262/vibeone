package appdata

import (
	"os"
	"path/filepath"
	"testing"
)

// 迁移必须整目录搬过来。之前 v1 → v2 的实现只挑 config.yaml 和 rules/ 复制，
// 随后 RemoveAll 掉旧目录——历史会话、CA 证书、激活凭据在升级中被直接丢弃。
// 这些用例把"不许再丢数据"钉死。
func seedLegacyHome(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"config.yaml":                    "providers: []\n",
		"data/ca.crt":                    "-----BEGIN CERTIFICATE-----\n",
		"data/license.json":              `{"licenseKey":"CRHB-TEST"}`,
		"data/cursor-account.json":       `{"email":"a@b.c"}`,
		"history/session-1/state.json":   `{"turns":3}`,
		"history/session-2/context.json": `{"files":[]}`,
		"rules/team/rule.md":             "# rule\n",
		"logs/app.log":                   "started\n",
	}
	for rel, content := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("准备旧目录失败: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatalf("写入 %s 失败: %v", rel, err)
		}
	}
}

func assertMigrated(t *testing.T, root string) {
	t.Helper()
	for rel, want := range map[string]string{
		"config.yaml":                    "providers: []\n",
		"data/ca.crt":                    "-----BEGIN CERTIFICATE-----\n",
		"data/license.json":              `{"licenseKey":"CRHB-TEST"}`,
		"data/cursor-account.json":       `{"email":"a@b.c"}`,
		"history/session-1/state.json":   `{"turns":3}`,
		"history/session-2/context.json": `{"files":[]}`,
		"rules/team/rule.md":             "# rule\n",
		"logs/app.log":                   "started\n",
	} {
		got, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatalf("迁移后缺少 %s: %v", rel, err)
		}
		if string(got) != want {
			t.Fatalf("%s 内容不一致: got %q want %q", rel, got, want)
		}
	}
}

func TestMigrateMovesWholeLegacyTree(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	legacy := filepath.Join(home, legacyV2AppDirName)
	seedLegacyHome(t, legacy)

	if err := ensureAssistantHome(); err != nil {
		t.Fatalf("ensureAssistantHome 失败: %v", err)
	}

	assertMigrated(t, filepath.Join(home, appDirName))
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatal("rename 迁移后旧目录应已不存在")
	}
}

func TestMigrateFallsBackToOlderLegacyDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// 只有更早的 v1 目录时也要能迁过来。
	seedLegacyHome(t, filepath.Join(home, legacyV1AppDirName))

	if err := ensureAssistantHome(); err != nil {
		t.Fatalf("ensureAssistantHome 失败: %v", err)
	}
	assertMigrated(t, filepath.Join(home, appDirName))
}

func TestMigrateDoesNotTouchLegacyWhenNewHomeExists(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// 新目录已有用户正在使用的配置，历史目录里是过时内容：
	// 迁移绝不能反向覆盖，也不能把旧目录搬走。
	newRoot := filepath.Join(home, appDirName)
	if err := os.MkdirAll(newRoot, 0o755); err != nil {
		t.Fatalf("准备新目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(newRoot, "config.yaml"), []byte("current\n"), 0o600); err != nil {
		t.Fatalf("写入新配置失败: %v", err)
	}
	legacy := filepath.Join(home, legacyV2AppDirName)
	seedLegacyHome(t, legacy)

	if err := ensureAssistantHome(); err != nil {
		t.Fatalf("ensureAssistantHome 失败: %v", err)
	}

	got, err := os.ReadFile(filepath.Join(newRoot, "config.yaml"))
	if err != nil || string(got) != "current\n" {
		t.Fatalf("新目录的配置被旧数据覆盖了: %q (%v)", got, err)
	}
	if _, err := os.Stat(legacy); err != nil {
		t.Fatal("新目录已存在时不应动历史目录")
	}
}

func TestEnsureAssistantHomeCreatesLayoutOnFreshInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := ensureAssistantHome(); err != nil {
		t.Fatalf("ensureAssistantHome 失败: %v", err)
	}
	for _, dir := range []string{RootDir(), DataRootPath(), HistoryRootPath(), RulesRootPath(), LogsRootPath()} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			t.Fatalf("全新安装缺少目录 %s: %v", dir, err)
		}
	}
}

func TestCopyLegacyTreePreservesNestedContent(t *testing.T) {
	home := t.TempDir()
	source := filepath.Join(home, "src")
	target := filepath.Join(home, "dst")
	seedLegacyHome(t, source)

	if err := copyLegacyTree(source, target); err != nil {
		t.Fatalf("copyLegacyTree 失败: %v", err)
	}
	assertMigrated(t, target)
	if _, err := os.Stat(source); err != nil {
		t.Fatal("复制回退路径不应删除原始目录——复制中途出错时用户还得靠它恢复")
	}
}
