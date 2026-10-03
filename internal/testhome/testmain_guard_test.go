package testhome

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// homeResolvingEnvs 是代码读取即等同于定位用户主目录下数据的环境变量。
var homeResolvingEnvs = map[string]bool{
	"HOME": true, "USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true,
	"CODEX_HOME": true, "CLAUDE_CONFIG_DIR": true, "XDG_CONFIG_HOME": true,
}

const testMainGuardHint = `以下测试包会链接或自身含有解析用户主目录的代码,却没有 TestMain 调用 testhome.Main:
  %s
修复:在该目录新增 main_test.go(包名与已有 _test.go 一致;同时有 x 与 x_test 时只在其一定义):

	func TestMain(m *testing.M) {
		testhome.Main(m)
	}

原因:运行时守卫只挂在 internal/appdata;cursor / clients / codexauth 等包直接读主目录,
可能在守卫触发前就改写真实 ~ 下的文件,只有 TestMain 隔离能在第一行代码前兜住。`

// goPackage 是按目录聚合的包扫描结果;import 只记录本模块内的包。
type goPackage struct {
	imports          map[string]bool // 非测试文件
	testImports      map[string]bool // _test.go(含外部测试包)
	resolvesHome     bool            // 非测试文件解析主目录
	testResolvesHome bool            // _test.go 自身解析主目录
	hasTests         bool
	callsTestMain    bool // 某个 _test.go 的 TestMain 调用了 testhome.Main
}

func newGoPackage() *goPackage {
	return &goPackage{imports: map[string]bool{}, testImports: map[string]bool{}}
}

func TestHomeResolvingTestPackagesCallTesthomeMain(t *testing.T) {
	root := moduleRoot(t)
	packages := scanModulePackages(t, root, guardedModule)
	reach := map[string]string{}
	var missing []string
	for importPath := range packages {
		if importPath == guardedModule+"/internal/testhome" {
			continue
		}
		if via := missingTestMainVia(importPath, packages, reach); via != "" {
			missing = append(missing, fmt.Sprintf("%s (经 %s)", importPath, via))
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf(testMainGuardHint, strings.Join(missing, "\n  "))
	}
}

// missingTestMainVia 返回测试包需要却缺少 TestMain 的原因包:包自身(含 _test.go)解析主目录,
// 或经 import 可达的首个解析包;不需要或已有 TestMain 时返回空串。
func missingTestMainVia(importPath string, packages map[string]*goPackage, reach map[string]string) string {
	pkg := packages[importPath]
	if pkg == nil || !pkg.hasTests || pkg.callsTestMain {
		return ""
	}
	if pkg.resolvesHome || pkg.testResolvesHome {
		return importPath
	}
	allImports := maps.Clone(pkg.imports)
	maps.Copy(allImports, pkg.testImports)
	return firstHomeResolver(allImports, packages, reach)
}

// firstHomeResolver 返回 deps 经非测试 import 传递可达的首个主目录解析包,不可达返回空串。
func firstHomeResolver(deps map[string]bool, packages map[string]*goPackage, reach map[string]string) string {
	names := make([]string, 0, len(deps))
	for name := range deps {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if via := homeResolverOf(name, packages, reach); via != "" {
			return via
		}
	}
	return ""
}

func homeResolverOf(name string, packages map[string]*goPackage, reach map[string]string) string {
	if via, done := reach[name]; done {
		return via
	}
	reach[name] = "" // Go 禁止 import 环,此处仅防御
	pkg := packages[name]
	if pkg == nil {
		return ""
	}
	via := name
	if !pkg.resolvesHome {
		via = firstHomeResolver(pkg.imports, packages, reach)
	}
	reach[name] = via
	return via
}

// scanModulePackages 解析本模块全部 .go 文件(不区分构建标签,宁可多要求),按目录聚合成包。
func scanModulePackages(t *testing.T, root, module string) map[string]*goPackage {
	t.Helper()
	packages := map[string]*goPackage{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return skipDir(root, current, entry.Name())
		}
		if !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, current, nil, parser.SkipObjectResolution)
		if parseErr != nil {
			return parseErr
		}
		rel, relErr := filepath.Rel(root, filepath.Dir(current))
		importPath := importPathFor(module, rel)
		if packages[importPath] == nil {
			packages[importPath] = newGoPackage()
		}
		recordFile(packages[importPath], file, strings.HasSuffix(entry.Name(), "_test.go"))
		return relErr
	})
	if err != nil {
		t.Fatalf("扫描模块包: %v", err)
	}
	return packages
}

func importPathFor(module, rel string) string {
	if rel == "." {
		return module
	}
	return module + "/" + filepath.ToSlash(rel)
}

// recordFile 把一个源文件的本模块 import 与主目录解析情况并入包;模块固定为 guardedModule。
func recordFile(pkg *goPackage, file *ast.File, isTest bool) {
	module := guardedModule
	target := pkg.imports
	if isTest {
		pkg.hasTests = true
		target = pkg.testImports
		pkg.callsTestMain = pkg.callsTestMain || callsTesthomeMain(file, module+"/internal/testhome")
		pkg.testResolvesHome = pkg.testResolvesHome || resolvesHome(file)
	} else {
		pkg.resolvesHome = pkg.resolvesHome || resolvesHome(file)
	}
	for _, spec := range file.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err == nil && (importPath == module || strings.HasPrefix(importPath, module+"/")) {
			target[importPath] = true
		}
	}
}

// resolvesHome 报告文件是否引用 forbiddenHomeLookups,或出现与主目录类环境变量名相等的字符串字面量。
// 只看字面量即可同时覆盖 os.Getenv("X")、常量名与包装函数等各种读法。
func resolvesHome(file *ast.File) bool {
	names := forbiddenLocalNames(file)
	found := false
	ast.Inspect(file, func(node ast.Node) bool {
		switch expr := node.(type) {
		case *ast.SelectorExpr:
			found = found || matchesSelector(expr, names)
		case *ast.BasicLit:
			value, err := strconv.Unquote(expr.Value)
			found = found || (expr.Kind == token.STRING && err == nil && homeResolvingEnvs[value])
		}
		return !found
	})
	return found
}

// callsTesthomeMain 报告文件里的 TestMain 是否调用了 testhome.Main(按 import 别名解析)。
func callsTesthomeMain(file *ast.File, testhomePath string) bool {
	names := map[string]map[string]bool{}
	for _, spec := range file.Imports {
		if spec.Path.Value == strconv.Quote(testhomePath) {
			names[importLocalName(spec, testhomePath)] = map[string]bool{"Main": true}
		}
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if len(names) == 0 || !ok || fn.Recv != nil || fn.Name.Name != "TestMain" || fn.Body == nil {
			continue
		}
		found := false
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			selector, isSelector := node.(*ast.SelectorExpr)
			found = found || (isSelector && matchesSelector(selector, names))
			return !found
		})
		return found
	}
	return false
}
