package testhome

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

func parseSource(t *testing.T, source string) *ast.File {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "x.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

// TestHomeDetectorsFollowImportAlias 钉住两个检测器按真实 import 名匹配,且只认主目录类环境变量字面量。
func TestHomeDetectorsFollowImportAlias(t *testing.T) {
	resolving := map[string]bool{
		"package x\nimport sys \"os\"\nfunc f() { _ = sys.Getenv(\"APPDATA\") }":     true,
		"package x\nimport \"os\"\nfunc f() { _, _ = os.LookupEnv(\"CODEX_HOME\") }": true,
		"package x\nimport u \"os/user\"\nvar lookup = u.Current":                    true,
		"package x\nimport \"os\"\nfunc f() { _ = os.Getenv(\"PATH\") }":             false,
		"package x\nvar paths = map[string]bool{\"PATH\": true}":                     false,
		// 常量名与包装函数:只要出现主目录类变量名字面量即算。
		"package x\nimport \"os\"\nconst codexHomeEnv = \"CODEX_HOME\"\nfunc f() string { return os.Getenv(codexHomeEnv) }": true,
		"package x\nfunc f(env func(string) string) string { return env(\"APPDATA\") }":                                     true,
		"package x\nimport \"os\"\nfunc f() (string, error) { return os.UserConfigDir() }":                                  true,
		"package x\nimport \"os\"\nfunc f() (string, error) { return os.UserCacheDir() }":                                   true,
		"package x\nimport \"os\"\nfunc f() string { return os.ExpandEnv(\"$X\") }":                                         true,
		"package x\nimport \"os\"\nfunc f(m func(string) string) string { return os.Expand(\"$X\", m) }":                    false,
		"package x\nimport \"syscall\"\nfunc f() { _, _ = syscall.Getenv(\"X\") }":                                          true,
		"package x\nimport u \"os/user\"\nfunc f() { _, _ = u.Lookup(\"x\"); _, _ = u.LookupId(\"1\") }":                    true,
	}
	for source, want := range resolving {
		if got := resolvesHome(parseSource(t, source)); got != want {
			t.Errorf("resolvesHome = %v, want %v:\n%s", got, want, source)
		}
	}
	aliased := parseSource(t, "package x_test\nimport (\"testing\"\n th \"cursor/internal/testhome\")\nfunc TestMain(m *testing.M) { th.Main(m) }")
	if !callsTesthomeMain(aliased, "cursor/internal/testhome") {
		t.Error("别名 import 的 testhome.Main 调用未被识别")
	}
	unrelated := parseSource(t, "package x\nimport \"testing\"\nfunc TestMain(m *testing.M) { m.Run() }")
	if callsTesthomeMain(unrelated, "cursor/internal/testhome") {
		t.Error("未调用 testhome.Main 的 TestMain 被误判")
	}
}

// _test.go 自身解析主目录(如 t.Setenv("HOME", ...))时,包同样须有 TestMain 调用 testhome.Main。
func TestTestFilesResolvingHomeRequireTestMain(t *testing.T) {
	const importPath = guardedModule + "/x"
	pkg := newGoPackage()
	packages := map[string]*goPackage{importPath: pkg}
	setsHome := "package x\nimport \"testing\"\nfunc TestX(t *testing.T) { t.Setenv(\"HOME\", t.TempDir()) }"
	recordFile(pkg, parseSource(t, setsHome), true)
	if via := missingTestMainVia(importPath, packages, map[string]string{}); via != importPath {
		t.Fatalf("_test.go 解析主目录却无 TestMain 时须报出本包, got %q", via)
	}
	if pkg.resolvesHome {
		t.Fatal("_test.go 的命中不得算作非测试代码解析主目录,否则会连带要求所有 import 方")
	}
	withMain := "package x\nimport (\"testing\"\n\"cursor/internal/testhome\")\nfunc TestMain(m *testing.M) { testhome.Main(m) }"
	recordFile(pkg, parseSource(t, withMain), true)
	if via := missingTestMainVia(importPath, packages, map[string]string{}); via != "" {
		t.Fatalf("已有 TestMain 时不得报出, got %q", via)
	}
}
