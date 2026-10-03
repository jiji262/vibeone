package overlay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

type codexOwnership struct {
	Table                []byte `json:"table,omitempty"`
	RemovedSections      []byte `json:"removed_sections,omitempty"`
	RootOwnedAssignments []byte `json:"root_owned_assignments,omitempty"`
	SeparatorAdded       bool   `json:"separator_added,omitempty"`
}

type byteRange struct {
	start int
	end   int
}

type tomlHeader struct {
	start     int
	otel      bool
	canonical string
	parts     []string
	array     bool
}

func applyCodex(data []byte, options Options) ([]byte, json.RawMessage, error) {
	if err := validateCodex(data); err != nil {
		return nil, nil, err
	}
	rootOwnedRanges, err := codexRootOwnedRanges(data)
	if err != nil {
		return nil, nil, err
	}
	rootOwned := collectRanges(data, rootOwnedRanges)
	withoutRootOwned, err := moveCodexRootOTelIntoTable(replaceCodexRanges(data, rootOwnedRanges, nil))
	if err != nil {
		return nil, nil, err
	}
	ranges := codexOTelRanges(withoutRootOwned)
	removedRanges := codexOwnedSectionRanges(withoutRootOwned)
	owned := codexOwnership{
		Table:                collectRanges(withoutRootOwned, ranges),
		RemovedSections:      collectRanges(withoutRootOwned, removedRanges),
		RootOwnedAssignments: rootOwned,
		SeparatorAdded:       len(ranges) == 0 && len(withoutRootOwned) > 0 && !bytes.HasSuffix(withoutRootOwned, []byte("\n\n")),
	}
	encodedOwned, err := json.Marshal(owned)
	if err != nil {
		return nil, nil, err
	}
	withoutSections := replaceCodexRanges(withoutRootOwned, removedRanges, nil)
	result, err := applyCodexRoot(withoutSections, codexOverlayTable(options))
	if err != nil {
		return nil, nil, err
	}
	if err := validateCodex(result); err != nil {
		return nil, nil, fmt.Errorf("generated Codex overlay is invalid: %w", err)
	}
	return result, encodedOwned, nil
}

func validateCodex(data []byte) error {
	if err := validateTOML(data); err != nil {
		return fmt.Errorf("Codex config is invalid TOML: %w", err)
	}
	return nil
}

func codexOverlayTable(options Options) []byte {
	var builder strings.Builder
	builder.WriteString("[otel]\n")
	for _, signal := range []struct{ key, path string }{
		{"exporter", "/v1/logs"},
		{"trace_exporter", "/v1/traces"},
		{"metrics_exporter", "/v1/metrics"},
	} {
		builder.WriteString(signal.key + " = " + codexLocalExporter(options, signal.path) + "\n")
	}
	// 提示词原文不进用量链路:Codex 默认即 false(prompt 记为 [REDACTED],token 照常上报),
	// 用量统计用不到原文;强制 false 后转发给用户自有 exporter 的数据也不含原文。与 Claude 侧 facts-only 一致。
	builder.WriteString("log_user_prompt = false\n")
	return []byte(builder.String())
}

func codexLocalExporter(options Options, path string) string {
	return `{ otlp-http = { endpoint = ` + tomlString(options.Endpoint+path) +
		`, protocol = "binary", headers = { ` + tomlString(UsageTokenHeader) + ` = ` +
		tomlString(options.sourceToken(Codex)) + ` } } }`
}

