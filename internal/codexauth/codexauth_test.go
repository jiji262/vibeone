package codexauth

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	serverconfig "cursor/internal/backend/server/config"
)

// setTempHome 把 HOME 指向临时目录,绝不触碰真实 ~/.codex、~/.vibeone。
func setTempHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

// fakeJWT 用 base64 手工拼伪 JWT(header.payload.signature),payload 为给定 claims。
func fakeJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	encode := base64.RawURLEncoding.EncodeToString
	return encode([]byte(`{"alg":"RS256"}`)) + "." + encode(payload) + ".sig"
}

// writeAuthT 建目录并写 auth.json 形态文件。
func writeAuthT(t *testing.T, path string, value map[string]any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal auth: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func testLivePath(home string) string {
	return filepath.Join(home, ".codex", "auth.json")
}

// testSnapshotPath 直接复用被测包的 snapshotPath():数据根目录名由 internal/appdata
// 决定,测试不再自己拼字面量,免得改名时两处不同步。
func testSnapshotPath() string {
	return snapshotPath()
}

func TestLoadNotLoggedInWhenNoFiles(t *testing.T) {
	setTempHome(t)
	state := Load()
	if state.Status != StatusNotLoggedIn || state.Source != "" {
		t.Fatalf("无文件应为 not-logged-in: %+v", state)
	}
	if Token() != "" {
		t.Fatal("无凭据 Token 应为空")
	}
}

func TestLoadLiveTokens(t *testing.T) {
	home := setTempHome(t)
	exp := time.Now().Add(time.Hour).Unix()
	token := fakeJWT(t, map[string]any{"exp": exp, "chatgpt_plan_type": "pro"})
	writeAuthT(t, testLivePath(home), map[string]any{
		"OPENAI_API_KEY": "sk-real",
		"tokens":         map[string]any{"access_token": token, "account_id": "acc-1"},
	})
	state := Load()
	if state.Status != StatusOK || state.PlanType != "pro" || state.AccountID != "acc-1" ||
		state.ExpiresAtUnix != exp || state.Source != "live" {
		t.Fatalf("live 状态不对: %+v", state)
	}
	if Token() != token {
		t.Fatal("Token 应返回 access_token")
	}
}

func TestLoadNestedPlanTypeClaim(t *testing.T) {
	home := setTempHome(t)
	token := fakeJWT(t, map[string]any{
		"exp":                         time.Now().Add(time.Hour).Unix(),
		"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "plus"},
	})
	writeAuthT(t, testLivePath(home), map[string]any{"tokens": map[string]any{"access_token": token}})
	if state := Load(); state.PlanType != "plus" {
		t.Fatalf("嵌套 planType 未取到: %+v", state)
	}
}

func TestLoadExpired(t *testing.T) {
	home := setTempHome(t)
	token := fakeJWT(t, map[string]any{"exp": time.Now().Add(-time.Hour).Unix()})
	writeAuthT(t, testLivePath(home), map[string]any{"tokens": map[string]any{"access_token": token}})
	if state := Load(); state.Status != StatusExpired {
		t.Fatalf("过期 JWT 应为 expired: %+v", state)
	}
}

func TestLoadFallsBackToSnapshotWhenLivePlaceholder(t *testing.T) {
	home := setTempHome(t)
	// live 是接管占位(无 tokens 段),真实凭据被接管引擎整份保留在快照里
	writeAuthT(t, testLivePath(home), map[string]any{"OPENAI_API_KEY": serverconfig.RelayPlaceholderKey})
	token := fakeJWT(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix(), "chatgpt_plan_type": "pro"})
	writeAuthT(t, testSnapshotPath(), map[string]any{
		"tokens": map[string]any{"access_token": token, "account_id": "acc-2"},
	})
	state := Load()
	if state.Status != StatusOK || state.Source != "snapshot" || state.AccountID != "acc-2" {
		t.Fatalf("应回退接管快照: %+v", state)
	}
	if Token() != token {
		t.Fatalf("Token 永不返回占位 key: %q", Token())
	}
}

func TestMarkInvalidAndRecovery(t *testing.T) {
	home := setTempHome(t)
	first := fakeJWT(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix(), "jti": "a"})
	writeAuthT(t, testLivePath(home), map[string]any{"tokens": map[string]any{"access_token": first}})
	if state := Load(); state.Status != StatusOK {
		t.Fatalf("前置失败: %+v", state)
	}
	MarkInvalid()
	if state := Status(); state.Status != StatusInvalidated {
		t.Fatalf("MarkInvalid 后应为 invalidated: %+v", state)
	}
	// token 未变时重新 Load 仍是 invalidated:服务端作废与 JWT exp 无关(约束丙)
	if state := Load(); state.Status != StatusInvalidated {
		t.Fatalf("同 token 重新 Load 应保持 invalidated: %+v", state)
	}
	// 用户重跑 codex login 换了新 token → 状态机自动回正常
	second := fakeJWT(t, map[string]any{"exp": time.Now().Add(time.Hour).Unix(), "jti": "b"})
	writeAuthT(t, testLivePath(home), map[string]any{"tokens": map[string]any{"access_token": second}})
	if state := Load(); state.Status != StatusOK {
		t.Fatalf("换新 token 应回 ok: %+v", state)
	}
}
