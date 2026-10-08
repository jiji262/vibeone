package clients

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
)

// RestorePolicy 是恢复时对「接管期间被外部改过的受管项」的处理。
type RestorePolicy string

const (
	// RestoreKeepExternal 保留外部修改。默认策略,停服与退出时的恢复也是这一结论。
	RestoreKeepExternal RestorePolicy = "keep-external"
	// RestoreSnapshotValues 把这些受管项换回本次接管前的值;其余字段仍按字段级合并,接管期间的其它修改照样保留。
	RestoreSnapshotValues RestorePolicy = "snapshot"
)

// 恢复方式:field 按字段恢复(接管期间的其它修改保留);whole-file 整份写回本次接管前的快照
// (文件无法按字段处理时的退路,改动前的文件在备份目录里)。
const (
	RestoreModeField     = "field"
	RestoreModeWholeFile = "whole-file"
)

// RestoreSummary 描述一次恢复做了什么。只有键名与路径,不含任何取值(取值可能是密钥)。
// 键名:Claude 为 settings.json 的顶层键或 env.<键>;Codex 为 config.toml 的根键路径或表头路径。
type RestoreSummary struct {
	Mode string `json:"mode"`
	// RestoredKeys 是这次被换回接管前状态的项(换回原值或删掉我方写入)。
	RestoredKeys []string `json:"restoredKeys,omitempty"`
	// KeptExternalKeys 是接管期间被外部改过、按策略保留下来的受管项。
	KeptExternalKeys []string `json:"keptExternalKeys,omitempty"`
	// PreservedEdits 是接管期间其它被保留的修改(与接管前快照不同的非受管项)。
	PreservedEdits []string `json:"preservedEdits,omitempty"`
	// BackupFiles 是恢复前写下的备份文件路径。
	BackupFiles []string `json:"backupFiles,omitempty"`
}

// ParseRestorePolicy 解析前端传来的策略,空串即默认。未知取值报错,调用方据此在改动任何东西之前拒绝。
func ParseRestorePolicy(value string) (RestorePolicy, error) {
	switch RestorePolicy(value) {
	case "", RestoreKeepExternal:
		return RestoreKeepExternal, nil
	case RestoreSnapshotValues:
		return RestoreSnapshotValues, nil
	default:
		return "", fmt.Errorf("未知的恢复策略 %q", value)
	}
}

// RestoreConflicts 预演默认策略下的恢复,返回会保留下来的外部修改;只读,不写任何文件。
// 没有快照条目、条目陈旧(停用时只归档不恢复,见 RetireStaleSnapshot)时为空。
// 前端据此决定「停用接管」是否给出三选一。
func RestoreConflicts(clientID string) ([]string, error) {
	files := clientFiles(clientID)
	if files == nil {
		return nil, fmt.Errorf("未知客户端 %s", clientID)
	}
	manifest, err := loadManifest()
	if err != nil {
		return nil, err
	}
	entry, exists := manifest.Clients[clientID]
	if !exists || liveFreeOfTakeover(clientID, entryOwnership(entry)) {
		return nil, nil
	}
	if clientID == serverconfig.ClientCodex {
		plan, err := planCodexConfigRestore(files[1], entry, RestoreKeepExternal)
		return plan.summary.KeptExternalKeys, err
	}
	plan, err := planClaudeRestore(files[0], entry, RestoreKeepExternal)
	return plan.summary.KeptExternalKeys, err
}

// changedItems 返回两份「项 → 内容」里不同的项(一边独有也算),按名字排序。
func changedItems(before, after map[string]string) []string {
	var changed []string
	for name, value := range before {
		if other, ok := after[name]; !ok || other != value {
			changed = append(changed, name)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			changed = append(changed, name)
		}
	}
	slices.Sort(changed)
	return changed
}

// withoutItems 去掉 names 里与 excluded 相同、或位于 excluded 之下(以「excluded.」开头)的项。
func withoutItems(names []string, excluded []string) []string {
	var kept []string
	for _, name := range names {
		if !slices.ContainsFunc(excluded, func(item string) bool {
			return name == item || strings.HasPrefix(name, item+".")
		}) {
			kept = append(kept, name)
		}
	}
	return kept
}

// codexItems 把 config.toml 拆成「根键路径 / 表头路径 → 去掉首尾空白的原文」,供摘要比对;无法严格解析时为空。
func codexItems(data []byte) map[string]string {
	doc, err := parseCodexDoc(data)
	if err != nil {
		return nil
	}
	items := map[string]string{}
	for _, field := range doc.root {
		items[strings.Join(field.Parts, ".")] = string(bytes.TrimSpace(data[field.Start:field.End]))
	}
	for _, section := range doc.sections {
		name := strings.Join(section.header.Parts, ".")
		if section.header.Array {
			name += "[]"
		}
		items[name] += string(bytes.TrimSpace(data[section.header.Start:section.bodyEnd]))
	}
	return items
}
