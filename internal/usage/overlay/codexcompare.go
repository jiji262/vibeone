package overlay

import (
	"bytes"
	"strings"
)

func sameCodexUnowned(current, original []byte) bool {
	currentRootRange, currentRoot := exactCodexRoot(current)
	_, originalRoot := exactCodexRoot(original)
	currentLayout, currentErr := codexUnownedRootBytes(currentRoot)
	originalLayout, originalErr := codexUnownedRootBytes(originalRoot)
	if currentErr != nil || originalErr != nil || !sameCodexRootLayout(currentLayout, originalLayout) {
		return false
	}
	return sameUnownedSections(current[currentRootRange.end:], original)
}

func codexOTelRangesContiguous(data []byte) bool {
	ranges := codexOTelRanges(data)
	for index := 1; index < len(ranges); index++ {
		if ranges[index-1].end != ranges[index].start {
			return false
		}
	}
	return true
}

func sameCodexRootLayout(current, original []byte) bool {
	currentBody, currentSpace := splitTrailingSpace(current)
	originalBody, originalSpace := splitTrailingSpace(original)
	return bytes.Equal(currentBody, originalBody) && len(currentSpace) >= len(originalSpace)
}

func codexExternalWhitespace(current, original []byte) []byte {
	currentSection, canonical := lastCodexOTelSection(current, "")
	originalSection, _ := lastCodexOTelSection(original, canonical)
	_, currentSpace := splitTrailingSpace(currentSection)
	_, originalSpace := splitTrailingSpace(originalSection)
	baseline := len(originalSpace)
	if isCodexOTelRoot(canonical) {
		baseline = terminalLineBreakSize(currentSpace)
	}
	if len(currentSpace) <= baseline {
		return nil
	}
	return bytes.Clone(currentSpace[baseline:])
}

func isCodexOTelRoot(canonical string) bool {
	return canonical == canonicalTOMLKeyPath([]string{"otel"})
}

func terminalLineBreakSize(space []byte) int {
	if bytes.HasPrefix(space, []byte("\r\n")) {
		return 2
	}
	if len(space) > 0 && (space[0] == '\r' || space[0] == '\n') {
		return 1
	}
	return 0
}

func lastCodexOTelSection(data []byte, canonical string) ([]byte, string) {
	headers := collectTOMLHeaders(data)
	var selected []byte
	selectedCanonical := canonical
	for index, header := range headers {
		if !header.otel || (canonical != "" && header.canonical != canonical) {
			continue
		}
		end := len(data)
		if index+1 < len(headers) {
			end = headers[index+1].start
		}
		selected, selectedCanonical = data[header.start:end], header.canonical
	}
	return selected, selectedCanonical
}

func splitTrailingSpace(data []byte) ([]byte, []byte) {
	index := len(bytes.TrimRight(data, " \t\r\n"))
	return data[:index], data[index:]
}

func codexUnownedRootBytes(root []byte) ([]byte, error) {
	fields, err := directTOMLFields(root)
	if err != nil {
		return nil, err
	}
	result := bytes.Clone(root)
	for _, key := range codexOwnedFields {
		field, exists := fields[key]
		if !exists {
			continue
		}
		result = replaceTOMLField(result, field, nil)
		fields, err = directTOMLFields(result)
		if err != nil {
			return nil, err
		}
	}
	return result, nil
}

func sameUnownedSections(current, original []byte) bool {
	return equalSectionFingerprints(sectionFingerprints(current), sectionFingerprints(original))
}

func sectionFingerprints(data []byte) []string {
	result := make([]string, 0)
	headers := collectTOMLHeaders(data)
	for index, header := range headers {
		if !header.otel || ownedCodexSection(header.parts) || isCodexOTelRoot(header.canonical) {
			continue
		}
		end := len(data)
		if index+1 < len(headers) {
			end = headers[index+1].start
		}
		entry := header.canonical + "\x00" + fingerprint(bytes.TrimSpace(data[header.start:end]))
		result = append(result, entry)
	}
	return result
}

func equalSectionFingerprints(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index, value := range left {
		if right[index] != value {
			return false
		}
	}
	return true
}

func filterRemovedCodexSections(data []byte, conflicts []string) []byte {
	blocked := map[string]bool{}
	for _, conflict := range conflicts {
		blocked[strings.TrimPrefix(conflict, "otel.")] = true
	}
	headers := collectTOMLHeaders(data)
	result := make([]byte, 0, len(data))
	for index, header := range headers {
		parts := header.parts
		end := len(data)
		if index+1 < len(headers) {
			end = headers[index+1].start
		}
		if len(parts) < 2 || !blocked[parts[1]] {
			result = append(result, data[header.start:end]...)
		}
	}
	return result
}
