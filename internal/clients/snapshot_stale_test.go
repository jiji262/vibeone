package clients

import (
	"os"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// staleClaudeEntryT 留下「条目还在、live 已是用户自己内容」的陈旧条目,返回 settings.json 路径。
func staleClaudeEntryT(t *testing.T, old string, current string) string {
	t.Helper()
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, old)
	if err := CaptureOriginal(serverconfig.ClientClaudeCode); err != nil {
		t.Fatal(err)
	}
	writeFileT(t, path, current)
	return path
}

// 陈旧条目只归档、删条目、删快照文件,live 一个字节不动。
func TestRetireStaleSnapshotArchivesWithoutTouchingLive(t *testing.T) {
	old, current := `{"env":{"FOO":"months-ago"}}`, `{"env":{"FOO":"today"}}`
	path := staleClaudeEntryT(t, old, current)
	if !SnapshotStale(serverconfig.ClientClaudeCode) {
		t.Fatal("live 不含我方值时条目应判为陈旧")
	}

	retired, err := RetireStaleSnapshot(serverconfig.ClientClaudeCode)
	if !retired || err != nil {
		t.Fatalf("应按陈旧条目处理, got retired=%t err=%v", retired, err)
	}
	if got := mustReadT(t, path); got != current {
		t.Fatalf("live 被改动: %q", got)
	}
	if captured, _, _ := SnapshotInfo(serverconfig.ClientClaudeCode); captured {
		t.Fatal("条目应已删除")
	}
	if _, err := os.Stat(filepath.Join(originalDirPath(), "claude-settings.json")); !os.IsNotExist(err) {
		t.Fatalf("快照文件应已删除: %v", err)
	}
	if archived := archivedSnapshotsT(t, "claude-settings.json"); len(archived) != 1 || archived[0] != old {
		t.Fatalf("旧快照应挪进归档: %q", archived)
	}
}

// live 仍带我方值或读不了时都不是陈旧条目:什么也不做,交给原有恢复路径。
func TestRetireStaleSnapshotSkipsEntryStillInUse(t *testing.T) {
	setTempHome(t)
	path, _ := claudeSettingsPath()
	writeFileT(t, path, `{"env":{"FOO":"bar"}}`)
	applyClaudeForTest(t)
	for name, live := range map[string]string{"仍是接管态": mustReadT(t, path), "无法解析": `{half written`} {
		writeFileT(t, path, live)
		if SnapshotStale(serverconfig.ClientClaudeCode) {
			t.Fatalf("%s:不应判为陈旧", name)
		}
		retired, err := RetireStaleSnapshot(serverconfig.ClientClaudeCode)
		if retired || err != nil {
			t.Fatalf("%s:不应处理, got retired=%t err=%v", name, retired, err)
		}
		if captured, _, _ := SnapshotInfo(serverconfig.ClientClaudeCode); !captured {
			t.Fatalf("%s:条目不能被删", name)
		}
	}
	if archived := archivedSnapshotsT(t, "claude-settings.json"); len(archived) != 0 {
		t.Fatalf("不应归档任何快照: %q", archived)
	}
}

// 归档失败时条目与快照文件原样保留,并且报告「已按陈旧条目处理」,调用方据此不再拿旧快照恢复。
func TestRetireStaleSnapshotKeepsEntryWhenArchiveFails(t *testing.T) {
	staleClaudeEntryT(t, `{"env":{"FOO":"months-ago"}}`, `{"env":{"FOO":"today"}}`)
	writeFileT(t, backupsDirPath(), "不是目录")

	retired, err := RetireStaleSnapshot(serverconfig.ClientClaudeCode)
	if !retired || err == nil {
		t.Fatalf("归档失败应报错且仍算陈旧, got retired=%t err=%v", retired, err)
	}
	if captured, _, _ := SnapshotInfo(serverconfig.ClientClaudeCode); !captured {
		t.Fatal("归档失败时条目必须保留")
	}
	if got := snapshotBytesT(t, "claude-settings.json"); got != `{"env":{"FOO":"months-ago"}}` {
		t.Fatalf("归档失败时快照文件必须保留: %q", got)
	}
}
