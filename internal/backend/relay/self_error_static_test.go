package relay

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// rawErrorWriters 是不带来源标记的底层错误写入器,只允许 self_error.go 引用。
var rawErrorWriters = map[string]bool{
	"writeAnthropicError": true,
	"writeOpenAIError":    true,
	"writeShapedError":    true,
}

// TestRelayErrorWritersOnlyCalledFromSelfError 扫描标识符引用(不只是调用表达式),
// 以函数值形式传递(如 writeError: writeOpenAIError)同样会被抓到。
func TestRelayErrorWritersOnlyCalledFromSelfError(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	fileSet := token.NewFileSet()
	checked := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") || path == "self_error.go" {
			continue
		}
		parsed, err := parser.ParseFile(fileSet, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		checked++
		ast.Inspect(parsed, func(node ast.Node) bool {
			ident, ok := node.(*ast.Ident)
			if ok && rawErrorWriters[ident.Name] {
				t.Errorf("%s 引用了底层错误写入器 %s;自造错误走 writeSelfError,上游注释错误走 writeAnnotatedUpstreamError",
					fileSet.Position(ident.Pos()), ident.Name)
			}
			return true
		})
	}
	if checked == 0 {
		t.Fatal("没有扫描到任何源文件,静态守卫空转")
	}
}
