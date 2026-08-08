package client

import (
	"os"
	"path/filepath"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// TestClientInstalledProbesHomeDir 用临时目录探测,绝不触碰真实 ~/.claude / ~/.codex。
func TestClientInstalledProbesHomeDir(t *testing.T) {
	home := t.TempDir()
	if clientInstalled(home, serverconfig.ClientClaudeCode) {
		t.Fatal("目录不存在时应返回未安装")
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if !clientInstalled(home, serverconfig.ClientClaudeCode) {
		t.Fatal(".claude 目录存在时应返回已安装")
	}
	if clientInstalled(home, serverconfig.ClientCodex) {
		t.Fatal(".codex 不存在时应返回未安装")
	}
	if clientInstalled(home, "grok") || clientInstalled("", serverconfig.ClientCodex) {
		t.Fatal("未知客户端或空 home 应返回未安装")
	}
	// 同名普通文件不算安装
	if err := os.WriteFile(filepath.Join(home, ".codex"), []byte("x"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if clientInstalled(home, serverconfig.ClientCodex) {
		t.Fatal(".codex 是普通文件时应返回未安装")
	}
}
