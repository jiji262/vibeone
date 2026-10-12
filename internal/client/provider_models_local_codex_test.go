package client

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
)

// fakeCodexJWT 构造结构合法、签名随意的 JWT,exp 与 chatgpt_plan_type 放在
// 嵌套 auth claim 下,与真实 token 布局一致。测试绝不使用真实凭据。
func fakeCodexJWT(t *testing.T, exp int64, planType string) string {
	t.Helper()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	payload, err := json.Marshal(map[string]any{
		"exp":                         exp,
		"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": planType},
	})
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + ".fake-signature"
}

// writeCodexAuthFixture 在临时 HOME 下伪造 ~/.codex/auth.json(0600)。
func writeCodexAuthFixture(t *testing.T, home string, accessToken string) {
	t.Helper()
	dir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	payload := map[string]any{
		"auth_mode":      "chatgpt",
		"OPENAI_API_KEY": nil,
		"tokens": map[string]any{
			"id_token":      "fake-id-token",
			"access_token":  accessToken,
			"refresh_token": "fake-refresh-token",
			"account_id":    "acct_fixture",
		},
		"last_refresh": "2026-08-01T00:00:00Z",
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		t.Fatalf("marshal auth: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), data, 0o600); err != nil {
		t.Fatalf("write auth: %v", err)
	}
}

func loginLocalCodexFixture(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	token := fakeCodexJWT(t, time.Now().Add(24*time.Hour).Unix(), "pro")
	writeCodexAuthFixture(t, home, token)
	codexauth.Load()
	return token
}

func TestDiscoverLocalCodexSkipsAPIKeyCheckAndGuidesLogin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	codexauth.Load()
	service := &ProxyService{}
	_, err := service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "openai", CredentialSource: "local-codex",
	})
	if err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Fatalf("未登录应引导 codex login 而非报密钥为空,得到 %v", err)
	}
	_, err = service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "anthropic", CredentialSource: "local-codex",
	})
	if err == nil || !strings.Contains(err.Error(), "openai") {
		t.Fatalf("anthropic + local-codex 应拒绝,得到 %v", err)
	}
}

func TestDiscoverLocalCodexFetchesPrivateEndpoint(t *testing.T) {
	token := loginLocalCodexFixture(t)
	var gotAuth, gotVersion string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotVersion = r.URL.Query().Get("client_version")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-5.6-luna","display_name":"GPT-5.6 Luna"},{"id":"gpt-5.5"},"gpt-5.4"]}`))
	}))
	defer upstream.Close()
	localCodexModelsURLOverride = upstream.URL
	defer func() { localCodexModelsURLOverride = "" }()

	service := &ProxyService{}
	result, err := service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "openai", CredentialSource: "local-codex",
	})
	if err != nil {
		t.Fatalf("discover: %v", err)
	}
	if gotAuth != "Bearer "+token {
		t.Fatalf("鉴权头 = %q", gotAuth)
	}
	if gotVersion == "" {
		t.Fatal("client_version 参数不能缺失(缺失上游即 400)")
	}
	ids := make([]string, 0, len(result.Models))
	for _, model := range result.Models {
		ids = append(ids, model.ID)
	}
	// 按 displayName 小写排序:gpt-5.4 < gpt-5.5 < gpt-5.6 luna
	want := []string{"gpt-5.4", "gpt-5.5", "gpt-5.6-luna"}
	for index := range want {
		if ids[index] != want[index] {
			t.Fatalf("模型解析/排序不对: %v", ids)
		}
	}
}

