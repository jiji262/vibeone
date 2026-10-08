package clients

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"cursor/internal/logger"
	"cursor/internal/usage/overlay"
)

// restoreCodexConfig 恢复 config.toml。条目没有 codexOwned(旧版本、或本会话回退了整份模板)时整份写回快照。
// 有 codexOwned 时:live 恰是「快照按 live 里的我方值合并」的结果即走快路径,整份写回快照(逐字节还原);
// 否则字段级——撤掉仍是我方值的部分,放回移走与改写掉的原字节,接管期间用户的其它修改保留,
// 用户改过的受管项按策略保留(作为冲突返回)或换回原字节。live 读不了或无法严格解析、结果校验不过、
// 结果仍残留我方值(且快照原文没有)时,一律整份写回快照。
func restoreCodexConfig(file managedFile, entry manifestClientState, policy RestorePolicy) (RestoreSummary, error) {
	plan, err := planCodexConfigRestore(file, entry, policy)
	if err != nil {
		return RestoreSummary{}, err
	}
	if plan.fallback {
		logger.Infof("Codex config.toml 无法按字段恢复,已整份写回本次接管前的快照")
	}
	if plan.whole {
		return plan.summary, restoreFile(file, entry)
	}
	path, err := file.path()
	if err != nil {
		return RestoreSummary{}, err
	}
	if !plan.existed && len(bytes.TrimSpace(plan.result)) == 0 {
		if err := removeFileNoFollow(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return RestoreSummary{}, fmt.Errorf("删除 %s 失败: %w", path, err)
		}
		return plan.summary, nil
	}
	return plan.summary, atomicWrite(path, plan.result)
}

// codexConfigPlan 是一次 config.toml 恢复的结果(尚未落盘):whole 表示整份写回快照,否则写 result。
// fallback 标出字段级结果不可用而退回整份写回。
type codexConfigPlan struct {
	whole    bool
	fallback bool
	result   []byte
	existed  bool
	summary  RestoreSummary
}

// planCodexConfigRestore 算出恢复结果与摘要,只读不写;预演(RestoreConflicts)与恢复共用。
func planCodexConfigRestore(file managedFile, entry manifestClientState, policy RestorePolicy) (codexConfigPlan, error) {
	whole := codexConfigPlan{whole: true, summary: RestoreSummary{Mode: RestoreModeWholeFile}}
	if entry.CodexOwned == nil {
		return whole, nil
	}
	path, err := file.path()
	if err != nil {
		return codexConfigPlan{}, err
	}
	original, err := codexSnapshotBytes(file, entry)
	if err != nil {
		return codexConfigPlan{}, err
	}
	live, readErr := readFileNoFollow(path)
	doc, parseErr := parseCodexDoc(live)
	if readErr != nil || parseErr != nil {
		return whole, nil
	}
	if codexLiveIsMergeOf(doc, original, *entry.CodexOwned) {
		summary := RestoreSummary{Mode: RestoreModeField, RestoredKeys: changedItems(codexItems(live), codexItems(original))}
		return codexConfigPlan{whole: true, summary: summary}, nil
	}
	result, conflicts := unmergeCodexConfig(doc, *entry.CodexOwned, policy == RestoreSnapshotValues)
	if err := overlay.ValidateCodexTOML(result); err != nil || codexOurValueCount(result) > codexOurValueCount(original) {
		whole.fallback = true
		return whole, nil
	}
	after := codexItems(result)
	summary := RestoreSummary{
		Mode:             RestoreModeField,
		RestoredKeys:     changedItems(codexItems(live), after),
		KeptExternalKeys: conflicts,
		PreservedEdits:   withoutItems(changedItems(codexItems(original), after), conflicts),
	}
	return codexConfigPlan{result: result, existed: entry.Files[file.snapshotName].Existed, summary: summary}, nil
}

func codexSnapshotBytes(file managedFile, entry manifestClientState) ([]byte, error) {
	if !entry.Files[file.snapshotName].Existed {
		return nil, nil
	}
	data, err := readFileNoFollow(snapshotFilePath(file.snapshotName))
	if err != nil {
		return nil, fmt.Errorf("读取快照 %s 失败: %w", file.snapshotName, err)
	}
	return data, nil
}

// codexLiveIsMergeOf 是快路径判据:按 live 里我方表的地址与推理强度重新合并快照,结果与 live 逐字节相同,
// 且移走的原字节与条目记下的一致(接管期间没有吸收过用户的新改动)。重算用空的判定范围,与首次接管一致。
func codexLiveIsMergeOf(doc codexDoc, original []byte, owned codexOwnedState) bool {
	target, ok := codexTargetFromLive(doc)
	if !ok {
		return false
	}
	merged, err := mergeCodexConfig(original, target, codexOwnership{})
	if err != nil || !bytes.Equal(merged.output, doc.data) {
		return false
	}
	return mapsEqualOrEmpty(merged.setAside.Root, owned.Root) && slices.EqualFunc(merged.setAside.Sections, owned.Sections,
		func(left, right codexSetAside) bool {
			return left.Raw == right.Raw && slices.Equal(left.Path, right.Path)
		})
}

func mapsEqualOrEmpty(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if other, ok := right[key]; !ok || other != value {
			return false
		}
	}
	return true
}

// codexTargetFromLive 从 live 的我方表与根部推理强度还原出写入它时的我方值。
func codexTargetFromLive(doc codexDoc) (codexTarget, bool) {
	section, ok := doc.ourProviderTable()
	if !ok {
		return codexTarget{}, false
	}
	baseURL, _ := section.stringField("base_url")
	relayBaseURL, trimmed := strings.CutSuffix(baseURL, codexRelayPathSuffix)
	effort, hasEffort := doc.rootString(codexReasoningEffortKey)
	return codexTarget{relayBaseURL: relayBaseURL, effort: effort}, trimmed && hasEffort
}

// codexOurValueCount 数出文本里的我方值:回环 /codex/v1 的 base_url、name = "VibeOne"、vibeone- 模型(任意表)。
// 结果比快照原文多,说明有我方值换了位置留了下来(例如被复制进别的表),字段级恢复认不出它。
func codexOurValueCount(data []byte) int {
	text := string(data)
	count := 0
	for _, baseURL := range scanTOMLStrings(text, "base_url") {
		if isOurCodexBaseURL(baseURL) {
			count++
		}
	}
	for _, name := range scanTOMLStrings(text, "name") {
		if name == codexProviderName {
			count++
		}
	}
	for _, model := range scanTOMLStrings(text, codexModelKey) {
		if isOurAliasValue(model) {
			count++
		}
	}
	return count
}

// logCodexRestoreConflicts 记下恢复时保留的冲突项(只记键名与表名,不记值)。
func logCodexRestoreConflicts(conflicts []string) {
	if len(conflicts) == 0 {
		return
	}
	logger.Infof("恢复 Codex 配置时保留了接管期间被改动的项 keys=%s", strings.Join(conflicts, ","))
}
