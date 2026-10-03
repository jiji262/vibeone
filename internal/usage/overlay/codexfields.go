package overlay

import (
	"bytes"
	"fmt"
	"strings"
)

func directTOMLFields(table []byte) (map[string]tomlField, error) {
	result := map[string]tomlField{}
	fields, err := codexRootAssignments(table)
	if err != nil {
		return nil, err
	}
	for _, field := range fields {
		if len(field.parts) == 1 {
			result[field.key] = field
		}
	}
	return result, nil
}

func ownedTOMLFields(table []byte, key string) ([]tomlField, error) {
	fields, err := codexRootAssignments(table)
	if err != nil {
		return nil, err
	}
	result := make([]tomlField, 0)
	for _, field := range fields {
		if len(field.parts) > 0 && field.parts[0] == key {
			result = append(result, field)
		}
	}
	return result, nil
}

func codexRootAssignments(table []byte) ([]tomlField, error) {
	if len(table) == 0 {
		return nil, nil
	}
	lineEnd := bytes.IndexByte(table, '\n')
	if lineEnd < 0 {
		return nil, fmt.Errorf("OTel table header has no body")
	}
	return scanTOMLAssignments(table, lineEnd+1, len(table))
}

func scanTOMLAssignments(data []byte, start, limit int) ([]tomlField, error) {
	fields := make([]tomlField, 0)
	for index := start; index < limit; {
		index = skipTOMLBodySpace(data, index)
		if index >= limit || data[index] == '[' {
			break
		}
		field, err := scanTOMLAssignment(data, index)
		if err != nil {
			return nil, err
		}
		fields = append(fields, field)
		index = field.end
	}
	return fields, nil
}

func scanTOMLAssignment(data []byte, start int) (tomlField, error) {
	equals, err := scanAssignmentEquals(data, start)
	if err != nil {
		return tomlField{}, err
	}
	parts, err := parseTOMLKeyPath(strings.TrimSpace(string(data[start:equals])))
	if err != nil {
		return tomlField{}, err
	}
	parser := tomlValueParser{data: data, index: equals + 1}
	if err := parser.parseValue(); err != nil {
		return tomlField{}, err
	}
	end := assignmentLineEnd(data, parser.index)
	return tomlField{key: parts[0], parts: parts, start: start, valueEnd: parser.index, end: end,
		value: bytes.TrimSpace(data[equals+1 : parser.index]), suffix: bytes.Clone(data[parser.index:end])}, nil
}

func replaceTOMLFields(data []byte, fields []tomlField, replacement []byte) []byte {
	if len(fields) == 0 {
		return data
	}
	result := make([]byte, 0, len(data)+len(replacement))
	cursor := 0
	for index, field := range fields {
		result = append(result, data[cursor:field.start]...)
		if index == 0 {
			result = append(result, replacement...)
		}
		cursor = field.end
	}
	return append(result, data[cursor:]...)
}

func collectTOMLFields(data []byte, fields []tomlField) []byte {
	result := make([]byte, 0)
	for _, field := range fields {
		result = append(result, data[field.start:field.end]...)
	}
	return result
}

type tomlSuffixMerge struct {
	replacement []byte
	original    []tomlField
	current     tomlField
	applied     tomlField
}

func mergeTOMLFieldSuffix(merge tomlSuffixMerge) []byte {
	if bytes.Equal(merge.current.suffix, merge.applied.suffix) {
		return merge.replacement
	}
	if len(merge.replacement) == 0 || len(merge.original) == 0 {
		return bytes.Clone(merge.current.suffix)
	}
	last := merge.original[len(merge.original)-1]
	suffixLength := len(last.suffix)
	return append(append([]byte(nil), merge.replacement[:len(merge.replacement)-suffixLength]...), merge.current.suffix...)
}

type codexConflictSanitize struct {
	data  []byte
	field tomlField
	// token 是本机凭据:残留就要把整条赋值丢弃,否则会被转发给第三方 exporter。
	token string
}

func sanitizeCodexConflict(input codexConflictSanitize) []byte {
	raw := bytes.Clone(input.data[input.field.start:input.field.end])
	sanitized := stripOwnedUsageHeader(raw)
	if input.token == "" || !bytes.Contains(sanitized, []byte(input.token)) {
		return replaceTOMLField(input.data, input.field, sanitized)
	}
	return replaceTOMLField(input.data, input.field, bytes.Clone(input.field.suffix))
}

// stripOwnedUsageHeader 按 key 剥离所有归我们管的 usage token 头。
// 不比对 value:token 轮换后按值匹配会漏剥,
// 把我们注入的凭据永久留在用户的 config.toml 里。
func stripOwnedUsageHeader(data []byte) []byte {
	for {
		stripped, removed := removeOwnedUsageHeaderOnce(data)
		if !removed {
			return data
		}
		data = stripped
	}
}

func removeOwnedUsageHeaderOnce(data []byte) ([]byte, bool) {
	for index := 0; index < len(data); index++ {
		if !tomlInlineEntryStart(data, index) || data[index] != '"' {
			continue
		}
		field, err := scanTOMLAssignment(data, index)
		if err != nil || !ownedUsageHeaderKey(field.key) {
			continue
		}
		return removeTOMLInlineEntry(data, field), true
	}
	return data, false
}

func ownedUsageHeaderKey(key string) bool {
	for _, owned := range codexOwnedHeaderKeys {
		if key == owned {
			return true
		}
	}
	return false
}

func tomlInlineEntryStart(data []byte, index int) bool {
	for index > 0 {
		index--
		if strings.ContainsRune(" \t\r\n", rune(data[index])) {
			continue
		}
		return data[index] == '{' || data[index] == ','
	}
	return false
}

func removeTOMLInlineEntry(data []byte, field tomlField) []byte {
	start, end := field.start, field.valueEnd
	if comma := previousTOMLComma(data, start); comma >= 0 {
		start = comma
	} else if comma := nextTOMLComma(data, end); comma >= 0 {
		end = comma + 1
	}
	return append(append([]byte(nil), data[:start]...), data[end:]...)
}

func previousTOMLComma(data []byte, index int) int {
	for index > 0 {
		index--
		if strings.ContainsRune(" \t\r\n", rune(data[index])) {
			continue
		}
		if data[index] == ',' {
			return index
		}
		return -1
	}
	return -1
}

func nextTOMLComma(data []byte, index int) int {
	for index < len(data) && strings.ContainsRune(" \t\r\n", rune(data[index])) {
		index++
	}
	if index < len(data) && data[index] == ',' {
		return index
	}
	return -1
}

func emptyCodexRootBody(root []byte) []byte {
	lineEnd := bytes.IndexByte(root, '\n')
	if lineEnd < 0 || len(bytes.TrimSpace(root[lineEnd+1:])) == 0 {
		return nil
	}
	return bytes.Clone(root[lineEnd+1:])
}
