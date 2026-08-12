package overlay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

var codexOwnedFields = []string{"exporter", "trace_exporter", "metrics_exporter", "log_user_prompt"}

type tomlField struct {
	key                  string
	start, valueEnd, end int
	value                []byte
	parts                []string
	suffix               []byte
}

func restoreCodex(data []byte, raw json.RawMessage, options Options) ([]byte, []string, error) {
	if err := validateCodex(data); err != nil {
		return nil, nil, err
	}
	var owned codexOwnership
	if err := json.Unmarshal(raw, &owned); err != nil {
		return nil, nil, fmt.Errorf("decode Codex owned table: %w", err)
	}
	currentRange, currentRoot := exactCodexRoot(data)
	_, originalRoot := exactCodexRoot(owned.Table)
	_, appliedRoot := exactCodexRoot(codexOverlayTable(options))
	merged, conflicts, err := mergeCodexRoot(codexRootMerge{
		current: currentRoot, original: originalRoot, applied: appliedRoot, localToken: options.sourceToken(Codex),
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
	result = insertCodexRootAssignments(result, owned.RootOwnedAssignments)
	if err := validateCodex(result); err != nil {
		return nil, nil, fmt.Errorf("restore Codex OTel table: %w", err)
	}
	return result, conflicts, nil
}

func removeCodexSeparator(result []byte, current byteRange, owned codexOwnership) []byte {
	if len(owned.Table) == 0 && owned.SeparatorAdded && current.start > 0 && current.start <= len(result) && result[current.start-1] == '\n' {
		return append(result[:current.start-1], result[current.start:]...)
	}
	return result
}

type codexRootMerge struct {
	current, original, applied []byte
	localToken                 string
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
		if !present || !sameTOMLValue(currentField.value, appliedFields[key].value) {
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
			replacement: replacement, original: originalGroup, current: currentField, applied: appliedFields[key],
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

func exactCodexRoot(data []byte) (byteRange, []byte) {
	headers := collectTOMLHeaders(data)
	for index, header := range headers {
		lineEnd := bytes.IndexByte(data[header.start:], '\n')
		if lineEnd < 0 {
			lineEnd = len(data) - header.start
		}
		canonical, array, err := canonicalTOMLHeader(bytes.TrimSpace(data[header.start : header.start+lineEnd]))
		if err != nil || array || !isCodexOTelRoot(canonical) {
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
