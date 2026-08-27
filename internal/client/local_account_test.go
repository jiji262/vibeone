package client

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalAccountStatusDoesNotExposeClaudeMetadata(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	claudeMetadata := `{"oauthAccount":{"organizationType":"claude_pro","emailAddress":"x@example.com"}}`
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(claudeMetadata), 0o600); err != nil {
		t.Fatalf("write Claude metadata: %v", err)
	}

	payload, err := json.Marshal((&ProxyService{}).GetLocalAccountStatus())
	if err != nil {
		t.Fatalf("marshal local account status: %v", err)
	}
	if strings.Contains(string(payload), `"claude"`) || strings.Contains(string(payload), "x@example.com") {
		t.Fatalf("本机账号状态不应暴露 Claude 检测结果: %s", payload)
	}
	if !strings.Contains(string(payload), `"codex"`) {
		t.Fatalf("本机 Codex 状态仍应保留: %s", payload)
	}
}