func tomlString(value string) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func codexOTelRanges(data []byte) []byteRange {
	headers := collectTOMLHeaders(data)
	ranges := make([]byteRange, 0, len(headers))
	for index, header := range headers {
		if !header.otel {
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

func collectTOMLHeaders(data []byte) []tomlHeader {
	lines := bytes.SplitAfter(data, []byte{'\n'})
	headers := make([]tomlHeader, 0)
	offset := 0
	state := tomlCollectionState{}
	for _, line := range lines {
		trimmed := bytes.TrimSpace(line)
		if state.depth == 0 && state.quote == "" {
			if header, valid := parseCollectedHeader(trimmed); valid {
				header.start = offset
				headers = append(headers, header)
				offset += len(line)
				continue
			}
		}
		state.advance(line)
		offset += len(line)
	}
	return headers
}

type tomlCollectionState struct {
	depth int
	quote string
}

func (s *tomlCollectionState) advance(line []byte) {
	for index := 0; index < len(line); index++ {
		if s.quote != "" {
			width := len(s.quote)
			if bytes.HasPrefix(line[index:], []byte(s.quote)) && (s.quote == "'''" || !escapedAt(line, index)) {
				s.quote = ""
				index += width - 1
			}
			continue
		}
		if line[index] == '#' {
			return
		}
		if line[index] == '\'' || line[index] == '"' {
			s.quote = string(line[index])
			if index+2 < len(line) && line[index] == line[index+1] && line[index] == line[index+2] {
				s.quote = string(line[index : index+3])
				index += 2
			}
			continue
		}
		if line[index] == '[' || line[index] == '{' {
			s.depth++
		} else if line[index] == ']' || line[index] == '}' {
			s.depth--
		}
	}
}

func parseCollectedHeader(line []byte) (tomlHeader, bool) {
	if len(line) == 0 || line[0] != '[' {
		return tomlHeader{}, false
	}
	array := bytes.HasPrefix(line, []byte("[["))
	end, err := scanTOMLHeader(line, 0, array)
	if err != nil {
		return tomlHeader{}, false
	}
	rest := bytes.TrimSpace(line[end:])
	if len(rest) > 0 && rest[0] != '#' {
		return tomlHeader{}, false
	}
	parts, parsedArray, err := parseTOMLHeader(line[:end])
	if err != nil {
		return tomlHeader{}, false
	}
	canonical := canonicalTOMLKeyPath(parts)
	return tomlHeader{otel: tomlKeyPathHasPrefix(parts, []string{"otel"}), canonical: canonical, parts: parts, array: parsedArray}, true
}

func headerOwnsOTel(header []byte) bool {
	parsed, valid := parseCollectedHeader(bytes.TrimSpace(header))
	return valid && parsed.otel
}

func findClosingQuote(value string, start int) int {
	for index := start; index < len(value); index++ {
		if value[index] == '"' && !escapedAt([]byte(value), index) {
			return index
		}
	}
	return -1
}

func advanceMultilineState(line []byte, state string) string {
	for index := 0; index+2 < len(line); index++ {
		triple := string(line[index : index+3])
		if state != "" {
			if triple == state && (state == "'''" || !escapedAt(line, index)) {
				state = ""
				index += 2
			}
			continue
		}
		if line[index] == '#' {
			break
		}
		if triple == `"""` || triple == "'''" {
			state = triple
			index += 2
		}
	}
	return state
}

func escapedAt(line []byte, index int) bool {
	count := 0
	for index > 0 && line[index-1] == '\\' {
		count++
		index--
	}
	return count%2 == 1
}

func collectRanges(data []byte, ranges []byteRange) []byte {
	var result []byte
	for _, current := range ranges {
		result = append(result, data[current.start:current.end]...)
	}
	return result
}

func replaceCodexRanges(data []byte, ranges []byteRange, replacement []byte) []byte {
	if len(ranges) == 0 {
		return appendCodexTable(data, replacement)
	}
	var result []byte
	cursor := 0
	for index, current := range ranges {
		result = append(result, data[cursor:current.start]...)
		if index == 0 {
			result = append(result, replacement...)
		}
		cursor = current.end
	}
	return append(result, data[cursor:]...)
}

func appendCodexTable(data, table []byte) []byte {
	result := bytes.Clone(data)
	if len(table) == 0 {
		return result
	}
	if len(result) > 0 && result[len(result)-1] != '\n' {
		result = append(result, '\n')
	}
	if len(result) > 0 && !bytes.HasSuffix(result, []byte("\n\n")) {
		result = append(result, '\n')
	}
	return append(result, table...)
}
