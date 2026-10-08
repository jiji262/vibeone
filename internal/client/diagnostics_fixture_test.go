package client

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	backend "cursor/internal/backend"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/codexauth"
	"cursor/internal/cursoraccount"
	"cursor/internal/license"
	"cursor/internal/usage"
	"cursor/internal/usage/otel"
)

// diagnosticCredential 是夹具里的一种凭据:kind 用于变异检验时定位,value 绝不能出现在诊断信息里。
type diagnosticCredential struct {
	kind  string
	value string
}

// 精确来源类凭据的取值刻意避开 sk-、eyJ、Bearer、api-key 这些形态:
// 只能靠对应来源的精确替换遮住,删掉任一来源,对应条目就会漏出来。
var exactDiagnosticCredentials = []diagnosticCredential{
	{"provider-apiKey", "prov-key-ALPHA-1234567"},
	{"provider-apiKey-anthropic", "prov-key-OSCAR-7654321"},
	{"provider-custom-header", "hdr-secret-BRAVO-98765"},
	// 取值里嵌着上游 host:隐藏地址必须在脱敏之后做,先换掉 host 会让这条精确替换对不上而漏出后半段。
	{"provider-custom-header-with-host", diagnosticSecretHost + ":hdr-pass-ROMEO-31"},
	{"codex-oauth-token", "codex-oauth-CHARLIE-24680"},
	{"license-key", "VBON-ABCD-EFGH-JKMN-PQRS"},
	{"license-key-normalized", "VBONABCDEFGHJKMNPQRS"},
	{"license-long-payload", "lic-long-payload-DELTA-1357"},
	{"license-long-signature", "lic-long-sig-ECHO-8642"},
	{"license-short-payload", "lic-short-payload-FOXTROT-97"},
	{"license-short-signature", "lic-short-sig-GOLF-3100"},
	{"cursor-access-token", "cursor-access-HOTEL-1122"},
	{"cursor-refresh-token", "cursor-refresh-INDIA-3344"},
}

// shapeDiagnosticCredentials 只能靠形态规则遮住:line 写进日志,value 是必须消失的那一段。
var shapeDiagnosticCredentials = []struct {
	diagnosticCredential
	line string
}{
	{diagnosticCredential{"bearer", "opaque-bearer-JULIET-5566"}, "Authorization: Bearer opaque-bearer-JULIET-5566 rejected"},
	{diagnosticCredential{"sk-prefix", "sk-proj-KILO0123456789"}, "key sk-proj-KILO0123456789 rejected"},
	{diagnosticCredential{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0.c2lnLUxJTUE"}, "token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJ4In0.c2lnLUxJTUE expired"},
	{diagnosticCredential{"x-api-key", "hdrval-MIKE-7788"}, "header x-api-key: hdrval-MIKE-7788 rejected"},
	// 日志把 JSON 正文当字符串打出来时引号带反斜杠转义,头名与取值之间多了 \"。
	{diagnosticCredential{"x-api-key-json-escaped", "hdrval-ZULU-4455"}, `body="{\"x-api-key\":\"hdrval-ZULU-4455\"}"`},
	{diagnosticCredential{"url-query", "QUERY-NOVEMBER-9900"}, `Get "https://api.example.test/v1/models?key=QUERY-NOVEMBER-9900&x=1": EOF`},
	// 上游错误体、用户配置与第三方日志里的等价写法:名字变体、userinfo、ws 的 query、Basic、JSON 转义的 URL。
	{diagnosticCredential{"api_key-env", "uscore-TANGO-1357"}, "env OPENAI_API_KEY=uscore-TANGO-1357 is set"},
	{diagnosticCredential{"apiKey-json", "nosep-UNIFORM-2468"}, `{"apiKey":"nosep-UNIFORM-2468","model":"gpt-5"}`},
	{diagnosticCredential{"api_key-query", "query-VICTOR-3579"}, "GET /v1/models?api_key=query-VICTOR-3579&model=gpt-5 HTTP/1.1"},
	{diagnosticCredential{"api-key-backslash", "tail-WHISKEY-9135"}, `header x-api-key: head\tail-WHISKEY-9135 rejected`},
	{diagnosticCredential{"url-userinfo", "userinfo-XRAY-4680"}, "proxy http://alice:userinfo-XRAY-4680@proxy.local:8080 refused"},
	{diagnosticCredential{"wss-query", "wsquery-YANKEE-5791"}, `dial "wss://api.example.test/v1/responses?token=wsquery-YANKEE-5791": bad handshake`},
	{diagnosticCredential{"json-escaped-url-query", "escurl-TANGO-8024"}, `{\"url\":\"https:\/\/api.example.test\/v1\/m?key=escurl-TANGO-8024\"}`},
	// base64("alice:basic-UNIFORM-6802"):Basic 凭据。
	{diagnosticCredential{"basic", "YWxpY2U6YmFzaWMtVU5JRk9STS02ODAy"}, "Authorization: Basic YWxpY2U6YmFzaWMtVU5JRk9STS02ODAy rejected"},
	{diagnosticCredential{"bearer-colon", "colon-bearer-VICTOR-7913"}, "Authorization: Bearer:colon-bearer-VICTOR-7913 rejected"},
}

const (
	diagnosticSecretHost  = "api.secret-host.example"
	diagnosticSecretPath  = "/v1/secret-path"
	diagnosticPlainMarker = "plain-diagnostic-marker stays intact"
	// diagnosticModelsHost 只出现在渠道的「获取模型列表」地址里。
	diagnosticModelsHost = "catalog.models-host.example"
	// diagnosticSummaryHost 只出现在最近失败摘要的上游 host 里,配置里没有。
	diagnosticSummaryHost = "corp-gw.summary-host.example"
)

type diagnosticFixture struct {
	service  *ProxyService
	logsRoot string
	// exact 是只能靠精确来源遮住的凭据;credentials 再加上形态类凭据,是诊断信息里一个都不能有的全集。
	exact       []diagnosticCredential
	credentials []diagnosticCredential
}

// newDiagnosticFixture 在临时 HOME 下落齐每一种凭据的真实存放位置:config.yaml、~/.codex/auth.json、
// usage 根下的 otel.token、license.json 与 Cursor 账号凭据,走生产代码的读取路径,而不是直接注入秘密列表。
func newDiagnosticFixture(t *testing.T) diagnosticFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatalf("EnsureAssistantHome: %v", err)
	}
	dir := t.TempDir()
	service := &ProxyService{logsRoot: dir}
	service.backendHost = newDiagnosticBackendHost(t, dir, diagnosticFixtureConfig())
	service.license = newDiagnosticLicense(t, dir)
	service.cursorAccount = newDiagnosticCursorAccount(t, dir)
	writeDiagnosticCodexAuth(t, home)
	exact := append([]diagnosticCredential(nil), exactDiagnosticCredentials...)
	exact = append(exact, writeDiagnosticOTelToken(t)...)
	credentials := append([]diagnosticCredential(nil), exact...)
	for _, shape := range shapeDiagnosticCredentials {
		credentials = append(credentials, shape.diagnosticCredential)
	}
	return diagnosticFixture{service: service, logsRoot: dir, exact: exact, credentials: credentials}
}

