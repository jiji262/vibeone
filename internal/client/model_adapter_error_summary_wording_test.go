package client

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"strconv"
	"testing"
)

// 连接成因的措辞与 relay 自造错误是同一套。措辞表下沉到 reqdiag 之前,
// 静态比对两份源码里的表,改了其中一份而另一份没跟上就变红。
func TestConnectCauseLabelsMatchRelayHints(t *testing.T) {
	ours := connectCauseTableFromSource(t, "model_adapter_error_summary.go", "connectCauseLabels")
	relay := connectCauseTableFromSource(t, filepath.Join("..", "backend", "relay", "self_error.go"), "connectCauseHints")
	if len(ours) == 0 || len(ours) != len(connectCauseLabels) {
		t.Fatalf("解析到 %d 条测速措辞,运行期表有 %d 条", len(ours), len(connectCauseLabels))
	}
	if !maps.Equal(ours, relay) {
		t.Fatalf("测速摘要与 relay 的连接成因措辞不一致:\n client=%v\n relay=%v", ours, relay)
	}
}

// connectCauseTableFromSource 读出 var <name> = map[...]string{pkg.Const: "措辞"} 的条目,键为常量名。
func connectCauseTableFromSource(t *testing.T, path string, name string) map[string]string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	literal := findVarCompositeLiteral(file, name)
	if literal == nil {
		t.Fatalf("%s 里没有找到 %s 的字面量", path, name)
	}
	table := make(map[string]string, len(literal.Elts))
	for _, element := range literal.Elts {
		key, value, ok := selectorStringPair(element)
		if !ok {
			t.Fatalf("%s 的 %s 条目不是 pkg.Const: \"措辞\" 形式", path, name)
		}
		table[key] = value
	}
	return table
}

func findVarCompositeLiteral(file *ast.File, name string) *ast.CompositeLit {
	var found *ast.CompositeLit
	ast.Inspect(file, func(node ast.Node) bool {
		spec, ok := node.(*ast.ValueSpec)
		if ok && len(spec.Names) == 1 && spec.Names[0].Name == name && len(spec.Values) == 1 {
			found, _ = spec.Values[0].(*ast.CompositeLit)
		}
		return found == nil
	})
	return found
}

func selectorStringPair(element ast.Expr) (string, string, bool) {
	pair, ok := element.(*ast.KeyValueExpr)
	if !ok {
		return "", "", false
	}
	key, keyOK := pair.Key.(*ast.SelectorExpr)
	literal, valueOK := pair.Value.(*ast.BasicLit)
	if !keyOK || !valueOK || literal.Kind != token.STRING {
		return "", "", false
	}
	value, err := strconv.Unquote(literal.Value)
	return key.Sel.Name, value, err == nil
}
