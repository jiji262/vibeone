package testhome

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// guardedModule 是静态守卫扫描的模块;源码被复制到其他模块时守卫没有意义。
const guardedModule = "cursor"

// forbiddenHomeLookups 是 import 路径到被禁止函数名的映射:它们都会读到真实主目录或其下的系统目录。
var forbiddenHomeLookups = map[string]map[string]bool{
	"os":      {"UserHomeDir": true, "UserConfigDir": true, "UserCacheDir": true, "ExpandEnv": true},
	"os/user": {"Current": true, "Lookup": true, "LookupId": true},
	"syscall": {"Getenv": true},
}

const homeLookupGuardHint = `以下测试文件直接解析用户主目录,会绕过 testhome 隔离、读写真实 ~ :
  %s
修复(任选其一):
  1. 改用 t.TempDir();确需主目录语义时 t.Setenv("HOME", dir),并确保该包 main_test.go 的 TestMain 调用 testhome.Main;
  2. 需要隔离前的真实主目录做只读对照时,读 os.Getenv(testhome.RealHomeEnv);
  3. 确属 env-gated 真机探针:在探针测试开头调用 testhome.RealHome(t, "<开关变量>", "<跳过说明>"),用它返回的真实主目录。`

func TestNoDirectHomeLookupInTests(t *testing.T) {
	root := moduleRoot(t)
	var violations []string
	for _, rel := range repoTestFiles(t, root) {
		for _, hit := range homeLookups(t, filepath.Join(root, filepath.FromSlash(rel))) {
			violations = append(violations, rel+":"+hit)
		}
	}
	if len(violations) > 0 {
		t.Fatalf(homeLookupGuardHint, strings.Join(violations, "\n  "))
	}
}

// TestHomeLookupsFollowImportAlias 钉住检测按真实 import 名匹配,且忽略注释与字符串。
func TestHomeLookupsFollowImportAlias(t *testing.T) {
	source := "package x\n\nimport (\n\tosx \"os\"\n\tu \"os/user\"\n)\n\n" +
		"// os.UserHomeDir() 只是注释\nvar _ = \"user.Current()\"\n\n" +
		"func f() { _, _ = osx.UserHomeDir(); _, _ = u.Current(); _, _ = osx.UserConfigDir() }\n"
	path := filepath.Join(t.TempDir(), "alias_test.go")
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	hits := homeLookups(t, path)
	want := []string{"osx.UserHomeDir", "u.Current", "osx.UserConfigDir"}
	if len(hits) != len(want) {
		t.Fatalf("hits = %v, want %v", hits, want)
	}
	for i, name := range want {
		if !strings.Contains(hits[i], name) {
			t.Errorf("hits[%d] = %q, want %s", i, hits[i], name)
		}
	}
}

// 静态守卫定位的是本测试源码所在模块,与工作目录无关:go test -c 编出的二进制在仓库外运行也要能找到。
func TestModuleRootIgnoresWorkingDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	root := moduleRoot(t)
	if _, err := os.Stat(filepath.Join(root, "internal", "testhome", "static_guard_test.go")); err != nil {
		t.Fatalf("moduleRoot = %q,不是本仓库根目录: %v", root, err)
	}
}

// 源码不在本模块里(复制到别处、找不到 go.mod)时守卫跳过,而不是误报失败。
func TestFindModuleRootRejectsForeignSource(t *testing.T) {
	foreign := t.TempDir()
	if err := os.WriteFile(filepath.Join(foreign, "go.mod"), []byte("module other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{filepath.Join(foreign, "internal", "testhome"), "cursor/internal/testhome"} {
		if root, reason := findModuleRoot(dir); reason == "" {
			t.Errorf("findModuleRoot(%q) = %q,须给出跳过原因", dir, root)
		}
	}
}

// homeLookups 返回文件中引用 forbiddenHomeLookups 的位置(按 import 别名解析)。
func homeLookups(t *testing.T, filePath string) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filePath, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("解析 %s: %v", filePath, err)
	}
	names := forbiddenLocalNames(file)
	var hits []string
	ast.Inspect(file, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok && matchesSelector(selector, names) {
			line := fset.Position(selector.Pos()).Line
			hits = append(hits, fmt.Sprintf("%d: %s.%s", line, selector.X.(*ast.Ident).Name, selector.Sel.Name))
		}
		return true
	})
	return hits
}

