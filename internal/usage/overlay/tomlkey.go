package overlay

import (
	"fmt"
	"strconv"
	"strings"
)

func canonicalTOMLHeader(header []byte) (string, bool, error) {
	parts, array, err := parseTOMLHeader(header)
	if err != nil {
		return "", false, err
	}
	return canonicalTOMLKeyPath(parts), array, nil
}

func parseTOMLHeader(header []byte) ([]string, bool, error) {
	text := strings.TrimSpace(string(header))
	array := strings.HasPrefix(text, "[[")
	outer := 1
	if array {
		outer = 2
	}
	if len(text) < outer*2 || !strings.HasSuffix(text, strings.Repeat("]", outer)) {
		return nil, false, fmt.Errorf("unterminated table header")
	}
	body := strings.TrimSpace(text[outer : len(text)-outer])
	if body == "" {
		return nil, false, fmt.Errorf("empty table header")
	}
	parts, err := parseTOMLKeyPath(body)
	return parts, array, err
}

func canonicalTOMLKeyPath(parts []string) string {
	var result strings.Builder
	for _, part := range parts {
		result.WriteString(strconv.Itoa(len(part)))
		result.WriteByte(':')
		result.WriteString(part)
	}
	return result.String()
}

func tomlKeyPathEquals(parts []string, expected ...string) bool {
	if len(parts) != len(expected) {
		return false
	}
	return tomlKeyPathHasPrefix(parts, expected)
}

func tomlKeyPathHasPrefix(parts, prefix []string) bool {
	if len(parts) < len(prefix) {
		return false
	}
	for index, part := range prefix {
		if parts[index] != part {
			return false
		}
	}
	return true
}

func parseTOMLKeyPath(body string) ([]string, error) {
	parts := make([]string, 0, 2)
	for index := 0; index < len(body); {
		index = skipTOMLSpaces(body, index)
		part, next, err := parseTOMLKeyPart(body, index)
		if err != nil {
			return nil, err
		}
		if len(parts) == tomlMaxKeyParts {
			return nil, fmt.Errorf("TOML key has more than %d parts", tomlMaxKeyParts)
		}
		parts = append(parts, part)
		index = skipTOMLSpaces(body, next)
		if index == len(body) {
			return parts, nil
		}
		if body[index] != '.' {
			return nil, fmt.Errorf("invalid table key path")
		}
		index++
	}
	return nil, fmt.Errorf("empty table key path")
}

func parseTOMLKeyPart(body string, index int) (string, int, error) {
	if index >= len(body) {
		return "", index, fmt.Errorf("empty table key")
	}
	if body[index] == '\'' {
		end := strings.IndexByte(body[index+1:], '\'')
		if end < 0 {
			return "", index, fmt.Errorf("unterminated literal table key")
		}
		return body[index+1 : index+1+end], index + end + 2, nil
	}
	if body[index] == '"' {
		end := findClosingQuote(body, index+1)
		if end < 0 {
			return "", index, fmt.Errorf("unterminated basic table key")
		}
		value, err := strconv.Unquote(body[index : end+1])
		return value, end + 1, err
	}
	end := index
	for end < len(body) && isBareTOMLKey(body[end]) {
		end++
	}
	if end == index {
		return "", index, fmt.Errorf("invalid bare table key")
	}
	return body[index:end], end, nil
}

func skipTOMLSpaces(value string, index int) int {
	for index < len(value) && (value[index] == ' ' || value[index] == '\t') {
		index++
	}
	return index
}

func isBareTOMLKey(value byte) bool {
	return value >= 'A' && value <= 'Z' || value >= 'a' && value <= 'z' ||
		value >= '0' && value <= '9' || value == '_' || value == '-'
}
