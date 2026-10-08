package reqdiag

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// docs/spec/conventions.md 的错误与诊断契约表由本文件逐项钉住:闭集、默认来源、
// 状态码映射或摘要键增删一项而文档不改,这里必须变红(范式同 onboardingCopy.test.mjs)。

// contractDocPath 是契约文档相对本包目录(go test 的工作目录)的位置。
const contractDocPath = "../../docs/spec/conventions.md"

const (
	// noValueCell 是表格里「没有值」的写法(如成功请求没有来源)。
	noValueCell = "—"
	// alwaysPresentCell 是摘要键表里「总是出现」(没有 omitempty)的写法。
	alwaysPresentCell = "总是"
	// tableHeaderRows 是表头与分隔行的行数。
	tableHeaderRows = 2
)

// contractTable 取出 <!-- contract:NAME:begin --> 与 end 之间表格的数据行(已去掉表头与分隔行)。
func contractTable(t *testing.T, name string) [][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(contractDocPath))
	if err != nil {
		t.Fatalf("读取契约文档失败: %v", err)
	}
	text := string(data)
	begin, end := "<!-- contract:"+name+":begin -->", "<!-- contract:"+name+":end -->"
	start, stop := strings.Index(text, begin), strings.Index(text, end)
	if start < 0 || stop < start {
		t.Fatalf("契约文档缺少 %s 表的起止标记", name)
	}
	var rows [][]string
	for _, line := range strings.Split(text[start+len(begin):stop], "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(line, "|"), "|")
		for index := range cells {
			cells[index] = strings.Trim(strings.TrimSpace(cells[index]), "`")
		}
		rows = append(rows, cells)
	}
	if len(rows) <= tableHeaderRows {
		t.Fatalf("契约文档的 %s 表没有数据行", name)
	}
	return rows[tableHeaderRows:]
}

// emptyIfNone 把「—」还原成空串。
func emptyIfNone(cell string) string {
	if cell == noValueCell {
		return ""
	}
	return cell
}

func TestErrorContractDocListsEveryClass(t *testing.T) {
	var documented []Class
	for _, row := range contractTable(t, "classes") {
		class := Class(row[0])
		documented = append(documented, class)
		if got, want := Origin(emptyIfNone(row[2])), DefaultOrigin(class); got != want {
			t.Errorf("文档里 %s 的默认来源是 %q,DefaultOrigin 返回 %q", class, got, want)
		}
	}
	want := Classes()
	slices.Sort(documented)
	slices.Sort(want)
	if !slices.Equal(documented, want) {
		t.Fatalf("文档 class 表与 reqdiag 闭集不一致:\n文档 %v\n闭集 %v", documented, want)
	}
}

func TestErrorContractDocListsEveryOrigin(t *testing.T) {
	var documented []string
	for _, row := range contractTable(t, "origins") {
		documented = append(documented, row[0])
	}
	want := typedStringConstants(t, "class.go", "Origin")
	slices.Sort(documented)
	slices.Sort(want)
	if !slices.Equal(documented, want) {
		t.Fatalf("文档 origin 表与 Origin 常量不一致:\n文档 %v\n常量 %v", documented, want)
	}
}

// typedStringConstants 读源码列出某个类型的全部字符串常量值;只读声明,不依赖手写清单。
func typedStringConstants(t *testing.T, fileName string, typeName string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), fileName, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", fileName, err)
	}
	var values []string
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			values = append(values, specStringValues(spec.(*ast.ValueSpec), typeName)...)
		}
	}
	if len(values) == 0 {
		t.Fatalf("%s 里没有读到 %s 常量,解析方式可能失效", fileName, typeName)
	}
	return values
}

func specStringValues(spec *ast.ValueSpec, typeName string) []string {
	ident, ok := spec.Type.(*ast.Ident)
	if !ok || ident.Name != typeName {
		return nil
	}
	var values []string
	for _, value := range spec.Values {
		if literal, ok := value.(*ast.BasicLit); ok && literal.Kind == token.STRING {
			if text, err := strconv.Unquote(literal.Value); err == nil {
				values = append(values, text)
			}
		}
	}
	return values
}

func TestErrorContractDocStatusMapping(t *testing.T) {
	var singles []int
	for _, row := range contractTable(t, "status") {
		low, high := parseStatusCell(t, row[0])
		ends := []int{low, high}
		if low == high {
			singles = append(singles, low)
			ends = ends[:1]
		}
		for _, status := range ends {
			if got, want := ClassifyHTTPStatus(status), Class(row[1]); got != want {
				t.Errorf("文档写 %s → %s,ClassifyHTTPStatus(%d) 返回 %s", row[0], want, status, got)
			}
		}
	}
	var want []int
	for status := range statusClasses {
		want = append(want, status)
	}
	slices.Sort(singles)
	slices.Sort(want)
	if !slices.Equal(singles, want) {
		t.Fatalf("文档单列的状态码与 statusClasses 不一致:\n文档 %v\n代码 %v", singles, want)
	}
}

// parseStatusCell 解析「N」或「N-M」;区间只校验两端,两端不得是单列的状态码。
func parseStatusCell(t *testing.T, cell string) (int, int) {
	t.Helper()
	lowText, highText, isRange := strings.Cut(cell, "-")
	low, lowErr := strconv.Atoi(strings.TrimSpace(lowText))
	if !isRange {
		highText = lowText
	}
	high, highErr := strconv.Atoi(strings.TrimSpace(highText))
	if lowErr != nil || highErr != nil || low > high {
		t.Fatalf("状态码单元格 %q 不是「N」或「N-M」", cell)
	}
	_, lowSingle := statusClasses[low]
	_, highSingle := statusClasses[high]
	if isRange && (lowSingle || highSingle) {
		t.Fatalf("区间 %q 的端点是单列状态码,端点校验会失真", cell)
	}
	return low, high
}

func TestErrorContractDocListsSummaryKeys(t *testing.T) {
	documented := map[string]bool{}
	for _, row := range contractTable(t, "summary-keys") {
		documented[row[0]] = row[2] == alwaysPresentCell
	}
	summaryType := reflect.TypeFor[Summary]()
	for index := range summaryType.NumField() {
		name, options, _ := strings.Cut(summaryType.Field(index).Tag.Get("json"), ",")
		always, ok := documented[name]
		if !ok {
			t.Errorf("摘要键 %s 没写进文档", name)
			continue
		}
		delete(documented, name)
		if wantAlways := options != "omitempty"; always != wantAlways {
			t.Errorf("摘要键 %s:文档「总是出现」=%t,json 标签 omitempty=%t", name, always, !wantAlways)
		}
	}
	for name := range documented {
		t.Errorf("文档列了不存在的摘要键 %s", name)
	}
}
