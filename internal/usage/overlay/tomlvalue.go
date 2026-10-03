package overlay

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var tomlBareValuePattern = regexp.MustCompile(`^(?:true|false|[+-]?(?:inf|nan)|[+-]?(?:0|[1-9](?:_?[0-9])*)|0x[0-9A-Fa-f](?:_?[0-9A-Fa-f])*|0o[0-7](?:_?[0-7])*|0b[01](?:_?[01])*|[+-]?(?:(?:0|[1-9](?:_?[0-9])*)\.[0-9](?:_?[0-9])*(?:[eE][+-]?[0-9](?:_?[0-9])*)?|(?:0|[1-9](?:_?[0-9])*)[eE][+-]?[0-9](?:_?[0-9])*)|[0-9]{4}-[0-9]{2}-[0-9]{2}(?:[Tt ][0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?(?:[Zz]|[+-][0-9]{2}:[0-9]{2})?)?|[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]+)?)$`)
var tomlDateCandidate = regexp.MustCompile(`^(?:[0-9]{4}-[0-9]{2}-[0-9]{2}|[0-9]{2}:[0-9]{2}:[0-9]{2})`)
var tomlIntegerPattern = regexp.MustCompile(`^[+-]?(?:0|[1-9](?:_?[0-9])*)$|^(?:0x[0-9A-Fa-f](?:_?[0-9A-Fa-f])*|0o[0-7](?:_?[0-7])*|0b[01](?:_?[01])*)$`)

type tomlValueParser struct {
	data   []byte
	index  int
	budget *tomlParseBudget
}

func (p *tomlValueParser) parseValue() error {
	if err := p.parserBudget().addNodes(1); err != nil {
		return err
	}
	p.skipHorizontal()
	if p.index >= len(p.data) {
		return fmt.Errorf("empty TOML value")
	}
	switch p.data[p.index] {
	case '"', '\'':
		return p.parseString()
	case '[':
		return p.parseArray()
	case '{':
		return p.parseInlineTable()
	default:
		return p.parseBare()
	}
}

func (p *tomlValueParser) parseString() error {
	quote := p.data[p.index]
	multiline := p.index+2 < len(p.data) && p.data[p.index+1] == quote && p.data[p.index+2] == quote
	width := 1
	if multiline {
		width = 3
	}
	p.index += width
	for p.index < len(p.data) {
		if !multiline && p.data[p.index] == '\n' {
			return fmt.Errorf("newline in single-line string")
		}
		if p.data[p.index] == quote && p.hasRepeated(quote, width) && (quote == '\'' || !escapedAt(p.data, p.index)) {
			p.index += width
			return nil
		}
		if quote == '"' && p.data[p.index] == '\\' {
			if err := p.consumeBasicEscape(multiline); err != nil {
				return err
			}
			continue
		}
		// 多行字符串里的换行可以是 CRLF;单独的 CR 已由 checkTOMLRawBytes 拒绝。
		if p.data[p.index] < 0x20 && p.data[p.index] != '\n' && p.data[p.index] != '\t' && (!multiline || p.data[p.index] != '\r') {
			return fmt.Errorf("control byte in TOML string")
		}
		p.index++
	}
	return fmt.Errorf("unterminated TOML string")
}

func (p *tomlValueParser) consumeBasicEscape(multiline bool) error {
	p.index++
	if multiline && lineEndingBackslash(p.data, p.index) {
		for p.index < len(p.data) && strings.ContainsRune(" \t\r\n", rune(p.data[p.index])) {
			p.index++
		}
		return nil
	}
	if p.index >= len(p.data) || !strings.ContainsRune(`btnfr"\\`, rune(p.data[p.index])) && p.data[p.index] != 'u' && p.data[p.index] != 'U' {
		return fmt.Errorf("invalid TOML string escape")
	}
	escape := p.data[p.index]
	p.index++
	if escape == 'u' {
		return p.consumeHex(4)
	}
	if escape == 'U' {
		return p.consumeHex(8)
	}
	return nil
}

func (p *tomlValueParser) consumeHex(count int) error {
	if p.index+count > len(p.data) {
		return fmt.Errorf("short unicode escape")
	}
	for _, value := range p.data[p.index : p.index+count] {
		if !strings.ContainsRune("0123456789abcdefABCDEF", rune(value)) {
			return fmt.Errorf("invalid unicode escape")
		}
	}
	codepoint, err := strconv.ParseUint(string(p.data[p.index:p.index+count]), 16, 32)
	if err != nil || codepoint > 0x10ffff || codepoint >= 0xd800 && codepoint <= 0xdfff {
		return fmt.Errorf("invalid Unicode scalar escape")
	}
	p.index += count
	return nil
}

func (p *tomlValueParser) parseArray() error {
	if err := p.parserBudget().enter(); err != nil {
		return err
	}
	defer p.budget.leave()
	p.index++
	p.skipArraySpace()
	if p.consume(']') {
		return nil
	}
	for {
		if err := p.parseValue(); err != nil {
			return err
		}
		p.skipArraySpace()
		if p.consume(']') {
			return nil
		}
		if !p.consume(',') {
			return fmt.Errorf("array values require commas")
		}
		p.skipArraySpace()
		if p.consume(']') {
			return nil
		}
	}
}

