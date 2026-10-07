package relay

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	serverconfig "cursor/internal/backend/server/config"
)

// TestRelayManagedPathClassifiesRoutes 是单一判据的表驱动测试:客户端路由、子路径、端点类别与形态。
func TestRelayManagedPathClassifiesRoutes(t *testing.T) {
	claude, codex := serverconfig.ClientClaudeCode, serverconfig.ClientCodex
	cases := []struct {
		path, client, rest, shape string
		kind                      relayPathKind
	}{
		{"/claude/v1/messages", claude, "/v1/messages", "", pathCompletion},
		{"/claude/v1/messages/", claude, "/v1/messages/", "", pathCompletion},
		{"/claude/v1/messages/count_tokens", claude, "/v1/messages/count_tokens", "", pathCountTokens},
		{"/claude/v1/models", claude, "/v1/models", "", pathModels},
		{"/claude/api/event_logging/batch", claude, "/api/event_logging/batch", "", pathOther},
		{"/claude/", claude, "/", "", pathOther},
		{"/codex/v1/responses", codex, "/v1/responses", "/v1/responses", pathCompletion},
		{"/codex/v1/chat/completions", codex, "/v1/chat/completions", "/v1/chat/completions", pathCompletion},
		{"/codex/v1/models", codex, "/v1/models", "", pathModels},
		{"/codex/v1/responses/compact", codex, "/v1/responses/compact", "", pathOther},
		{"/healthz", "", "", "", pathOther},
		{"/v1/messages", "", "", "", pathOther},
		{"/claude", "", "", "", pathOther},
		{"/claudex/v1/messages", "", "", "", pathOther},
		{"/codexx/v1/responses", "", "", "", pathOther},
	}
	for _, tc := range cases {
		got := relayManagedPath(http.MethodPost, tc.path, false)
		if got.client != tc.client || got.rest != tc.rest || got.shape != tc.shape || got.kind != tc.kind {
			t.Errorf("relayManagedPath(%q) = client=%q rest=%q shape=%q kind=%q, want client=%q rest=%q shape=%q kind=%q",
				tc.path, got.client, got.rest, got.shape, got.kind, tc.client, tc.rest, tc.shape, tc.kind)
		}
	}
}

// TestRelayPathKeepsLegacyForwardDecisions 是旧行为钉子:收口前三处各自的判据
// (Claude 补帧只认 /v1/messages 可带一个尾斜杠、Claude 调参认以 /v1/messages 结尾、
// Codex 形态按去掉全部尾斜杠后的后缀)逐条保持,边角路径上的差异也照旧。
func TestRelayPathKeepsLegacyForwardDecisions(t *testing.T) {
	claudeCases := []struct {
		rest   string
		frame  streamFailureShape
		tuning bool
	}{
		{"/v1/messages", anthropicFailureFrame, true},
		{"/v1/messages/", anthropicFailureFrame, false},
		{"/v1/messages//", noFailureFrame, false},
		{"/x/v1/messages", noFailureFrame, true},
		{"/v1/messages/count_tokens", noFailureFrame, false},
		{"/v1/models", noFailureFrame, false},
		{"/", noFailureFrame, false},
	}
	for _, tc := range claudeCases {
		got := relayManagedPath(http.MethodPost, "/claude"+tc.rest, false)
		if got.failureShape() != tc.frame || got.anthropicTuning != tc.tuning {
			t.Errorf("claude %q: frame=%v tuning=%t, want frame=%v tuning=%t",
				tc.rest, got.failureShape(), got.anthropicTuning, tc.frame, tc.tuning)
		}
	}
	codexCases := []struct {
		rest, shape string
		frame       streamFailureShape
	}{
		{"/v1/responses", "/v1/responses", responsesFailureFrame},
		{"/v1/responses/", "/v1/responses", responsesFailureFrame},
		{"/v1/responses//", "/v1/responses", responsesFailureFrame},
		{"/responses", "/v1/responses", responsesFailureFrame},
		{"/v1/chat/completions/", "/v1/chat/completions", chatFailureFrame},
		{"/x/chat/completions", "/v1/chat/completions", chatFailureFrame},
		{"/v1/responses/compact", "", noFailureFrame},
		{"/v1/responsesx", "", noFailureFrame},
		{"/v1/models", "", noFailureFrame},
	}
	for _, tc := range codexCases {
		got := relayManagedPath(http.MethodPost, "/codex"+tc.rest, false)
		if got.shape != tc.shape || got.failureShape() != tc.frame || got.anthropicTuning {
			t.Errorf("codex %q: shape=%q frame=%v tuning=%t, want shape=%q frame=%v",
				tc.rest, got.shape, got.failureShape(), got.anthropicTuning, tc.shape, tc.frame)
		}
	}
}

// relayRouteLiteral 判定字符串字面量是不是客户端路由前缀(或以它开头的路径)。
func relayRouteLiteral(value string) bool {
	for _, root := range []string{"/claude", "/codex"} {
		if value == root || strings.HasPrefix(value, root+"/") {
			return true
		}
	}
	return false
}

// TestRelayRoutePrefixesOnlyInPathsGo 守住单一判据:客户端路由前缀只能出现在 paths.go,
// guard、诊断摘要、转发与用量捕获都经它判路径,不各自比较前缀或截取子路径。
func TestRelayRoutePrefixesOnlyInPathsGo(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	fileSet := token.NewFileSet()
	checked := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") || path == "paths.go" {
			continue
		}
		parsed, err := parser.ParseFile(fileSet, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		checked++
		ast.Inspect(parsed, func(node ast.Node) bool {
			literal, ok := node.(*ast.BasicLit)
			if !ok || literal.Kind != token.STRING {
				return true
			}
			if value, err := strconv.Unquote(literal.Value); err == nil && relayRouteLiteral(value) {
				t.Errorf("%s 出现客户端路由前缀 %s;路径判据只在 paths.go", fileSet.Position(literal.Pos()), literal.Value)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("没有扫描到任何源文件,静态守卫空转")
	}
}
