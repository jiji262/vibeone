package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// frontendClientBindingsPath 是前端镜像文件;它的文件头写明与本包「双侧镜像铁律」。
const frontendClientBindingsPath = "../../../../frontend/src/state/clientBindings.js"

func readFrontendClientBindings(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile(frontendClientBindingsPath)
	if err != nil {
		t.Fatalf("read %s: %v", frontendClientBindingsPath, err)
	}
	return string(raw)
}

// jsStringConst 取 `export const NAME = "value";` 的 value。
func jsStringConst(t *testing.T, source, name string) string {
	t.Helper()
	match := regexp.MustCompile(`export const ` + name + ` = "([^"]*)";`).FindStringSubmatch(source)
	if match == nil {
		t.Fatalf("前端未找到常量 %s", name)
	}
	return match[1]
}

// jsClientMap 取 `export const NAME = { [CLIENT_X]: <value>, ... };` 的每个值原文。
func jsClientMap(t *testing.T, source, name string) map[string]string {
	t.Helper()
	block := regexp.MustCompile(`(?s)export const ` + name + ` = \{(.*?)\n\};`).FindStringSubmatch(source)
	if block == nil {
		t.Fatalf("前端未找到映射 %s", name)
	}
	result := map[string]string{}
	for _, entry := range regexp.MustCompile(`\[(CLIENT_[A-Z_]+)\]:\s*([^\n]+?),?\n`).FindAllStringSubmatch(block[1]+"\n", -1) {
		result[jsStringConst(t, source, entry[1])] = strings.TrimSpace(entry[2])
	}
	return result
}

func jsStringList(raw string) []string {
	var values []string
	for _, match := range regexp.MustCompile(`"([^"]*)"`).FindAllStringSubmatch(raw, -1) {
		values = append(values, match[1])
	}
	return values
}

// TestFrontendClientBindingsMirrorGo 钉住 Go 与前端的客户端常量逐项一致。
func TestFrontendClientBindingsMirrorGo(t *testing.T) {
	source := readFrontendClientBindings(t)
	if got := jsStringConst(t, source, "CLIENT_CLAUDE_CODE"); got != ClientClaudeCode {
		t.Errorf("CLIENT_CLAUDE_CODE = %q, Go = %q", got, ClientClaudeCode)
	}
	if got := jsStringConst(t, source, "CLIENT_CODEX"); got != ClientCodex {
		t.Errorf("CLIENT_CODEX = %q, Go = %q", got, ClientCodex)
	}
	if got := jsStringConst(t, source, "TIER_ALIAS_PREFIX"); got != TierAliasPrefix {
		t.Errorf("TIER_ALIAS_PREFIX = %q, Go = %q", got, TierAliasPrefix)
	}
	if got := jsStringConst(t, source, "RELAY_PLACEHOLDER_KEY"); got != RelayPlaceholderKey {
		t.Errorf("RELAY_PLACEHOLDER_KEY = %q, Go = %q", got, RelayPlaceholderKey)
	}
	tiers := jsClientMap(t, source, "CLIENT_TIERS")
	providerTypes := jsClientMap(t, source, "CLIENT_PROVIDER_TYPE")
	defaults := jsClientMap(t, source, "CLIENT_DEFAULT_TIER")
	for _, clientID := range []string{ClientClaudeCode, ClientCodex} {
		if got := jsStringList(tiers[clientID]); !slices.Equal(got, ClientTiers(clientID)) {
			t.Errorf("%s tiers: 前端 %v, Go %v", clientID, got, ClientTiers(clientID))
		}
		if got := jsStringList(providerTypes[clientID]); len(got) != 1 || got[0] != ClientProviderType(clientID) {
			t.Errorf("%s provider type: 前端 %v, Go %q", clientID, got, ClientProviderType(clientID))
		}
		if got := jsStringList(defaults[clientID]); len(got) != 1 || got[0] != DefaultTier(clientID) {
			t.Errorf("%s default tier: 前端 %v, Go %q", clientID, got, DefaultTier(clientID))
		}
	}
}

// knownGoClientConsts 登记 Go 侧客户端常量名到取值。Go 没有集中的客户端列表,
// 新增客户端时要同时在这里登记,否则 goClientIDs 会直接失败。
var knownGoClientConsts = map[string]string{"ClientClaudeCode": ClientClaudeCode, "ClientCodex": ClientCodex}

// goClientIDs 从 ClientProviderType 的 case 子句枚举 Go 侧客户端集合(已排序)。
func goClientIDs(t *testing.T) []string {
	t.Helper()
	fn := goFuncDecl(t, "types_client_binding.go", "ClientProviderType")
	var ids []string
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		clause, ok := node.(*ast.CaseClause)
		if !ok {
			return true
		}
		for _, expr := range clause.List {
			ident, isIdent := expr.(*ast.Ident)
			value, known := "", false
			if isIdent {
				value, known = knownGoClientConsts[ident.Name]
			}
			if !known {
				t.Fatalf("ClientProviderType 的 case %T 不是已登记的客户端常量:新增客户端要同时登记 knownGoClientConsts", expr)
			}
			ids = append(ids, value)
		}
		return true
	})
	slices.Sort(ids)
	return ids
}