// forbiddenLocalNames 把文件内的包名(含别名)映射到被禁止的函数名集合。
func forbiddenLocalNames(file *ast.File) map[string]map[string]bool {
	names := map[string]map[string]bool{}
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		functions, forbidden := forbiddenHomeLookups[importPath]
		if err != nil || !forbidden {
			continue
		}
		names[importLocalName(spec, importPath)] = functions
	}
	return names
}

// matchesSelector 报告 selector 是否为 names 中某个包名(含别名)下登记的函数。
func matchesSelector(selector *ast.SelectorExpr, names map[string]map[string]bool) bool {
	ident, ok := selector.X.(*ast.Ident)
	return ok && names[ident.Name][selector.Sel.Name]
}

// importLocalName 返回 import 在文件内使用的包名(显式别名优先)。
func importLocalName(spec *ast.ImportSpec, importPath string) string {
	if spec.Name != nil {
		return spec.Name.Name
	}
	return path.Base(importPath)
}

// repoTestFiles 列出本模块全部 *_test.go,跳过 skipDir 排除的目录、嵌套模块与 testhome 自身
// (testhome 自测需要断言 Main 改写后 os.UserHomeDir 的解析结果)。
func repoTestFiles(t *testing.T, root string) []string {
	t.Helper()
	self := filepath.Join(root, "internal", "testhome")
	var files []string
	err := filepath.WalkDir(root, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && current == self {
			return filepath.SkipDir
		}
		if entry.IsDir() {
			return skipDir(root, current, entry.Name())
		}
		if strings.HasSuffix(entry.Name(), "_test.go") {
			rel, relErr := filepath.Rel(root, current)
			files = append(files, filepath.ToSlash(rel))
			return relErr
		}
		return nil
	})
	if err != nil {
		t.Fatalf("遍历仓库测试文件: %v", err)
	}
	sort.Strings(files)
	return files
}

func skipDir(root, current, name string) error {
	if current == root {
		return nil
	}
	// 与 go 工具一致:忽略 testdata 与以 . / _ 开头的目录。
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "node_modules" || name == "testdata" {
		return filepath.SkipDir
	}
	if _, err := os.Stat(filepath.Join(current, "go.mod")); err == nil {
		return filepath.SkipDir
	}
	return nil
}

// moduleRoot 返回本测试源码所在的模块根目录;源码不在本模块里时跳过测试。
func moduleRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Skip("无法定位静态守卫源码位置")
	}
	root, reason := findModuleRoot(filepath.Dir(file))
	if reason != "" {
		t.Skip(reason)
	}
	return root
}

// findModuleRoot 从 dir 向上查找声明 guardedModule 的 go.mod;找不到时返回跳过原因。
func findModuleRoot(dir string) (string, string) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Sprintf("源码路径 %q 不是绝对路径(-trimpath 构建),无法定位仓库", dir)
	}
	for current := dir; ; current = filepath.Dir(current) {
		if _, err := os.Stat(filepath.Join(current, "go.mod")); err == nil {
			if module := modulePath(current); module != guardedModule {
				return "", fmt.Sprintf("%s 声明的模块是 %q 而非 %q,静态守卫只扫描本仓库", current, module, guardedModule)
			}
			return current, ""
		}
		if filepath.Dir(current) == current {
			return "", fmt.Sprintf("从 %s 向上找不到 go.mod(源码已不在仓库中)", dir)
		}
	}
}

// modulePath 读取 root/go.mod 的 module 声明,读不到返回空串。
func modulePath(root string) string {
	file, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if name, ok := strings.CutPrefix(strings.TrimSpace(scanner.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(name), `"`)
		}
	}
	return ""
}
