package realtime

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// 兄弟 spool 的 schema(含 state 变体)必须被认出来:那是「目录放错」,不是「未知版本」。
func TestSiblingSchemaSetCoversStateVariants(t *testing.T) {
	siblings := siblingSchemaSet(captureSchema)
	for _, want := range []string{fanoutSchema, fanoutSchema + walStateSchema} {
		if _, ok := siblings[want]; !ok {
			t.Fatalf("sibling set missing %q: %v", want, siblings)
		}
	}
	for _, own := range []string{captureSchema, captureSchema + walStateSchema} {
		if _, ok := siblings[own]; ok {
			t.Fatalf("own schema %q must not be a sibling", own)
		}
	}
	if got := siblingSchemaSet(captureSchema + walStateSchema); len(got) != len(siblings) {
		t.Fatalf("state expectation must yield the same sibling set: %v", got)
	}
}

// 首帧探测只看第一帧,且长度/CRC/JSON 任一不合法时不判定 schema。
func TestFirstFrameSchemaReadsOnlyLeadingFrame(t *testing.T) {
	record, err := encodeCaptureRecord(testEnvelope("probe", 1))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := encodeFrame("example.usage.capture/v0", record)
	if err != nil {
		t.Fatal(err)
	}
	tail, err := encodeFrame(captureSchema, record)
	if err != nil {
		t.Fatal(err)
	}
	schema, ok := firstFrameSchema(append(frame, tail...))
	if !ok || schema != "example.usage.capture/v0" {
		t.Fatalf("firstFrameSchema = %q %v", schema, ok)
	}
	if _, ok := firstFrameSchema(frame[:len(frame)-1]); ok {
		t.Fatal("truncated frame must not yield a schema")
	}
	if _, ok := firstFrameSchema(nil); ok {
		t.Fatal("empty data must not yield a schema")
	}
}

// 所有 spool 的 schema 都必须登记,否则兄弟判定会把它当成未知 schema 整文件隔离掉。
// 判别式是扫描本包非测试源码里的真实构造点,而不是把注册表内容原样抄一遍当断言——
// 那种写法在「新增第三个 spool 却漏登记」时照样绿,等于没测(spec §8 的风险项)。
func TestEverySpoolConstructionUsesRegisteredSchema(t *testing.T) {
	files := parsePackageSources(t)
	constants := packageStringConstants(files)
	registered := map[string]bool{}
	for _, schema := range knownWALSchemas() {
		registered[schema] = true
	}
	sites := 0
	for _, file := range files {
		for _, argument := range spoolSchemaArguments(file) {
			sites++
			value, known := constants[argument]
			if !known {
				t.Fatalf("spool 构造必须传包内 schema 字符串常量,拿到 %q", argument)
			}
			if !registered[value] {
				t.Fatalf("schema constant %s = %q is not registered in knownWALSchemas", argument, value)
			}
		}
	}
	if sites < 2 {
		t.Fatalf("found %d spool construction sites; the scan itself is broken", sites)
	}
}

func parsePackageSources(t *testing.T) []*ast.File {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	files := make([]*ast.File, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	return files
}

// packageStringConstants 收集包内 `const name = "literal"` 形式的常量值。
func packageStringConstants(files []*ast.File) map[string]string {
	constants := map[string]string{}
	for _, file := range files {
		for _, declaration := range file.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.CONST {
				continue
			}
			collectStringConstants(general, constants)
		}
	}
	return constants
}

func collectStringConstants(declaration *ast.GenDecl, into map[string]string) {
	for _, spec := range declaration.Specs {
		value, ok := spec.(*ast.ValueSpec)
		if !ok || len(value.Names) != 1 || len(value.Values) != 1 {
			continue
		}
		literal, ok := value.Values[0].(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			continue
		}
		if text, err := strconv.Unquote(literal.Value); err == nil {
			into[value.Names[0].Name] = text
		}
	}
}

// spoolSchemaArguments 返回每个 openSegmentWAL / openSecureSegmentWAL 调用点的 schema
// 实参源码文本;非标识符实参返回原始表达式的占位文本,让断言把它当成「没登记」处理。
func spoolSchemaArguments(file *ast.File) []string {
	arguments := make([]string, 0)
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) < 2 {
			return true
		}
		function, ok := call.Fun.(*ast.Ident)
		if !ok || (function.Name != "openSegmentWAL" && function.Name != "openSecureSegmentWAL") {
			return true
		}
		if identifier, ok := call.Args[1].(*ast.Ident); ok {
			arguments = append(arguments, identifier.Name)
			return true
		}
		arguments = append(arguments, "<non-constant schema argument>")
		return true
	})
	return arguments
}