func (p *tomlValueParser) parseInlineTable() error {
	if err := p.parserBudget().enter(); err != nil {
		return err
	}
	defer p.budget.leave()
	p.index++
	semantic := newTOMLSemanticWithBudget(p.budget)
	p.skipHorizontal()
	if p.consume('}') {
		return nil
	}
	for {
		parts, err := p.parseInlineKey()
		if err != nil {
			return err
		}
		if err := p.parseValue(); err != nil {
			return err
		}
		if err := semantic.assign(parts); err != nil {
			return err
		}
		p.skipHorizontal()
		if p.consume('}') {
			return nil
		}
		if !p.consume(',') {
			return fmt.Errorf("inline table entries require commas")
		}
		p.skipHorizontal()
		if p.index >= len(p.data) || p.data[p.index] == '\n' || p.data[p.index] == '}' {
			return fmt.Errorf("invalid inline table entry")
		}
	}
}

func (p *tomlValueParser) parseInlineKey() ([]string, error) {
	start := p.index
	equals, err := scanAssignmentEquals(p.data, start)
	if err != nil {
		return nil, err
	}
	for _, value := range p.data[start:equals] {
		if value == '\n' || value == '#' || value == '}' || value == ',' {
			return nil, fmt.Errorf("invalid inline table key")
		}
	}
	parts, err := parseTOMLKeyPath(strings.TrimSpace(string(p.data[start:equals])))
	p.index = equals + 1
	return parts, err
}

func (p *tomlValueParser) parseBare() error {
	start := p.index
	for p.index < len(p.data) && !strings.ContainsRune(" \t\r\n,#]}", rune(p.data[p.index])) {
		p.index++
	}
	value := p.data[start:p.index]
	if !tomlBareValuePattern.Match(value) || !validTOMLDateTime(string(value)) || !validTOMLNumber(string(value)) {
		return fmt.Errorf("invalid bare TOML value")
	}
	return nil
}

func validTOMLNumber(value string) bool {
	clean := strings.ReplaceAll(value, "_", "")
	if tomlIntegerPattern.MatchString(value) {
		_, err := strconv.ParseInt(clean, 0, 64)
		return err == nil
	}
	if tomlDateCandidate.MatchString(value) || value == "true" || value == "false" || strings.Contains(value, "inf") || strings.Contains(value, "nan") {
		return true
	}
	if strings.ContainsAny(value, ".eE") {
		number, err := strconv.ParseFloat(clean, 64)
		return err == nil && !math.IsInf(number, 0)
	}
	return true
}

func validTOMLDateTime(value string) bool {
	if !tomlDateCandidate.MatchString(value) {
		return true
	}
	normalized := strings.Replace(value, " ", "T", 1)
	normalized = strings.Replace(normalized, "t", "T", 1)
	normalized = strings.Replace(normalized, "z", "Z", 1)
	layouts := []string{"2006-01-02", "15:04:05", "2006-01-02T15:04:05", time.RFC3339Nano}
	for _, layout := range layouts {
		if _, err := time.Parse(layout, normalized); err == nil {
			return true
		}
	}
	return false
}

func (p *tomlValueParser) skipHorizontal() {
	for p.index < len(p.data) && strings.ContainsRune(" \t\r", rune(p.data[p.index])) {
		p.index++
	}
}

func (p *tomlValueParser) skipArraySpace() {
	for p.index < len(p.data) {
		if strings.ContainsRune(" \t\r\n", rune(p.data[p.index])) {
			p.index++
			continue
		}
		if p.data[p.index] != '#' {
			return
		}
		for p.index < len(p.data) && p.data[p.index] != '\n' {
			p.index++
		}
	}
}

func (p *tomlValueParser) parserBudget() *tomlParseBudget {
	if p.budget == nil {
		p.budget = newTOMLParseBudget()
	}
	return p.budget
}

func (p *tomlValueParser) hasRepeated(value byte, count int) bool {
	return p.index+count <= len(p.data) && string(p.data[p.index:p.index+count]) == strings.Repeat(string(value), count)
}

func (p *tomlValueParser) consume(value byte) bool {
	if p.index >= len(p.data) || p.data[p.index] != value {
		return false
	}
	p.index++
	return true
}

// lineEndingBackslash:多行基本字符串里,反斜杠后只跟空白再换行(LF 或 CRLF)时,
// 它吞掉到下一个非空白字符为止的全部空白与换行(TOML 1.0 的 line ending backslash)。
func lineEndingBackslash(data []byte, index int) bool {
	for index < len(data) && (data[index] == ' ' || data[index] == '\t') {
		index++
	}
	return index < len(data) && (data[index] == '\n' || (data[index] == '\r' && index+1 < len(data) && data[index+1] == '\n'))
}
