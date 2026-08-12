package claude

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProductionFunctionsHaveAtMostThreeParameters(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	files := token.NewFileSet()
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(files, filepath.Clean(entry.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		assertParameterLimit(t, files, parsed)
	}
}

func assertParameterLimit(t *testing.T, files *token.FileSet, parsed *ast.File) {
	t.Helper()
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Type.Params == nil {
			continue
		}
		count := parameterCount(function.Type.Params)
		if count > 3 {
			position := files.Position(function.Pos())
			t.Errorf("%s:%d %s has %d positional parameters", position.Filename, position.Line, function.Name.Name, count)
		}
	}
}

func parameterCount(fields *ast.FieldList) int {
	count := 0
	for _, field := range fields.List {
		if len(field.Names) == 0 {
			count++
			continue
		}
		count += len(field.Names)
	}
	return count
}
