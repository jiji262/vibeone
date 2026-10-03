package overlay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

var codexOwnedFields = []string{"exporter", "trace_exporter", "metrics_exporter", "log_user_prompt"}

// legacyCodexAppliedValues 是旧版本写进用户 config.toml、现已不再写的接管值:
// 2026-09-30 之前 log_user_prompt 强制为 true。恢复时同样认作「我们的」,否则老用户停用后
// 这个 true 会被当成用户改动留下并记冲突。只收这一个字段:其余字段的写入值没变过,
// 放宽它们只会把用户的真实改动误还原。
var legacyCodexAppliedValues = map[string][]byte{"log_user_prompt": []byte("true")}

type tomlField struct {
	key                  string
	start, valueEnd, end int
	value                []byte
	parts                []string
	suffix               []byte
}

func restoreCodex(data []byte, raw json.RawMessage, options Options) ([]byte, []string, error) {
	var owned codexOwnership
	if err := json.Unmarshal(raw, &owned); err != nil {
		return nil, nil, fmt.Errorf("decode Codex owned table: %w", err)
	}
	result, conflicts, err := restoreCodexOwned(data, owned, options)
	if err != nil {
		return nil, nil, err
	}
	if err := rejectLeftoverCodexToken(result, owned, options.sourceToken(Codex)); err != nil {
		return nil, nil, err
	}
	return result, conflicts, nil
}

// rejectLeftoverCodexToken 是与写法无关的兜底:恢复结果里若还留着本机 usage token(而原文件本身不含),
// 说明生效期间接管字段被改成了恢复逻辑认不出的等价写法(多段点号键、展开成子表、根级内联表、删掉表头……)。
// 此时宁可拒绝且零写入,也不能「停用成功」却把本机 token 留在用户的 config.toml 里。
func rejectLeftoverCodexToken(result []byte, owned codexOwnership, token string) error {
	if token == "" {
		return nil
	}
	// 按出现次数比:原文件里本就有的(旧版本残留)照常还原,多出来的才是这次没清掉的。
	inOriginal := 0
	for _, original := range [][]byte{owned.Table, owned.RemovedSections, owned.RootOwnedAssignments} {
		inOriginal += bytes.Count(original, []byte(token))
	}
	if bytes.Count(result, []byte(token)) <= inOriginal {
		return nil
	}
	return fmt.Errorf("restore Codex OTel table: VibeOne's local exporter (header %q) would remain in ~/.codex/config.toml "+
		"in a layout it cannot restore; put the [otel] settings back as VibeOne wrote them, or delete the lines "+
		"that contain %q", UsageTokenHeader, UsageTokenHeader)
}

func restoreCodexOwned(data []byte, owned codexOwnership, options Options) ([]byte, []string, error) {
	if err := validateCodex(data); err != nil {
		return nil, nil, err
	}
	data, err := moveCodexRootOTelIntoTable(data)
	if err != nil {
		return nil, nil, err
	}
	currentRange, currentRoot := exactCodexRoot(data)
	_, originalRoot := exactCodexRoot(owned.Table)
	_, appliedRoot := exactCodexRoot(codexOverlayTable(options))
	merged, conflicts, err := mergeCodexRoot(codexRootMerge{
		current: currentRoot, original: originalRoot,
		applied: appliedRoot, localToken: options.sourceToken(Codex),
	})
	if err != nil {
		return nil, nil, err
	}
	if len(conflicts) == 0 && len(owned.RootOwnedAssignments) == 0 &&
		codexOTelRangesContiguous(data) && sameCodexUnowned(data, owned.Table) {
		ranges := codexOTelRanges(data)
		replacement := append(bytes.Clone(owned.Table), codexExternalWhitespace(data, owned.Table)...)
		result := replaceCodexRanges(data, ranges, replacement)
		result = removeCodexSeparator(result, currentRange, owned)
		if err := validateCodex(result); err != nil {
			return nil, nil, err
		}
		return result, nil, nil
	}
	removed := filterRemovedCodexSections(owned.RemovedSections, conflicts)
	merged, err = appendRemovedCodexSections(merged, removed)
	if err != nil {
		return nil, nil, err
	}
	result := replaceExactCodexRoot(data, currentRange, merged)
	result = removeCodexSeparator(result, currentRange, owned)
	result, err = restoreCodexRootAssignments(result, owned.RootOwnedAssignments, conflicts)
	if err != nil {
		return nil, nil, err
	}
	if err := validateCodex(result); err != nil {
		return nil, nil, fmt.Errorf("restore Codex OTel table: %w", err)
	}
	return result, conflicts, nil
}

// removeCodexSeparator 撤掉 apply 追加 [otel] 时加的那个空行。只在 [otel] 前确实是空行(连续两个换行)时才删:
// [otel] 被挪到紧贴上一行的位置(例如规整后放在第一个表头之前)时,前一个换行属于上一行,删掉会把两行粘在一起。
func removeCodexSeparator(result []byte, current byteRange, owned codexOwnership) []byte {
	if len(owned.Table) == 0 && owned.SeparatorAdded && current.start > 1 && current.start <= len(result) &&
		result[current.start-1] == '\n' && result[current.start-2] == '\n' {
		return append(result[:current.start-1], result[current.start:]...)
	}
	return result
}