func TestDiscoverLocalCodexReloadsCredentials(t *testing.T) {
	for _, source := range []string{"live", "snapshot"} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			livePath := filepath.Join(home, ".codex", "auth.json")
			authPath := livePath
			if source == "snapshot" {
				authPath = filepath.Join(appdata.UsageClientOriginalRootPath(), "codex-auth.json")
				if err := os.MkdirAll(filepath.Dir(authPath), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			writeLogin := func(token string) {
				writeCodexAuthFixture(t, home, token)
				if source == "snapshot" {
					if err := os.Rename(livePath, authPath); err != nil {
						t.Fatal(err)
					}
					placeholder := []byte(`{"OPENAI_API_KEY":"` + serverconfig.RelayPlaceholderKey + `"}`)
					if err := os.WriteFile(livePath, placeholder, 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			readFile := func(path string) []byte {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return data
			}
			oldToken := fakeCodexJWT(t, time.Now().Add(time.Hour).Unix(), "pro")
			newToken := fakeCodexJWT(t, time.Now().Add(24*time.Hour).Unix(), "plus")
			writeLogin(oldToken)
			if state := codexauth.Load(); state.Source != source || codexauth.Token() != oldToken {
				t.Fatalf("initial credentials not cached from %s: %+v", source, state)
			}
			codexauth.MarkInvalid()
			writeLogin(newToken)
			beforeAuth, beforeLive := readFile(authPath), readFile(livePath)
			var gotAuth []string
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAuth = append(gotAuth, r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"models":["gpt-5.4"]}`))
			}))
			defer upstream.Close()
			localCodexModelsURLOverride = upstream.URL
			defer func() { localCodexModelsURLOverride = "" }()
			service := &ProxyService{}
			request := ProviderModelDiscoveryRequest{Type: "openai", CredentialSource: "local-codex"}
			if _, err := service.DiscoverProviderModels(request); err != nil {
				t.Fatalf("discover after re-login: %v", err)
			}
			if len(gotAuth) != 1 || gotAuth[0] != "Bearer "+newToken {
				t.Fatal("discovery did not use the new login token")
			}
			if state := codexauth.Status(); state.Status != codexauth.StatusOK || state.Source != source {
				t.Fatalf("re-login did not clear invalidation: %+v", state)
			}
			if !bytes.Equal(readFile(authPath), beforeAuth) || !bytes.Equal(readFile(livePath), beforeLive) {
				t.Fatal("discovery modified credential files")
			}
			if err := os.Remove(authPath); err != nil {
				t.Fatal(err)
			}
			if _, err := service.DiscoverProviderModels(request); err == nil || !strings.Contains(err.Error(), "codex login") {
				t.Fatalf("removed credentials should guide login: %v", err)
			}
			if len(gotAuth) != 1 || codexauth.Token() != "" {
				t.Fatal("removed credentials still used a cached token")
			}
			if _, err := os.Stat(authPath); !os.IsNotExist(err) {
				t.Fatalf("discovery recreated removed credentials: %v", err)
			}
			if source == "snapshot" && !bytes.Equal(readFile(livePath), beforeLive) {
				t.Fatal("discovery modified the managed live placeholder")
			}
		})
	}
}

func TestDiscoverLocalCodex401MarksInvalidated(t *testing.T) {
	loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"token_invalidated"}`))
	}))
	defer upstream.Close()
	localCodexModelsURLOverride = upstream.URL
	defer func() { localCodexModelsURLOverride = "" }()

	service := &ProxyService{}
	_, err := service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "openai", CredentialSource: "local-codex",
	})
	if err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Fatalf("401 应引导重新登录,得到 %v", err)
	}
	if state := codexauth.Status(); state.Status != codexauth.StatusInvalidated {
		t.Fatalf("应标记 invalidated,得到 %s", state.Status)
	}
}

func TestDiscoverLocalCodexRedactsTokenInErrors(t *testing.T) {
	token := loginLocalCodexFixture(t)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"forbidden for bearer ` + token + `"}}`))
	}))
	defer upstream.Close()
	localCodexModelsURLOverride = upstream.URL
	defer func() { localCodexModelsURLOverride = "" }()

	service := &ProxyService{}
	_, err := service.DiscoverProviderModels(ProviderModelDiscoveryRequest{
		Type: "openai", CredentialSource: "local-codex",
	})
	if err == nil {
		t.Fatal("403 应报错")
	}
	if strings.Contains(err.Error(), token) {
		t.Fatalf("错误文案泄漏 token: %v", err)
	}
	if !strings.Contains(err.Error(), "[REDACTED]") {
		t.Fatalf("错误文案应打码: %v", err)
	}
}

func TestParseLocalCodexModelListToleratesShapes(t *testing.T) {
	models, err := parseLocalCodexModelList([]byte(
		`{"models":["gpt-5.4",{"slug":"gpt-5.5"},{"id":"gpt-5.5"},{"note":"无可识别字段"},{"model":"m1","title":"M One"}]}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	// gpt-5.5 去重、无可识别字段条目跳过 → 3 条
	if len(models) != 3 {
		t.Fatalf("models = %#v", models)
	}
	if _, err := parseLocalCodexModelList([]byte(`{"data":[]}`)); err == nil {
		t.Fatal("缺少 models 数组应报错")
	}
	if _, err := parseLocalCodexModelList([]byte(`{"models":[]}`)); err == nil {
		t.Fatal("空模型列表应报错")
	}
}
