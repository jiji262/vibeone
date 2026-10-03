package overlay

import (
	"bytes"
	"fmt"
	"strings"
)

func codexRootOwnedRanges(data []byte) ([]byteRange, error) {
	return codexRootOTelRanges(data, ownedCodexRootKey)
}

// codexRootOTelRanges 找根部(第一个表头之前)首段为 otel、第二段满足 keep 的赋值。
func codexRootOTelRanges(data []byte, keep func(key string) bool) ([]byteRange, error) {
	limit := len(data)
	if headers := collectTOMLHeaders(data); len(headers) > 0 {
		limit = headers[0].start
	}
	fields, err := scanTOMLAssignments(data, 0, limit)
	if err != nil {
		return nil, err
	}
	ranges := make([]byteRange, 0)
	for _, field := range fields {
		if len(field.parts) >= 2 && field.parts[0] == "otel" && keep(field.parts[1]) {
			ranges = append(ranges, byteRange{start: field.start, end: field.end})
		}
	}
	return ranges, nil
}

// moveCodexRootOTelIntoTable 把根部所有 otel.* 赋值改写成表内相对键,并入 [otel] 表(没有就在文末新建)。
// 根级点号键与 [otel] 表头不能并存,overlay 又必须有一张 [otel] 表来放接管字段,两处需要它:
//   - apply:接管键已被收进 RootOwnedAssignments,剩下的非接管键(如 otel.environment)若留在根部,
//     追加的 [otel] 表就会重复定义;
//   - restore:生效期间用户把 [otel] 表改写成了点号键,不规整回表里,合并只看表、四个接管键全当缺失,
//     本机 token 留在根部。
//
// 写法从点号变成表,语义不变;稳态停用走指纹快路径,仍逐字节还原原文件。
func moveCodexRootOTelIntoTable(data []byte) ([]byte, error) {
	ranges, err := codexRootOTelRanges(data, func(string) bool { return true })
	if err != nil || len(ranges) == 0 {
		return data, err
	}
	lines := make([][]byte, 0, len(ranges))
	for _, r := range ranges {
		lines = append(lines, data[r.start:r.end])
	}
	rest := replaceCodexRanges(data, ranges, nil)
	if target, root := exactCodexRoot(rest); root != nil {
		return appendCodexTableAssignments(rest, target, root, lines)
	}
	lineBreak := []byte("\n")
	if bytes.HasSuffix(lines[0], []byte("\r\n")) {
		lineBreak = []byte("\r\n")
	}
	table, err := appendCodexRelativeAssignments(append([]byte("[otel]"), lineBreak...), lines)
	if err != nil {
		return nil, err
	}
	return insertCodexTableAtRootEnd(rest, table, lineBreak), nil
}

// insertCodexTableAtRootEnd 把新建的 [otel] 表放在根部末尾(第一个表头之前),也就是这些点号行原来所在的位置。
// 不能追加到文末:原文件可能有 `otel.resource.x = …` + `[otel.resource.attrs]`,[otel] 若排在子表之后,
// `resource.x` 就成了扩展由表头隐式建出的表,codex 与本仓校验器都拒绝。
func insertCodexTableAtRootEnd(data, table, lineBreak []byte) []byte {
	headers := collectTOMLHeaders(data)
	if len(headers) == 0 {
		return appendCodexTable(data, table)
	}
	index := headers[0].start
	result := bytes.Clone(data[:index])
	if len(result) > 0 && !bytes.HasSuffix(result, []byte("\n")) {
		result = append(result, lineBreak...)
	}
	result = append(result, table...)
	result = append(result, lineBreak...)
	return append(result, data[index:]...)
}

func ownedCodexRootKey(key string) bool {
	for _, owned := range codexOwnedFields {
		if key == owned {
			return true
		}
	}
	return false
}

func insertCodexRootAssignments(data, assignments []byte) []byte {
	if len(assignments) == 0 {
		return data
	}
	index := len(data)
	if headers := collectTOMLHeaders(data); len(headers) > 0 {
		index = headers[0].start
	}
	root := bytes.Clone(data[:index])
	if len(root) > 0 && !bytes.HasSuffix(root, []byte{'\n'}) {
		root = append(root, '\n')
	}
	root = append(root, assignments...)
	if index < len(data) && !bytes.HasSuffix(root, []byte{'\n'}) {
		root = append(root, '\n')
	}
	return append(root, data[index:]...)
}