// jsClientIDs 取前端 CLIENT_IDS 数组的取值(已排序),元素可以是 CLIENT_* 常量或字符串字面量。
func jsClientIDs(t *testing.T, source string) []string {
	t.Helper()
	match := regexp.MustCompile(`export const CLIENT_IDS = \[([^\]]*)\];`).FindStringSubmatch(source)
	if match == nil {
		t.Fatalf("前端未找到 CLIENT_IDS")
	}
	ids := jsStringList(match[1])
	for _, name := range regexp.MustCompile(`CLIENT_[A-Z_]+`).FindAllString(match[1], -1) {
		ids = append(ids, jsStringConst(t, source, name))
	}
	slices.Sort(ids)
	return ids
}

// TestFrontendClientKeySetsMirrorGo 钉住:前端 CLIENT_IDS 与 CLIENT_TIERS / CLIENT_PROVIDER_TYPE /
// CLIENT_DEFAULT_TIER 三张映射的 key 集合都等于 Go 侧客户端集合,任一侧多一个或少一个客户端都会变红。
func TestFrontendClientKeySetsMirrorGo(t *testing.T) {
	source := readFrontendClientBindings(t)
	want := goClientIDs(t)
	if got := jsClientIDs(t, source); !slices.Equal(got, want) {
		t.Errorf("CLIENT_IDS = %v, Go 客户端集合 = %v", got, want)
	}
	for _, name := range []string{"CLIENT_TIERS", "CLIENT_PROVIDER_TYPE", "CLIENT_DEFAULT_TIER"} {
		if got := slices.Sorted(maps.Keys(jsClientMap(t, source, name))); !slices.Equal(got, want) {
			t.Errorf("%s 的 key = %v, Go 客户端集合 = %v", name, got, want)
		}
	}
}

// goFuncDecl 解析本包源码文件 fileName,取出顶层函数 funcName 的声明。
func goFuncDecl(t *testing.T, fileName, funcName string) *ast.FuncDecl {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), fileName, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", fileName, err)
	}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == funcName {
			return fn
		}
	}
	t.Fatalf("%s 中未找到函数 %s", fileName, funcName)
	return nil
}

func stringLiteral(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	value, err := strconv.Unquote(lit.Value)
	return value, err == nil
}

// goCaseStringLiterals 取函数 funcName 里全部 case 子句的字符串字面量。
// case 里出现非字面量(如具名常量)时直接失败:推导不出完整集合,宁可红也不漏比。
func goCaseStringLiterals(t *testing.T, fileName, funcName string) []string {
	t.Helper()
	fn := goFuncDecl(t, fileName, funcName)
	var literals []string
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		clause, ok := node.(*ast.CaseClause)
		if !ok {
			return true
		}
		for _, expr := range clause.List {
			value, ok := stringLiteral(expr)
			if !ok {
				t.Fatalf("%s 的 case 含非字符串字面量 %T,无法从源码推导 Go 集合", funcName, expr)
			}
			literals = append(literals, value)
		}
		return true
	})
	if len(literals) == 0 {
		t.Fatalf("%s 中 %s 没有 case 字符串字面量", fileName, funcName)
	}
	return literals
}

// knownReasoningEffortWords 是已知的推理强度词汇(含 Codex CLI 认的 none/minimal),只当探测候选用,
// 不代表 Go 接受的集合:接受与否一律以编译后的 normalizeReasoningEffort 实际返回为准。
var knownReasoningEffortWords = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

// TestFrontendCodexReasoningEffortsMirrorGo 钉住前端 CLIENT_REASONING_EFFORTS 与 Go 接受的推理强度集合双向一致。
// 候选 = normalizeReasoningEffort 源码里的 case 字面量(抓任意新词) ∪ 已知词汇(直接探测编译后的行为) ∪ 前端集合;
// 对每个候选断言「Go 原样返回」与「前端列出」同真同假,Go 新增或删掉一个值而前端没跟上时两个方向都会变红。
// 只比较集合,不比较默认值:Codex 写盘默认与前端默认语义不同,见 internal/clients/codex.go。
func TestFrontendCodexReasoningEffortsMirrorGo(t *testing.T) {
	source := readFrontendClientBindings(t)
	match := regexp.MustCompile(`CLIENT_REASONING_EFFORTS = new Set\(\[([^\]]*)\]\)`).FindStringSubmatch(source)
	if match == nil {
		t.Fatalf("前端未找到 CLIENT_REASONING_EFFORTS")
	}
	frontend := jsStringList(match[1])
	candidates := goCaseStringLiterals(t, "types.go", "normalizeReasoningEffort")
	candidates = append(candidates, knownReasoningEffortWords...)
	candidates = append(candidates, frontend...)
	slices.Sort(candidates)
	for _, effort := range slices.Compact(candidates) {
		goAccepts := normalizeReasoningEffort(effort) == effort
		if frontendAccepts := slices.Contains(frontend, effort); goAccepts != frontendAccepts {
			t.Errorf("推理强度 %q: Go 接受=%v, 前端列出=%v", effort, goAccepts, frontendAccepts)
		}
	}
}
