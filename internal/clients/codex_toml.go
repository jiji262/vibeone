package clients

import (
	"bytes"
	"encoding/json"
	"slices"
	"sort"

	"cursor/internal/usage/overlay"
)

// codexDoc 是 config.toml 的只读结构视图,建立在 overlay 的严格校验与字节定位之上:
// 根赋值(第一个表头之前)与各张表的表头、表内赋值,全部带字节偏移,供按表定位与定向改写。
type codexDoc struct {
	data     []byte
	root     []overlay.TOMLAssignment
	rootEnd  int
	sections []codexSection
}

// codexSection 是一张表:[header.Start, end) 到下一个表头为止;bodyEnd 是最后一条赋值之后
// (没有赋值时为表头行之后),表尾的空行与注释不算这张表的正文。
type codexSection struct {
	header  overlay.TOMLHeader
	end     int
	bodyEnd int
	fields  []overlay.TOMLAssignment
}

// parseCodexDoc 先过严格校验(只会比 codex 严),再定位根赋值与各表。校验不过即返回错误。
func parseCodexDoc(data []byte) (codexDoc, error) {
	if err := overlay.ValidateCodexTOML(data); err != nil {
		return codexDoc{}, err
	}
	headers := overlay.CodexTOMLHeaders(data)
	doc := codexDoc{data: data, rootEnd: len(data)}
	if len(headers) > 0 {
		doc.rootEnd = headers[0].Start
	}
	root, err := overlay.CodexTOMLAssignments(data, 0, doc.rootEnd)
	if err != nil {
		return codexDoc{}, err
	}
	doc.root = root
	for index, header := range headers {
		end := len(data)
		if index+1 < len(headers) {
			end = headers[index+1].Start
		}
		section, err := parseCodexSection(data, header, end)
		if err != nil {
			return codexDoc{}, err
		}
		doc.sections = append(doc.sections, section)
	}
	return doc, nil
}

func parseCodexSection(data []byte, header overlay.TOMLHeader, end int) (codexSection, error) {
	bodyStart := end
	if newline := bytes.IndexByte(data[header.Start:end], '\n'); newline >= 0 {
		bodyStart = header.Start + newline + 1
	}
	fields, err := overlay.CodexTOMLAssignments(data, bodyStart, end)
	if err != nil {
		return codexSection{}, err
	}
	bodyEnd := bodyStart
	if len(fields) > 0 {
		bodyEnd = fields[len(fields)-1].End
	}
	return codexSection{header: header, end: end, bodyEnd: bodyEnd, fields: fields}, nil
}

// rootField 返回根部单段键 key 的赋值。
func (doc codexDoc) rootField(key string) (overlay.TOMLAssignment, bool) {
	return singleKeyField(doc.root, key)
}

// rootString 返回根部单段键 key 的字符串取值;不存在或不是字符串时 ok=false。
func (doc codexDoc) rootString(key string) (string, bool) {
	field, ok := doc.rootField(key)
	if !ok {
		return "", false
	}
	return tomlStringValue(field.Value)
}

// table 返回键路径恰为 parts 的普通表(不含 [[数组表]] 与子表)。
func (doc codexDoc) table(parts ...string) (codexSection, bool) {
	for _, section := range doc.sections {
		if !section.header.Array && slices.Equal(section.header.Parts, parts) {
			return section, true
		}
	}
	return codexSection{}, false
}

// stringField 返回表内单段键 key 的字符串取值。
func (section codexSection) stringField(key string) (string, bool) {
	field, ok := singleKeyField(section.fields, key)
	if !ok {
		return "", false
	}
	return tomlStringValue(field.Value)
}

func singleKeyField(fields []overlay.TOMLAssignment, key string) (overlay.TOMLAssignment, bool) {
	for _, field := range fields {
		if len(field.Parts) == 1 && field.Parts[0] == key {
			return field, true
		}
	}
	return overlay.TOMLAssignment{}, false
}

// tomlStringValue 解码单行字符串取值:基本字符串按 JSON 转义规则(与 tomlString 写入时一致),
// 字面字符串去掉单引号;多行字符串与其它类型返回 ok=false。
func tomlStringValue(raw []byte) (string, bool) {
	text := string(raw)
	switch {
	case len(text) >= 2 && text[0] == '"' && !bytes.HasPrefix(raw, []byte(`"""`)):
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", false
		}
		return value, true
	case len(text) >= 2 && text[0] == '\'' && !bytes.HasPrefix(raw, []byte("'''")):
		return text[1 : len(text)-1], true
	default:
		return "", false
	}
}

// byteEdit 把 data[start:end) 换成 text;start==end 即在该处插入。
type byteEdit struct {
	start, end int
	text       []byte
}

// applyByteEdits 按起点顺序应用互不重叠的编辑;同一起点时插入排在替换之前。
func applyByteEdits(data []byte, edits []byteEdit) []byte {
	sorted := slices.Clone(edits)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].start != sorted[j].start {
			return sorted[i].start < sorted[j].start
		}
		return sorted[i].end < sorted[j].end
	})
	result := make([]byte, 0, len(data))
	cursor := 0
	for _, edit := range sorted {
		result = append(result, data[cursor:edit.start]...)
		result = append(result, edit.text...)
		cursor = edit.end
	}
	return append(result, data[cursor:]...)
}

// sectionRemoval 删除表的正文 [表头, bodyEnd);前面紧挨一个空行时一并删掉,避免留下连续空行。
func sectionRemoval(data []byte, section codexSection) byteEdit {
	start := section.header.Start
	if start >= 2 && data[start-1] == '\n' && data[start-2] == '\n' {
		start--
	}
	return byteEdit{start: start, end: section.bodyEnd}
}