func newDiagnosticBackendHost(t *testing.T, dir string, cfg serverconfig.Config) *backend.Host {
	t.Helper()
	store := serverconfig.NewStore(filepath.Join(dir, "config.yaml"), dir)
	if _, err := store.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save fixture config: %v", err)
	}
	host, err := backend.NewHost(store, nil)
	if err != nil {
		t.Fatalf("new backend host: %v", err)
	}
	return host
}

func diagnosticFixtureConfig() serverconfig.Config {
	openaiModel := func(id, endpoint string, enabled bool) serverconfig.ProviderModelConfig {
		return serverconfig.ProviderModelConfig{ModelID: id, Enabled: enabled, ReasoningEffort: "medium", OpenAIEndpoint: endpoint}
	}
	cfg := serverconfig.DefaultConfig()
	cfg.Providers = []serverconfig.ProviderConfig{
		{ID: "prov-alpha", DisplayName: "Alpha", Type: "openai", BaseURL: "https://" + diagnosticSecretHost + diagnosticSecretPath,
			APIKey: "prov-key-ALPHA-1234567", ModelsURL: "https://" + diagnosticModelsHost + "/v1/models",
			CustomHeadersEnabled: true,
			CustomHeadersJSON:    `{"X-Team-Token":"hdr-secret-BRAVO-98765","X-Upstream-Auth":"` + diagnosticSecretHost + `:hdr-pass-ROMEO-31"}`,
			Models: []serverconfig.ProviderModelConfig{
				openaiModel("gpt-diag-1", "/v1/responses", true), openaiModel("gpt-diag-2", "/v1/chat/completions", false)}},
		{ID: "prov-local", DisplayName: "本机 Codex", Type: "openai", BaseURL: "https://chatgpt.example/backend-api/codex",
			CredentialSource: serverconfig.CredentialSourceLocalCodex,
			Models:           []serverconfig.ProviderModelConfig{openaiModel("gpt-local", "/v1/responses", true)}},
		{ID: "prov-anthropic", DisplayName: "Anthropic", Type: "anthropic", BaseURL: "https://anthropic." + diagnosticSecretHost,
			APIKey: "prov-key-OSCAR-7654321",
			Models: []serverconfig.ProviderModelConfig{{ModelID: "claude-diag-sonnet", Enabled: true}}},
	}
	cfg.Clients = map[string]serverconfig.ClientBindingConfig{
		serverconfig.ClientClaudeCode: {Enabled: true, PrimaryProviderID: "prov-anthropic"},
		serverconfig.ClientCodex:      {Enabled: false, PrimaryProviderID: "prov-alpha"},
	}
	return cfg
}