// restoreCodexRootAssignments 把原文件里的根级 otel.* 接管赋值还原回去。
// 与 filterRemovedCodexSections 同一规则:记了冲突的字段保留用户当前值,不再插回原值。
// [otel] 表留了下来(冲突、用户往表里加了非接管键,或 apply 把原文件的非接管 otel.* 规整进了表)时,
// 根级点号键与 [otel] 表头不能并存
// (TOML 视为重复定义同一张表),剩下的赋值改写成表内相对键写进这张表;
// 否则照旧插回根部,保持原文件的点号写法——即使还剩 [otel.x] 子表也合法(TOML 1.0,真机 codex 接受)。
func restoreCodexRootAssignments(data, assignments []byte, conflicts []string) ([]byte, error) {
	kept, err := unconflictedCodexRootAssignments(assignments, conflicts)
	if err != nil {
		return nil, err
	}
	if len(kept) == 0 {
		return data, nil
	}
	if target, root := exactCodexRoot(data); root != nil {
		return appendCodexTableAssignments(data, target, root, kept)
	}
	return insertCodexRootAssignments(data, bytes.Join(kept, nil)), nil
}

// appendCodexTableAssignments 把赋值追加到 [otel] 表正文末尾,表后原有的空白原样保留在最后。
func appendCodexTableAssignments(data []byte, target byteRange, root []byte, kept [][]byte) ([]byte, error) {
	body, trailing := splitTrailingSpace(root)
	lineBreak := terminalLineBreakSize(trailing)
	result := append(bytes.Clone(body), trailing[:lineBreak]...)
	if lineBreak == 0 {
		result = append(result, '\n')
	}
	result, err := appendCodexRelativeAssignments(result, kept)
	if err != nil {
		return nil, err
	}
	return replaceExactCodexRoot(data, target, append(result, trailing[lineBreak:]...)), nil
}

func appendCodexRelativeAssignments(table []byte, kept [][]byte) ([]byte, error) {
	for _, line := range kept {
		relative, err := codexTableRelativeAssignment(line)
		if err != nil {
			return nil, err
		}
		table = append(table, relative...)
	}
	return table, nil
}

// unconflictedCodexRootAssignments 只认写入方(codexRootOwnedRanges)收进来的形态:otel.<接管键>…;
// 异常的 manifest 里混进别的根级赋值时直接丢弃,不把它们改写进 [otel]。
func unconflictedCodexRootAssignments(assignments []byte, conflicts []string) ([][]byte, error) {
	blocked := make(map[string]bool, len(conflicts))
	for _, conflict := range conflicts {
		blocked[strings.TrimPrefix(conflict, "otel.")] = true
	}
	fields, err := scanTOMLAssignments(assignments, 0, len(assignments))
	if err != nil {
		return nil, err
	}
	kept := make([][]byte, 0, len(fields))
	for _, field := range fields {
		owned := len(field.parts) >= 2 && field.parts[0] == "otel" && ownedCodexRootKey(field.parts[1])
		if owned && !blocked[field.parts[1]] {
			kept = append(kept, assignments[field.start:field.end])
		}
	}
	return kept, nil
}

// codexTableRelativeAssignment 把 `otel.<key>... = value` 改写成 [otel] 表内的 `<key>... = value`,
// 只去掉首段键和它后面的点,其余键段、引号、取值与行尾注释原样保留。
func codexTableRelativeAssignment(line []byte) ([]byte, error) {
	text := string(line)
	_, index, err := parseTOMLKeyPart(text, skipTOMLSpaces(text, 0))
	if err != nil {
		return nil, err
	}
	index = skipTOMLSpaces(text, index)
	if index >= len(text) || text[index] != '.' {
		return nil, fmt.Errorf("root OTel assignment is not a dotted key")
	}
	relative := []byte(text[skipTOMLSpaces(text, index+1):])
	if !bytes.HasSuffix(relative, []byte{'\n'}) {
		relative = append(relative, '\n')
	}
	return relative, nil
}
