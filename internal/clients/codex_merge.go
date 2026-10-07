package clients

import (
	"slices"

	"cursor/internal/usage/overlay"
)

// codexNeutralizedRootKeys 是接管期间暂时移走的根键(首段键名,点号键与内联表一并算)。
// 抓包(codex 0.154,临时 CODEX_HOME + 本地假上游)证实:web_search、model_reasoning_summary、
// features 会改变发往中继的请求体;forced_login_method = "chatgpt" 让 Codex 拒绝占位 key 并删掉
// auth.json;根级 profile 让 0.154 拒绝启动、旧版本可能用 profile 里的 provider 绕开中继。
// 其余几项在 0.154 下请求体不变,按红队清单保守移走——旧模板一律不写它们,效果相同。
var codexNeutralizedRootKeys = []string{
	"profile", "service_tier", "web_search", "model_reasoning_summary", "model_supports_reasoning_summaries",
	"model_verbosity", "forced_login_method", "preferred_auth_method", "features", "tools",
}

// codexNeutralizedTables 是整张移走的表(连同子表)的首段键。
var codexNeutralizedTables = []string{"features", "tools"}

// codexMergeUnsupported 标出不能定向合并的写法;调用方据此回退整份模板(旧行为)。
type codexMergeUnsupported struct {
	reason string
}

func (e *codexMergeUnsupported) Error() string {
	return "config.toml 的写法不支持定向合并: " + e.reason
}

// codexMergeResult 是合并产物,以及这次从 live 里移走或改写掉的用户原字节。
type codexMergeResult struct {
	output   []byte
	setAside codexOwnedState
}

type codexMerger struct {
	doc      codexDoc
	target   codexTarget
	owner    codexOwnership
	edits    []byteEdit
	setAside codexOwnedState
}

// mergeCodexConfig 把接管定向写进 base:根部受管键原位换成我方值(缺的补在根部末尾),
// 中和清单里的根键与表、用户自己的 [model_providers.custom] 暂时移走,我方表写在根部之后
// (已有我方表则原位替换)。其余内容逐字节不动。空文件的结果与 codexConfigForRelay 逐字节一致。
func mergeCodexConfig(base []byte, target codexTarget, owner codexOwnership) (codexMergeResult, error) {
	doc, err := parseCodexDoc(base)
	if err != nil {
		return codexMergeResult{}, &codexMergeUnsupported{reason: err.Error()}
	}
	merger := &codexMerger{doc: doc, target: target, owner: owner}
	if err := merger.planRoot(); err != nil {
		return codexMergeResult{}, err
	}
	ours, err := merger.planSections()
	if err != nil {
		return codexMergeResult{}, err
	}
	merger.planInsertions(ours)
	output := applyByteEdits(base, merger.edits)
	if err := overlay.ValidateCodexTOML(output); err != nil {
		return codexMergeResult{}, &codexMergeUnsupported{reason: "合并结果校验失败: " + err.Error()}
	}
	return codexMergeResult{output: output, setAside: merger.setAside}, nil
}

func (m *codexMerger) planRoot() error {
	for _, field := range m.doc.root {
		head := field.Parts[0]
		raw := m.doc.data[field.Start:field.End]
		switch {
		case head == codexProvidersKey:
			return &codexMergeUnsupported{reason: "根部用点号键或内联表写了 model_providers"}
		case slices.Contains(codexManagedRootKeys, head):
			if len(field.Parts) != 1 {
				return &codexMergeUnsupported{reason: "受管根键 " + head + " 写成了点号键"}
			}
			if !m.owner.ownsRootKey(m.doc, head) {
				m.setAside.addRoot(head, raw)
			}
			m.edits = append(m.edits, byteEdit{start: field.Start, end: field.End, text: []byte(m.target.rootLine(head))})
		case slices.Contains(codexNeutralizedRootKeys, head):
			m.setAside.addRoot(head, raw)
			m.edits = append(m.edits, byteEdit{start: field.Start, end: field.End})
		}
	}
	return nil
}

// planSections 移走用户的 [model_providers.custom](含子表)与中和清单里的表,返回已有的我方表。
// 已有我方表时,custom 下的子表是挂在我方 provider 上的,随我方表撤掉,不当成用户原字节记下。
func (m *codexMerger) planSections() (*codexSection, error) {
	var ours *codexSection
	_, oursExists := m.doc.ourProviderTable()
	for index := range m.doc.sections {
		section := m.doc.sections[index]
		custom, neutralized := codexSectionKind(section.header.Parts)
		if !custom && !neutralized {
			continue
		}
		if section.header.Array {
			return nil, &codexMergeUnsupported{reason: "受管的表写成了数组表"}
		}
		if custom && len(section.header.Parts) == 2 && isOurProviderSection(section) {
			ours = &m.doc.sections[index]
			continue
		}
		if !custom || !oursExists {
			m.setAside.addSection(section.header.Parts, m.doc.data[section.header.Start:section.bodyEnd])
		}
		m.edits = append(m.edits, sectionRemoval(m.doc.data, section))
	}
	return ours, nil
}

// codexSectionKind 判定表是否属于 [model_providers.custom](含子表)或中和清单里的表。
func codexSectionKind(parts []string) (custom bool, neutralized bool) {
	custom = len(parts) >= 2 && parts[0] == codexProvidersKey && parts[1] == codexProviderID
	return custom, slices.Contains(codexNeutralizedTables, parts[0])
}

func isOurProviderSection(section codexSection) bool {
	name, _ := section.stringField("name")
	return name == codexProviderName
}

// planInsertions 在根部末尾(最后一条根赋值之后;没有根赋值就在文件开头)补上缺的受管键,
// 没有我方表时紧接着写入一张;有我方表时原位替换它的正文。
func (m *codexMerger) planInsertions(ours *codexSection) {
	data := m.doc.data
	at := 0
	if len(m.doc.root) > 0 {
		at = m.doc.root[len(m.doc.root)-1].End
	}
	var text []byte
	for _, key := range codexManagedRootKeys {
		if _, present := m.doc.rootField(key); !present {
			text = append(text, m.target.rootLine(key)...)
		}
	}
	if ours != nil {
		m.edits = append(m.edits, byteEdit{start: ours.header.Start, end: ours.bodyEnd, text: []byte(m.target.providerTable())})
	} else {
		text = append(append(text, '\n'), m.target.providerTable()...)
		if at < len(data) && data[at] != '\n' && data[at] != '\r' {
			text = append(text, '\n')
		}
	}
	if len(text) == 0 {
		return
	}
	if m.lastRootLineKept() && data[at-1] != '\n' {
		text = append([]byte{'\n'}, text...)
	}
	m.edits = append(m.edits, byteEdit{start: at, end: at, text: text})
}

// lastRootLineKept 判定最后一条根赋值是否原样保留:它会被改写或删除时,插入点之前的换行由改写结果负责。
func (m *codexMerger) lastRootLineKept() bool {
	if len(m.doc.root) == 0 {
		return false
	}
	head := m.doc.root[len(m.doc.root)-1].Parts[0]
	return !slices.Contains(codexManagedRootKeys, head) && !slices.Contains(codexNeutralizedRootKeys, head)
}
