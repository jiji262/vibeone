package client

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectLocalClaudeAccount(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// 无文件 → 未检测到
	if info := detectLocalClaudeAccount(); info.Detected {
		t.Fatalf("无文件不应检测到: %+v", info)
	}
	path := filepath.Join(home, ".claude.json")
	// 非法 JSON → 降级未检测到,绝不报错
	if err := os.WriteFile(path, []byte(`{broken`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if info := detectLocalClaudeAccount(); info.Detected {
		t.Fatal("非法 JSON 应降级未检测到")
	}
	// 含 oauthAccount → 检测到,带 organizationType 元数据
	body := `{"oauthAccount":{"organizationType":"claude_pro","emailAddress":"x@example.com"}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	info := detectLocalClaudeAccount()
	if !info.Detected || info.OrganizationType != "claude_pro" {
		t.Fatalf("应检测到 claude_pro: %+v", info)
	}
	// oauthAccount 缺 organizationType → Detected=true 但类型为空
	if err := os.WriteFile(path, []byte(`{"oauthAccount":{}}`), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	info = detectLocalClaudeAccount()
	if !info.Detected || info.OrganizationType != "" {
		t.Fatalf("缺 organizationType 应为空: %+v", info)
	}
}
