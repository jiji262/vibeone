package clients

import (
	"slices"

	"cursor/internal/usage/overlay"
)

// [features] 与 [tools] 是多键的表:接管期间用户可能重新建一张同名表(Codex 的 /experimental 开关、
// codex features enable 都会写),里面只有新开的那一项。按整张表「谁新用谁」会把原表里用户没碰过的键
// 整批丢掉,所以这两组按键合并:同一键以较新的为准,另一边独有的键补上。

// tomlBodyFields 返回一段根赋值或一整张表的赋值(表取表内的);无法解析返回 false。
func tomlBodyFields(raw string) (codexDoc, []overlay.TOMLAssignment, bool) {
	doc, err := parseCodexDoc([]byte(raw))
	if err != nil {
		return codexDoc{}, nil, false
	}
	if len(doc.sections) > 0 {
		return doc, doc.sections[0].fields, true
	}
	return doc, doc.root, true
}

func fieldPaths(fields []overlay.TOMLAssignment) [][]string {
	paths := make([][]string, 0, len(fields))
	for _, field := range fields {
		paths = append(paths, field.Parts)
	}
	return paths
}

// missingTOMLLines 返回 extra 里键路径不在 present 中的赋值行(原字节,保证以换行结尾)。
// extra 来自写入时已过严格校验的原字节;万一解析不了就整段返回,交给结果校验决定是否整份回退。
func missingTOMLLines(extra string, present [][]string) []byte {
	doc, fields, ok := tomlBodyFields(extra)
	if !ok {
		return withTrailingNewline(extra)
	}
	var lines []byte
	for _, field := range fields {
		if slices.ContainsFunc(present, func(path []string) bool { return slices.Equal(path, field.Parts) }) {
			continue
		}
		lines = append(lines, withTrailingNewline(string(doc.data[field.Start:field.End]))...)
	}
	return lines
}

// unionTOMLRaw 以 newer 为准,补上 older 里 newer 没有的键;两者是同一张表或同一组根级点号键。
func unionTOMLRaw(newer, older string) string {
	_, fields, ok := tomlBodyFields(newer)
	if !ok {
		return newer
	}
	return string(withTrailingNewline(newer)) + string(missingTOMLLines(older, fieldPaths(fields)))
}

// rootPathsWithHead 返回首段键为 head 的根赋值的完整键路径。
func rootPathsWithHead(root []overlay.TOMLAssignment, head string) [][]string {
	var paths [][]string
	for _, field := range root {
		if field.Parts[0] == head {
			paths = append(paths, field.Parts)
		}
	}
	return paths
}
