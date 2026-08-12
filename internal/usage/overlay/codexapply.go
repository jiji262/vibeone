package overlay

import (
	"bytes"
	"fmt"
)

func applyCodexRoot(data, applied []byte) ([]byte, error) {
	target, currentRoot := exactCodexRoot(data)
	_, appliedRoot := exactCodexRoot(applied)
	if len(currentRoot) == 0 {
		return appendCodexTable(data, appliedRoot), nil
	}
	result := bytes.Clone(currentRoot)
	appliedFields, err := directTOMLFields(appliedRoot)
	if err != nil {
		return nil, err
	}
	for _, key := range codexOwnedFields {
		currentFields, fieldErr := ownedTOMLFields(result, key)
		if fieldErr != nil {
			return nil, fieldErr
		}
		replacement := appliedRoot[appliedFields[key].start:appliedFields[key].end]
		if len(currentFields) > 0 {
			result = replaceTOMLFields(result, currentFields, replacement)
		} else {
			result = appendTOMLField(result, replacement)
		}
	}
	return replaceExactCodexRoot(data, target, result), nil
}

func codexOwnedSectionRanges(data []byte) []byteRange {
	headers := collectTOMLHeaders(data)
	ranges := make([]byteRange, 0)
	for index, header := range headers {
		if header.array || !ownedCodexSection(header.parts) {
			continue
		}
		end := len(data)
		if index+1 < len(headers) {
			end = headers[index+1].start
		}
		ranges = append(ranges, byteRange{start: header.start, end: end})
	}
	return ranges
}

func ownedCodexSection(parts []string) bool {
	for _, key := range codexOwnedFields {
		if tomlKeyPathHasPrefix(parts, []string{"otel", key}) {
			return true
		}
	}
	return false
}

func appendRemovedCodexSections(table, removed []byte) ([]byte, error) {
	if len(removed) == 0 {
		return table, nil
	}
	if len(table) > 0 && !bytes.HasSuffix(table, []byte{'\n'}) {
		table = append(table, '\n')
	}
	result := append(table, removed...)
	if err := validateCodex(result); err != nil {
		return nil, fmt.Errorf("restore Codex owned sections: %w", err)
	}
	return result, nil
}
