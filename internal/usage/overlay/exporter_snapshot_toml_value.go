package overlay

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

type snapshotTOMLValueParser struct {
	data   []byte
	index  int
	budget *tomlParseBudget
}

func decodeSnapshotTOMLValue(data []byte, budget *tomlParseBudget) (any, error) {
	parser := snapshotTOMLValueParser{data: data, budget: budget}
	value, err := parser.parseValue()
	if err != nil {
		return nil, err
	}
	parser.skipHorizontal()
	if parser.index != len(data) {
		return nil, fmt.Errorf("unexpected TOML exporter data")
	}
	return value, nil
}

func (p *snapshotTOMLValueParser) parseValue() (any, error) {
	p.skipHorizontal()
	if p.index >= len(p.data) {
		return nil, fmt.Errorf("empty TOML exporter value")
	}
	if err := p.parserBudget().addNodes(1); err != nil {
		return nil, err
	}
	switch p.data[p.index] {
	case '\'', '"':
		return p.parseString()
	case '{':
		return p.parseInlineTable()
	case '[':
		return nil, fmt.Errorf("TOML exporter arrays are unsupported")
	default:
		return p.parseBare()
	}
}

func (p *snapshotTOMLValueParser) parseString() (string, error) {
	start := p.index
	parser := tomlValueParser{data: p.data, index: p.index}
	if err := parser.parseString(); err != nil {
		return "", err
	}
	p.index = parser.index
	raw := p.data[start:p.index]
	if bytes.HasPrefix(raw, []byte(`"""`)) || bytes.HasPrefix(raw, []byte("'''")) {
		return "", fmt.Errorf("multiline exporter strings are unsupported")
	}
	if raw[0] == '\'' {
		return string(raw[1 : len(raw)-1]), nil
	}
	value, err := strconv.Unquote(string(raw))
	if err != nil {
		return "", fmt.Errorf("decode exporter string")
	}
	return value, nil
}

func (p *snapshotTOMLValueParser) parseInlineTable() (map[string]any, error) {
	if err := p.parserBudget().enter(); err != nil {
		return nil, err
	}
	defer p.budget.leave()
	p.index++
	result := map[string]any{}
	p.skipHorizontal()
	if p.consume('}') {
		return result, nil
	}
	for {
		parts, err := p.parseInlineKey()
		if err != nil {
			return nil, err
		}
		value, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		if err := insertSnapshotValue(result, parts, value); err != nil {
			return nil, err
		}
		p.skipHorizontal()
		if p.consume('}') {
			return result, nil
		}
		if !p.consume(',') {
			return nil, fmt.Errorf("inline exporter fields require commas")
		}
		p.skipHorizontal()
	}
}

func (p *snapshotTOMLValueParser) parseInlineKey() ([]string, error) {
	start := p.index
	equals, err := scanAssignmentEquals(p.data, start)
	if err != nil {
		return nil, err
	}
	for _, value := range p.data[start:equals] {
		if value == '\n' || value == '#' || value == '}' || value == ',' {
			return nil, fmt.Errorf("invalid inline exporter key")
		}
	}
	parts, err := parseTOMLKeyPath(strings.TrimSpace(string(p.data[start:equals])))
	p.index = equals + 1
	if err == nil {
		err = p.parserBudget().addNodes(len(parts))
	}
	return parts, err
}

func (p *snapshotTOMLValueParser) parserBudget() *tomlParseBudget {
	if p.budget == nil {
		p.budget = newTOMLParseBudget()
	}
	return p.budget
}

func (p *snapshotTOMLValueParser) parseBare() (any, error) {
	start := p.index
	for p.index < len(p.data) && !strings.ContainsRune(" \t\r\n,#]}", rune(p.data[p.index])) {
		p.index++
	}
	switch string(p.data[start:p.index]) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return nil, fmt.Errorf("exporter values must be strings, booleans, or tables")
	}
}

func (p *snapshotTOMLValueParser) skipHorizontal() {
	for p.index < len(p.data) && strings.ContainsRune(" \t\r", rune(p.data[p.index])) {
		p.index++
	}
}

func (p *snapshotTOMLValueParser) consume(value byte) bool {
	if p.index >= len(p.data) || p.data[p.index] != value {
		return false
	}
	p.index++
	return true
}
