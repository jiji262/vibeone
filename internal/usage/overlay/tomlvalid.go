package overlay

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

type tomlValidator struct {
	data     []byte
	index    int
	semantic *tomlSemantic
	budget   *tomlParseBudget
}

func validateTOML(data []byte) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("input is not UTF-8")
	}
	if err := checkTOMLRawBytes(data); err != nil {
		return err
	}
	budget := newTOMLParseBudget()
	validator := tomlValidator{data: data, semantic: newTOMLSemanticWithBudget(budget), budget: budget}
	for validator.skipSpaceAndComments() {
		var err error
		if validator.data[validator.index] == '[' {
			err = validator.parseHeader()
		} else {
			err = validator.parseAssignment()
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (v *tomlValidator) skipSpaceAndComments() bool {
	for v.index < len(v.data) {
		switch v.data[v.index] {
		case ' ', '\t', '\r', '\n':
			v.index++
		case '#':
			v.skipComment()
		default:
			return true
		}
	}
	return false
}

func (v *tomlValidator) parseHeader() error {
	start := v.index
	array := bytes.HasPrefix(v.data[start:], []byte("[["))
	end, err := scanTOMLHeader(v.data, start, array)
	if err != nil {
		return err
	}
	parts, _, err := parseTOMLHeader(v.data[start:end])
	if err != nil {
		return err
	}
	if err := v.semantic.openHeader(parts, array); err != nil {
		return err
	}
	v.index = end
	return v.finishLine("table header")
}

func scanTOMLHeader(data []byte, start int, array bool) (int, error) {
	closing := 1
	if array {
		closing = 2
	}
	index := start + closing
	quote := byte(0)
	for index < len(data) {
		current := data[index]
		if current == '\n' {
			return 0, fmt.Errorf("unterminated table header")
		}
		if quote != 0 {
			if current == quote && (quote == '\'' || !escapedAt(data, index)) {
				quote = 0
			}
			index++
			continue
		}
		if current == '\'' || current == '"' {
			quote = current
			index++
			continue
		}
		if bytes.HasPrefix(data[index:], bytes.Repeat([]byte{']'}, closing)) {
			return index + closing, nil
		}
		index++
	}
	return 0, fmt.Errorf("unterminated table header")
}

func (v *tomlValidator) parseAssignment() error {
	start := v.index
	equals, err := scanAssignmentEquals(v.data, start)
	if err != nil {
		return err
	}
	parts, err := parseTOMLKeyPath(strings.TrimSpace(string(v.data[start:equals])))
	if err != nil {
		return err
	}
	parser := tomlValueParser{data: v.data, index: equals + 1, budget: v.budget}
	if err := parser.parseValue(); err != nil {
		return err
	}
	if err := v.semantic.assign(parts); err != nil {
		return err
	}
	v.index = parser.index
	return v.finishLine("assignment")
}

func scanAssignmentEquals(data []byte, start int) (int, error) {
	quote := byte(0)
	for index := start; index < len(data); index++ {
		current := data[index]
		if quote != 0 {
			if current == quote && (quote == '\'' || !escapedAt(data, index)) {
				quote = 0
			}
			continue
		}
		if current == '\'' || current == '"' {
			quote = current
		} else if current == '=' {
			return index, nil
		} else if current == '\n' || current == '#' {
			break
		}
	}
	return 0, fmt.Errorf("assignment is missing equals sign")
}

func (v *tomlValidator) finishLine(kind string) error {
	for v.index < len(v.data) && strings.ContainsRune(" \t\r", rune(v.data[v.index])) {
		v.index++
	}
	if v.index < len(v.data) && v.data[v.index] == '#' {
		v.skipComment()
	}
	if v.index < len(v.data) && v.data[v.index] != '\n' {
		return fmt.Errorf("unexpected data after %s", kind)
	}
	return nil
}

func (v *tomlValidator) skipComment() {
	for v.index < len(v.data) && v.data[v.index] != '\n' {
		v.index++
	}
}

// checkTOMLRawBytes:TOML 1.0 不允许原样出现 Tab 以外的控制字符(含 DEL)——注释、字符串里都不行,
// 字符串要用转义;CR 只能作为 CRLF 的一部分。真机 codex 对这些一律拒绝,校验器只能比 codex 严、不能比它松。
func checkTOMLRawBytes(data []byte) error {
	for index, value := range data {
		switch {
		case value == '\r':
			if index+1 >= len(data) || data[index+1] != '\n' {
				return fmt.Errorf("bare carriage return in TOML")
			}
		case value == '\t' || value == '\n':
		case value < 0x20 || value == 0x7f:
			return fmt.Errorf("control byte 0x%02x in TOML", value)
		}
	}
	return nil
}
