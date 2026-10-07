package clients

import (
	"errors"
	"os"
	"slices"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/logger"
)

// codexEffortHistoryLimit 是条目最多记下的推理强度个数;会话内只有改绑定才会写入新值,上限只防异常增长。
const codexEffortHistoryLimit = 4

// codexOwnedState 是 manifest 条目的可选字段 codexOwned:本会话为接管从 config.toml 移走或改写掉的
// 用户原字节。条目没有它(旧版本建的条目,或本会话回退了整份模板)时整份写回快照;有它才按字段恢复。
type codexOwnedState struct {
	// Root 按根部首段键名记原赋值行(含行尾注释与换行;同一首段的多条点号键按原顺序拼接)。
	Root map[string]string `json:"root,omitempty"`
	// Sections 是整张移走的表(表头到最后一条赋值),按移走顺序。
	Sections []codexSetAside `json:"sections,omitempty"`
	// Efforts 是本会话写进 model_reasoning_effort 的值,据此认出 live 里的推理强度是不是我方写的。
	Efforts []string `json:"efforts,omitempty"`
}

// codexSetAside 是一张被移走的表:Path 为表头键路径,Raw 为原字节。
type codexSetAside struct {
	Path []string `json:"path"`
	Raw  string   `json:"raw"`
}

func (state *codexOwnedState) addRoot(key string, raw []byte) {
	if state.Root == nil {
		state.Root = map[string]string{}
	}
	state.Root[key] += string(raw)
}

func (state *codexOwnedState) addSection(path []string, raw []byte) {
	state.Sections = append(state.Sections, codexSetAside{Path: slices.Clone(path), Raw: string(raw)})
}

// absorb 把这次移走的原字节并进条目:同一根键、同一张表以最新的为准——接管期间用户改过的,
// 停用时还原成用户最后的设置;[features]、[tools] 两组按键合并(见 codex_union.go)。返回条目是否有变化。
func (state *codexOwnedState) absorb(found codexOwnedState) bool {
	changed := false
	for key, raw := range found.Root {
		current, ok := state.Root[key]
		if ok && slices.Contains(codexNeutralizedTables, key) {
			raw = unionTOMLRaw(raw, current)
		}
		if !ok || current != raw {
			state.addRootReplacing(key, raw)
			changed = true
		}
	}
	for _, section := range found.Sections {
		changed = state.absorbSection(section) || changed
	}
	return changed
}

func (state *codexOwnedState) absorbSection(section codexSetAside) bool {
	index := slices.IndexFunc(state.Sections, func(existing codexSetAside) bool {
		return slices.Equal(existing.Path, section.Path)
	})
	if index < 0 {
		state.Sections = append(state.Sections, section)
		return true
	}
	if _, neutralized := codexSectionKind(section.Path); neutralized {
		section.Raw = unionTOMLRaw(section.Raw, state.Sections[index].Raw)
	}
	if state.Sections[index].Raw == section.Raw {
		return false
	}
	state.Sections[index] = section
	return true
}

func (state *codexOwnedState) addRootReplacing(key string, raw string) {
	if state.Root == nil {
		state.Root = map[string]string{}
	}
	state.Root[key] = raw
}

// rememberEffort 记下本次写入的推理强度,返回条目是否有变化。
func (state *codexOwnedState) rememberEffort(effort string) bool {
	if slices.Contains(state.Efforts, effort) {
		return false
	}
	state.Efforts = append(state.Efforts, effort)
	if len(state.Efforts) > codexEffortHistoryLimit {
		state.Efforts = state.Efforts[len(state.Efforts)-codexEffortHistoryLimit:]
	}
	return true
}

func (state *codexOwnedState) ownership() codexOwnership {
	if state == nil {
		return codexOwnership{}
	}
	return codexOwnership{efforts: state.Efforts}
}

// codexOwnership 是判定 live 根部受管键是否我方写入的范围:推理强度认本会话写过的值,
// 还没写过时与其余键一样沿用 codexDoc 的判据。
type codexOwnership struct {
	efforts []string
}

func (owner codexOwnership) ownsRootKey(doc codexDoc, key string) bool {
	if key != codexReasoningEffortKey || len(owner.efforts) == 0 {
		return doc.ownsRootKey(key)
	}
	value, ok := doc.rootString(key)
	return ok && slices.Contains(owner.efforts, value)
}

// codexConfigForApply 决定本次写入的 config.toml。本会话在合并模式(条目带 codexOwned)时定向合并进 live,
// 并在写任何文件之前把新移走的用户原字节记进条目;不支持的写法回退整份模板,本会话随之改为整份快照恢复。
// 没有条目、清单读不了或旧版本建的条目一律整份模板(旧行为)。
func codexConfigForApply(configPath string, target codexTarget) ([]byte, error) {
	template := []byte(codexConfigForRelay(target.relayBaseURL, target.effort))
	manifestMu.Lock()
	defer manifestMu.Unlock()
	manifest, err := loadManifest()
	if err != nil {
		return template, nil
	}
	entry, exists := manifest.Clients[serverconfig.ClientCodex]
	if !exists || entry.CodexOwned == nil {
		return template, nil
	}
	result, mergeErr := mergeLiveCodexConfig(configPath, target, entry.CodexOwned.ownership())
	if mergeErr != nil {
		logger.Infof("Codex config.toml 本次按整份模板写入,停用时整份恢复 reason=%v", mergeErr)
		entry.CodexOwned = nil
		manifest.Clients[serverconfig.ClientCodex] = entry
		return template, saveManifest(manifest)
	}
	changed := entry.CodexOwned.absorb(result.setAside)
	changed = entry.CodexOwned.rememberEffort(codexReasoningEffort(target.effort)) || changed
	if changed {
		if err := saveManifest(manifest); err != nil {
			return nil, err
		}
	}
	return result.output, nil
}

func mergeLiveCodexConfig(configPath string, target codexTarget, owner codexOwnership) (codexMergeResult, error) {
	base, err := readFileNoFollow(configPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return codexMergeResult{}, &codexMergeUnsupported{reason: "读取失败: " + err.Error()}
	}
	return mergeCodexConfig(base, target, owner)
}
