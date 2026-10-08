package overlay

// 本文件只把 Codex config.toml 的字节级工具包装成导出接口,供 internal/clients 做定向合并;
// 不新增解析逻辑,也不改变 overlay 自身的任何行为。

// TOMLHeader 是一行表头:Start 为表头行首的字节偏移,Parts 为去引号后的键路径,Array 表示 [[…]]。
type TOMLHeader struct {
	Start int
	Parts []string
	Array bool
}

// TOMLAssignment 是一条赋值:[Start, End) 覆盖整行(含行尾注释与换行,多行取值跨多行),
// Value 是等号之后去掉两端空白的取值原文。
type TOMLAssignment struct {
	Parts      []string
	Start, End int
	Value      []byte
}

// ValidateCodexTOML 用 overlay 的严格校验器检查 config.toml。它只会比 codex 严,不会更松。
func ValidateCodexTOML(data []byte) error {
	return validateCodex(data)
}

// CodexTOMLHeaders 返回所有表头;多行字符串与内联结构里形似表头的行不算。
func CodexTOMLHeaders(data []byte) []TOMLHeader {
	headers := collectTOMLHeaders(data)
	result := make([]TOMLHeader, 0, len(headers))
	for _, header := range headers {
		result = append(result, TOMLHeader{Start: header.start, Parts: header.parts, Array: header.array})
	}
	return result
}

// CodexTOMLAssignments 扫描 [start, limit) 内的赋值,跳过空行与注释,遇到表头即停。
func CodexTOMLAssignments(data []byte, start, limit int) ([]TOMLAssignment, error) {
	fields, err := scanTOMLAssignments(data, start, limit)
	if err != nil {
		return nil, err
	}
	result := make([]TOMLAssignment, 0, len(fields))
	for _, field := range fields {
		result = append(result, TOMLAssignment{Parts: field.parts, Start: field.start, End: field.end, Value: field.value})
	}
	return result, nil
}