func newDiagnosticLicense(t *testing.T, dir string) *license.Manager {
	t.Helper()
	path := filepath.Join(dir, "license.json")
	writeDiagnosticJSON(t, path, map[string]any{
		"licenseKey":  "VBON-ABCD-EFGH-JKMN-PQRS",
		"longLicense": map[string]string{"payload": "lic-long-payload-DELTA-1357", "signature": "lic-long-sig-ECHO-8642"},
		"shortToken":  map[string]string{"payload": "lic-short-payload-FOXTROT-97", "signature": "lic-short-sig-GOLF-3100"},
	})
	return license.NewManager(path, nil, "0.0.0-test")
}

func newDiagnosticCursorAccount(t *testing.T, dir string) *cursoraccount.Manager {
	t.Helper()
	path := filepath.Join(dir, "cursor-account.json")
	writeDiagnosticJSON(t, path, map[string]string{
		"accessToken": "cursor-access-HOTEL-1122", "refreshToken": "cursor-refresh-INDIA-3344", "authId": "auth0|diag",
	})
	return cursoraccount.NewManager(path, nil)
}

// writeDiagnosticCodexAuth 落一份 live auth.json 并刷新 codexauth 的进程级缓存;收尾时删掉再刷新一次,
// 不把夹具 token 留给同包的其他测试。
func writeDiagnosticCodexAuth(t *testing.T, home string) {
	t.Helper()
	path := filepath.Join(home, ".codex", "auth.json")
	writeDiagnosticJSON(t, path, map[string]any{
		"tokens": map[string]string{"access_token": "codex-oauth-CHARLIE-24680", "account_id": "acct-diag"},
	})
	codexauth.Load()
	t.Cleanup(func() {
		_ = os.Remove(path)
		codexauth.Load()
	})
}

// writeDiagnosticOTelToken 写一份固定取值的本机 OTLP 主令牌,返回主令牌与派生出的两份来源令牌。
// 固定取值让派生结果可复现,不会偶然撞上 sk- 这类形态规则而让精确来源的变异检验漏检。
func writeDiagnosticOTelToken(t *testing.T) []diagnosticCredential {
	t.Helper()
	master := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, 32))
	path := appdata.UsageOTelTokenPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(master), 0o600); err != nil {
		t.Fatal(err)
	}
	derived, err := otel.DeriveSourceTokens(master)
	if err != nil {
		t.Fatal(err)
	}
	credentials := []diagnosticCredential{{"otel-master-token", master}}
	for source, token := range derived {
		credentials = append(credentials, diagnosticCredential{"otel-source-token-" + string(source), token})
	}
	return credentials
}

func writeDiagnosticJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// writeDiagnosticAppLog 把每一种凭据各写进 app.log 的一行,外加一行必须原样保留的普通文本。
func (fixture diagnosticFixture) writeDiagnosticAppLog(t *testing.T) {
	t.Helper()
	lines := []string{"2026/10/08 12:00:00 [INFO] " + diagnosticPlainMarker}
	for _, credential := range fixture.exact {
		lines = append(lines, "2026/10/08 12:00:01 [ERROR] upstream said "+credential.value+" in context")
	}
	for _, shape := range shapeDiagnosticCredentials {
		lines = append(lines, "2026/10/08 12:00:02 [ERROR] "+shape.line)
	}
	writeDiagnosticLogLines(t, fixture.logsRoot, lines)
}

func writeDiagnosticLogLines(t *testing.T, logsRoot string, lines []string) {
	t.Helper()
	data := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(logsRoot, "app.log"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// diagnosticUsageHealth 返回带凭据片段的用量 health,确认 lastError 也过脱敏器。
func diagnosticUsageHealth() (usage.Health, error) {
	return usage.Health{
		Agent:   usage.AgentHealth{Running: true, LastError: "agent failed using prov-key-ALPHA-1234567"},
		Sources: []usage.SourceHealth{{SourceID: "claude-code", Status: "failed", LastError: "scan failed lic-long-sig-ECHO-8642"}},
	}, nil
}
