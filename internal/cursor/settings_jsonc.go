package cursor

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
)

// 仅记录顶层键的字节位置，保留其他内容的注释、顺序、数字精度和尾逗号。
type settingsDocument struct {
	original []byte
	existed  bool
	data     []byte
	open     int
	fields   []settingsField
	values   map[string]any
}

type settingsField struct {
	key   string
	start int
	end   int
	value int
	comma int
}

func decodeCursorSettingsJSONC(data []byte) (*settingsDocument, error) {
	masked, err := maskSettingsComments(data)
	if err != nil {
		return nil, err
	}
	normalized := maskTrailingCommas(masked)
	open := nextSettingToken(normalized, 0)
	if open == len(data) || normalized[open] != '{' || !json.Valid(normalized) {
		return nil, errors.New("Grok Build 设置必须是完整的 JSON 对象")
	}
	doc := &settingsDocument{data: data, open: open, values: make(map[string]any)}
	decoder := json.NewDecoder(bytes.NewReader(normalized))
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	for decoder.More() {
		field, err := nextSettingsField(decoder, masked)
		if err != nil {
			return nil, err
		}
		doc.fields = append(doc.fields, field)
		if !slices.Contains(injectedCursorSettingsKeys, field.key) {
			continue
		}
		if _, exists := doc.values[field.key]; exists {
			return nil, errors.New("Grok Build 存在重复的代理设置，已保留原配置")
		}
		var value any
		if err := json.Unmarshal(normalized[field.value:field.end], &value); err != nil {
			return nil, err
		}
		doc.values[field.key] = value
	}
	return doc, nil
}

func nextSettingsField(decoder *json.Decoder, masked []byte) (settingsField, error) {
	begin := int(decoder.InputOffset())
	token, err := decoder.Token()
	if err != nil {
		return settingsField{}, err
	}
	field := settingsField{key: token.(string), comma: -1}
	field.start = begin + bytes.IndexByte(masked[begin:decoder.InputOffset()], '"')
	var value json.RawMessage
	if err := decoder.Decode(&value); err != nil {
		return settingsField{}, err
	}
	field.end = int(decoder.InputOffset())
	field.value = field.end - len(value)
	at := nextSettingToken(masked, field.end)
	if at < len(masked) && masked[at] == ',' {
		field.comma = at
	}
	return field, nil
}

func nextSettingToken(text []byte, at int) int {
	return len(text) - len(bytes.TrimLeft(text[at:], " \t\r\n"))
}

func settingsStringEnd(text []byte, at int) int {
	for i := at + 1; i < len(text); i++ {
		switch text[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(text)
}

// 用等长空白遮住注释和 BOM，解码器的偏移量才能对应原文件。
func maskSettingsComments(data []byte) ([]byte, error) {
	text := bytes.Clone(data)
	if bytes.HasPrefix(text, []byte("\xef\xbb\xbf")) {
		copy(text, "   ")
	}
	for i := 0; i+1 < len(text); i++ {
		if text[i] == '"' {
			i = settingsStringEnd(text, i)
			continue
		}
		if text[i] != '/' {
			continue
		}
		end := len(text)
		switch text[i+1] {
		case '/':
			if n := bytes.IndexAny(text[i+2:], "\r\n"); n >= 0 {
				end = i + 2 + n
			}
		case '*':
			n := bytes.Index(text[i+2:], []byte("*/"))
			if n == -1 {
				return nil, errors.New("JSONC 块注释未闭合")
			}
			end = i + n + 4
		default:
			continue
		}
		for j := i; j < end; j++ {
			text[j] = ' '
		}
		i = end - 1
	}
	return text, nil
}

func maskTrailingCommas(masked []byte) []byte {
	text := bytes.Clone(masked)
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '"':
			i = settingsStringEnd(text, i)
		case ',':
			at := nextSettingToken(text, i+1)
			if at < len(text) && (text[at] == '}' || text[at] == ']') && followsSettingValue(text[:i]) {
				text[i] = ' '
			}
		}
	}
	return text
}

func followsSettingValue(before []byte) bool {
	before = bytes.TrimRight(before, " \t\r\n")
	if len(before) == 0 {
		return false
	}
	return !bytes.ContainsRune([]byte("{[,"), rune(before[len(before)-1]))
}

func (doc *settingsDocument) add(values map[string]any) ([]byte, error) {
	block, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return nil, err
	}
	var result bytes.Buffer
	result.Write(doc.data[:doc.open+1])
	result.Write(bytes.TrimSuffix(block[1:], []byte("\n}")))
	if len(doc.fields) > 0 {
		result.WriteByte(',')
	}
	result.Write(doc.data[doc.open+1:])
	return result.Bytes(), nil
}

func (doc *settingsDocument) remove(keys map[string]bool) []byte {
	lastKept := -1
	for i, field := range doc.fields {
		if !keys[field.key] {
			lastKept = i
		}
	}
	var result bytes.Buffer
	from := doc.open + 1
	result.Write(doc.data[:from])
	for i, field := range doc.fields {
		prefix := doc.data[from:field.start]
		if !keys[field.key] {
			result.Write(doc.data[from:field.end])
		} else if !bytes.Equal(prefix, []byte("\n  ")) {
			result.Write(prefix)
		}
		from = field.end
		if field.comma < 0 {
			continue
		}
		result.Write(doc.data[from:field.comma])
		if !keys[field.key] && (i < lastKept || i == len(doc.fields)-1) {
			result.WriteByte(',')
		}
		from = field.comma + 1
	}
	result.Write(doc.data[from:])
	return result.Bytes()
}