type codexRootMerge struct {
	current, original []byte
	// applied 是本二进制会生成的 root,命中即认作「我们的」。
	applied []byte
	// localToken 是「不能留在用户配置里」的本机凭据。
	localToken string
}

func mergeCodexRoot(input codexRootMerge) ([]byte, []string, error) {
	currentFields, err := directTOMLFields(input.current)
	if err != nil {
		return nil, nil, err
	}
	appliedFields, err := directTOMLFields(input.applied)
	if err != nil {
		return nil, nil, err
	}
	result := bytes.Clone(input.current)
	conflicts := make([]string, 0)
	for _, key := range codexOwnedFields {
		currentField, present := currentFields[key]
		appliedField := appliedFields[key]
		if !present || !codexAppliedValue(key, currentField.value, appliedField.value) {
			conflicts = append(conflicts, "otel."+key)
			if present {
				result = sanitizeCodexConflict(codexConflictSanitize{data: result, field: currentField, token: input.localToken})
				currentFields, err = directTOMLFields(result)
				if err != nil {
					return nil, nil, err
				}
			}
			continue
		}
		originalGroup, groupErr := ownedTOMLFields(input.original, key)
		if groupErr != nil {
			return nil, nil, groupErr
		}
		replacement := collectTOMLFields(input.original, originalGroup)
		replacement = mergeTOMLFieldSuffix(tomlSuffixMerge{
			replacement: replacement, original: originalGroup, current: currentField, applied: appliedField,
		})
		result = replaceTOMLField(result, currentField, replacement)
		currentFields, err = directTOMLFields(result)
		if err != nil {
			return nil, nil, err
		}
	}
	if emptyTOMLTable(result) && len(input.original) == 0 {
		result = emptyCodexRootBody(result)
	}
	return result, conflicts, nil
}

// codexAppliedValue 判定当前值是不是我们写的:本二进制的写入值,或旧版本的写入值。
func codexAppliedValue(key string, current, applied []byte) bool {
	if sameTOMLValue(current, applied) {
		return true
	}
	legacy, known := legacyCodexAppliedValues[key]
	return known && sameTOMLValue(current, legacy)
}

// exactCodexRoot 找 [otel] 表本身(不含 [otel.x] 子表)。直接用 collectTOMLHeaders 已解析的表头:
// parseCollectedHeader 容忍 `[otel] # 注释`,若拿整行重走严格解析会认不出这张表,停用就把 token 留在文件里。
func exactCodexRoot(data []byte) (byteRange, []byte) {
	headers := collectTOMLHeaders(data)
	for index, header := range headers {
		if header.array || !isCodexOTelRoot(header.canonical) {
			continue
		}
		end := len(data)
		if index+1 < len(headers) {
			end = headers[index+1].start
		}
		return byteRange{start: header.start, end: end}, data[header.start:end]
	}
	return byteRange{start: len(data), end: len(data)}, nil
}

func replaceExactCodexRoot(data []byte, target byteRange, root []byte) []byte {
	if target.start == len(data) && target.end == len(data) {
		return appendCodexTable(data, root)
	}
	result := append([]byte(nil), data[:target.start]...)
	result = append(result, root...)
	return append(result, data[target.end:]...)
}

func replaceTOMLField(data []byte, field tomlField, replacement []byte) []byte {
	result := append([]byte(nil), data[:field.start]...)
	result = append(result, replacement...)
	return append(result, data[field.end:]...)
}

func appendTOMLField(table, field []byte) []byte {
	if len(table) == 0 {
		table = []byte("[otel]\n")
	}
	return append(table, field...)
}

func sameTOMLValue(left, right []byte) bool {
	return len(right) > 0 && bytes.Equal(canonicalTOMLValue(left), canonicalTOMLValue(right))
}

func canonicalTOMLValue(value []byte) []byte {
	result := make([]byte, 0, len(value))
	quote := byte(0)
	for index := 0; index < len(value); index++ {
		current := value[index]
		if quote != 0 {
			result = append(result, current)
			if current == quote && (quote == '\'' || !escapedAt(value, index)) {
				quote = 0
			}
			continue
		}
		if current == '\'' || current == '"' {
			quote = current
			result = append(result, current)
			continue
		}
		if current == '#' {
			for index < len(value) && value[index] != '\n' {
				index++
			}
			continue
		}
		if !strings.ContainsRune(" \t\r\n", rune(current)) {
			result = append(result, current)
		}
	}
	return result
}

func skipTOMLBodySpace(data []byte, index int) int {
	for index < len(data) {
		if strings.ContainsRune(" \t\r\n", rune(data[index])) {
			index++
			continue
		}
		if data[index] != '#' {
			return index
		}
		index = assignmentLineEnd(data, index)
	}
	return index
}

func assignmentLineEnd(data []byte, index int) int {
	for index < len(data) && data[index] != '\n' {
		index++
	}
	if index < len(data) {
		index++
	}
	return index
}

func emptyTOMLTable(table []byte) bool {
	if len(table) == 0 {
		return true
	}
	lineEnd := bytes.IndexByte(table, '\n')
	if lineEnd < 0 {
		return true
	}
	for _, line := range bytes.Split(table[lineEnd+1:], []byte{'\n'}) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 && trimmed[0] != '#' {
			return false
		}
	}
	return true
}
