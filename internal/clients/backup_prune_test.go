package clients

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"cursor/internal/appdata"
)

// setSecureHome 走生产同一条 secure 分支:隔离 HOME 后建立应用目录布局,
// 备份目录的列举与删除都经 appdata 的 fd 沙箱(只测非 secure 分支会掩盖问题)。
func setSecureHome(t *testing.T) string {
	t.Helper()
	home := setTempHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatalf("EnsureAssistantHome: %v", err)
	}
	if _, ok := usageRelativePath(backupsDirPath()); !ok {
		t.Fatal("备份目录必须落在 usage 根下,否则测不到 secure 分支")
	}
	return home
}

func writeBackupFixture(t *testing.T, name string) {
	t.Helper()
	if err := atomicWrite(filepath.Join(backupsDirPath(), name), []byte(name)); err != nil {
		t.Fatalf("写备份夹具 %s: %v", name, err)
	}
}

func backupNamesWithPrefix(t *testing.T, prefix string) []string {
	t.Helper()
	entries, err := os.ReadDir(backupsDirPath())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), prefix) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names
}

func TestBackupRetentionKeepsNewestPerTag(t *testing.T) {
	home := setSecureHome(t)
	for index := range 12 {
		writeBackupFixture(t, fmt.Sprintf("claude-settings-%d.bak", 1000+index))
	}
	for index := range 3 {
		writeBackupFixture(t, fmt.Sprintf("codex-auth-%d.bak", 1000+index))
	}
	source := filepath.Join(home, ".claude", "settings.json")
	writeFileT(t, source, `{"a":1}`)
	backupFile(source, "claude-settings")
	kept := backupNamesWithPrefix(t, "claude-settings-")
	if len(kept) != clientBackupKeepPerGroup {
		t.Fatalf("每组应只保留 %d 份,实际 %d: %v", clientBackupKeepPerGroup, len(kept), kept)
	}
	for _, oldest := range []string{"claude-settings-1000.bak", "claude-settings-1001.bak", "claude-settings-1002.bak"} {
		for _, name := range kept {
			if name == oldest {
				t.Fatalf("最旧的 %s 应被清理: %v", oldest, kept)
			}
		}
	}
	if codex := backupNamesWithPrefix(t, "codex-auth-"); len(codex) != 3 {
		t.Fatalf("其它组不应被波及: %v", codex)
	}
}

func TestPruneGroupsDesktopRootsSeparately(t *testing.T) {
	home := setSecureHome(t)
	for index := range 12 {
		for _, root := range []int{0, 1} {
			writeBackupFixture(t, fmt.Sprintf("20260101-0000%02d.000-%d-claude_desktop_config.json", index, root))
		}
	}
	first := filepath.Join(home, "normal", "claude_desktop_config.json")
	second := filepath.Join(home, "threep", "claude_desktop_config.json")
	writeFileT(t, first, `{"a":1}`)
	writeFileT(t, second, `{"b":2}`)
	snapshots, err := snapshotFiles([]string{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if err := backupSnapshots(snapshots, backupsDirPath()); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"-0-", "-1-"} {
		count := 0
		for _, name := range backupNamesWithPrefix(t, "20") {
			if strings.Contains(name, root) {
				count++
			}
		}
		if count != clientBackupKeepPerGroup {
			t.Fatalf("根配置 %s 组应各保留 %d 份,实际 %d", root, clientBackupKeepPerGroup, count)
		}
	}
}

func TestArchivedSnapshotNeverPruned(t *testing.T) {
	home := setSecureHome(t)
	archive := snapshotArchivePrefix + "claude-settings.json-1"
	writeBackupFixture(t, archive)
	for index := range 12 {
		writeBackupFixture(t, fmt.Sprintf("claude-settings-%d.bak", 1000+index))
	}
	source := filepath.Join(home, ".claude", "settings.json")
	writeFileT(t, source, `{"a":1}`)
	backupFile(source, "claude-settings")
	if got := backupNamesWithPrefix(t, snapshotArchivePrefix); len(got) != 1 || got[0] != archive {
		t.Fatalf("备份清理不能删归档快照: %v", got)
	}
}

func TestSnapshotArchiveHasOwnCap(t *testing.T) {
	setSecureHome(t)
	for index := range clientSnapshotArchiveKeep + 2 {
		writeBackupFixture(t, fmt.Sprintf("%sclaude-settings.json-%d", snapshotArchivePrefix, 1000+index))
	}
	writeBackupFixture(t, snapshotArchivePrefix+"codex-auth.json-5")
	if err := archiveSnapshot("claude-settings.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if got := backupNamesWithPrefix(t, snapshotArchivePrefix+"claude-settings.json-"); len(got) != clientSnapshotArchiveKeep {
		t.Fatalf("归档应只保留最近 %d 份,实际 %d", clientSnapshotArchiveKeep, len(got))
	}
	if got := backupNamesWithPrefix(t, snapshotArchivePrefix+"codex-auth.json-"); len(got) != 1 {
		t.Fatalf("其它快照名的归档不应被波及: %v", got)
	}
}

// TestBackupPruneIsBoundedPerPass:升级后首趟可能面对成百上千份旧备份,单趟只删有限份,后续调用继续收敛。
func TestBackupPruneIsBoundedPerPass(t *testing.T) {
	home := setSecureHome(t)
	total := clientBackupKeepPerGroup + clientBackupPruneBatch + 3
	for index := range total {
		writeBackupFixture(t, fmt.Sprintf("codex-config-%d.bak", 1000+index))
	}
	source := filepath.Join(home, ".codex", "config.toml")
	writeFileT(t, source, "model = \"x\"\n")
	backupFile(source, "codex-config")
	if got := len(backupNamesWithPrefix(t, "codex-config-")); got != total+1-clientBackupPruneBatch {
		t.Fatalf("单趟应只删 %d 份,剩 %d", clientBackupPruneBatch, got)
	}
	backupFile(source, "codex-config")
	if got := len(backupNamesWithPrefix(t, "codex-config-")); got != clientBackupKeepPerGroup {
		t.Fatalf("后续调用应收敛到 %d 份,实际 %d", clientBackupKeepPerGroup, got)
	}
}
