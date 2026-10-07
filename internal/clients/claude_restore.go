package clients

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"cursor/internal/logger"
)

// claudeEnvKey 是 settings.json 里承载环境变量的顶层键。
const claudeEnvKey = "env"

// claudeBaseline 是字段级恢复的基线:existed=false 时 object 为空对象。
type claudeBaseline struct {
	object  map[string]any
	existed bool
}

// restoreClaude 按默认策略恢复 settings.json,返回保留下来的冲突键(见 restoreClaudeWithPolicy)。
func restoreClaude(file managedFile, entry manifestClientState) ([]string, error) {
	summary, err := restoreClaudeWithPolicy(file, entry, RestoreKeepExternal)
	return summary.KeptExternalKeys, err
}

// restoreClaudeWithPolicy 字段级恢复 settings.json:只把仍是我方值的键换回快照原值,
// 接管期间用户新增的设置一律保留;被第三方改过的受管键按策略保留(作为冲突返回)或换回快照值。
// 任一侧无法按对象解析(或 live 已不存在)时回退整份写回,与旧行为完全一致。
// 「我方值」另认条目记下的本会话写入地址(非回环中继)。
func restoreClaudeWithPolicy(file managedFile, entry manifestClientState, policy RestorePolicy) (RestoreSummary, error) {
	plan, err := planClaudeRestore(file, entry, policy)
	if err != nil {
		return RestoreSummary{}, err
	}
	if plan.whole {
		// 快路径与回退共用整份写回:未改动时逐字节等于快照,existed=false 时删除。
		return plan.summary, restoreFile(file, entry)
	}
	path, err := file.path()
	if err != nil {
		return RestoreSummary{}, err
	}
	return plan.summary, writeClaudeRestored(path, plan.merged, plan.existed)
}

// claudeRestorePlan 是一次恢复的结果(尚未落盘):whole 表示整份写回快照,否则写 merged。
type claudeRestorePlan struct {
	whole   bool
	merged  map[string]any
	existed bool
	summary RestoreSummary
}

// planClaudeRestore 算出恢复结果与摘要,只读不写;预演(RestoreConflicts)与恢复共用。
func planClaudeRestore(file managedFile, entry manifestClientState, policy RestorePolicy) (claudeRestorePlan, error) {
	path, err := file.path()
	if err != nil {
		return claudeRestorePlan{}, err
	}
	baseline, baselineOK, err := loadClaudeBaseline(file, entry)
	if err != nil {
		return claudeRestorePlan{}, err
	}
	owner := claudeOwnership{writtenBaseURLs: entry.ClaudeBaseURLs}
	live, liveOK := readClaudeLiveObject(path)
	if !baselineOK || !liveOK {
		return claudeRestorePlan{whole: true, summary: RestoreSummary{Mode: RestoreModeWholeFile}}, nil
	}
	before := claudeItems(live)
	if owner.untouched(live, baseline.object) {
		restored := changedItems(before, claudeItems(baseline.object))
		return claudeRestorePlan{whole: true, summary: RestoreSummary{Mode: RestoreModeField, RestoredKeys: restored}}, nil
	}
	merged, conflicts := owner.mergeWithPolicy(live, baseline.object, policy == RestoreSnapshotValues)
	after := claudeItems(merged)
	summary := RestoreSummary{
		Mode:             RestoreModeField,
		RestoredKeys:     changedItems(before, after),
		KeptExternalKeys: conflicts,
		PreservedEdits:   withoutItems(changedItems(claudeItems(baseline.object), after), conflicts),
	}
	return claudeRestorePlan{merged: merged, existed: baseline.existed, summary: summary}, nil
}

// claudeItems 把 settings.json 对象拆成「顶层键 / env.<键> → JSON 编码」,供摘要比对。
func claudeItems(object map[string]any) map[string]string {
	items := map[string]string{}
	for key, value := range object {
		if env, isEnv := value.(map[string]any); isEnv && key == claudeEnvKey {
			for envKey, envValue := range env {
				items[claudeEnvKey+"."+envKey] = jsonText(envValue)
			}
			continue
		}
		items[key] = jsonText(value)
	}
	return items
}

func jsonText(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(encoded)
}

func loadClaudeBaseline(file managedFile, entry manifestClientState) (claudeBaseline, bool, error) {
	if !entry.Files[file.snapshotName].Existed {
		return claudeBaseline{object: map[string]any{}}, true, nil
	}
	data, err := readFileNoFollow(filepath.Join(originalDirPath(), file.snapshotName))
	if err != nil {
		return claudeBaseline{}, false, fmt.Errorf("读取快照 %s 失败: %w", file.snapshotName, err)
	}
	object, ok := parseClaudeObject(data, true)
	return claudeBaseline{object: object, existed: true}, ok, nil
}

func readClaudeLiveObject(path string) (map[string]any, bool) {
	data, err := readFileNoFollow(path)
	if err != nil {
		return nil, false
	}
	return parseClaudeObject(data, false)
}

// parseClaudeObject 解析为顶层对象,env 存在时也必须是对象;allowEmpty 时空白内容视为空对象
// (快照侧与 readClaudeSettings 的「空文件即首次写入」语义一致)。
func parseClaudeObject(data []byte, allowEmpty bool) (map[string]any, bool) {
	if allowEmpty && len(bytes.TrimSpace(data)) == 0 {
		return map[string]any{}, true
	}
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil || object == nil {
		return nil, false
	}
	if env, present := object[claudeEnvKey]; present {
		if _, isObject := env.(map[string]any); !isObject {
			return nil, false
		}
	}
	return object, true
}

// untouched 是快路径判据:受管键全是我方值,且去掉受管键后两侧语义相等。
func (owner claudeOwnership) untouched(live map[string]any, snapshot map[string]any) bool {
	liveEnv, _ := live[claudeEnvKey].(map[string]any)
	for _, key := range claudeManagedEnvKeys {
		if !owner.ownsManagedKey(liveEnv, key) {
			return false
		}
	}
	return jsonObjectEquals(withoutClaudeManaged(live), withoutClaudeManaged(snapshot))
}

// withoutClaudeManaged 返回去掉 8 个受管键的浅拷贝;env 因此变空时连 env 一起去掉,
// 让 applyClaude 新建的 env 与原本没有 env 的快照等价。
func withoutClaudeManaged(object map[string]any) map[string]any {
	copied := make(map[string]any, len(object))
	for key, value := range object {
		copied[key] = value
	}
	env, ok := object[claudeEnvKey].(map[string]any)
	if !ok {
		return copied
	}
	envCopy := make(map[string]any, len(env))
	for key, value := range env {
		envCopy[key] = value
	}
	for _, key := range claudeManagedEnvKeys {
		delete(envCopy, key)
	}
	if len(envCopy) == 0 {
		delete(copied, claudeEnvKey)
	} else {
		copied[claudeEnvKey] = envCopy
	}
	return copied
}

// merge 以 live 为底:仍是我方值的键换回快照原值(快照没有就删),
// 其余键原样保留。除 8 个受管键外,顶层与 env 里任何我方值(/model 持久化的别名、
// 回环 /claude 地址)同样按此处理。结果经 map 重新编码:键序与缩进按 encodeJSONFile
// 规整(与 applyClaude 相同),超过 2^53 的整数会丢精度——只在慢路径发生。
func (owner claudeOwnership) merge(live map[string]any, snapshot map[string]any) (map[string]any, []string) {
	return owner.mergeWithPolicy(live, snapshot, false)
}

// mergeWithPolicy 同 merge;revert 时被第三方改过的受管键也换回快照值(快照没有就删),不再记为冲突。
// 只动这 8 个受管键,其余键的处理与 merge 完全相同。
func (owner claudeOwnership) mergeWithPolicy(live map[string]any, snapshot map[string]any, revert bool) (map[string]any, []string) {
	liveEnv, _ := live[claudeEnvKey].(map[string]any)
	if liveEnv == nil {
		liveEnv = map[string]any{}
	}
	snapEnv, _ := snapshot[claudeEnvKey].(map[string]any)
	var conflicts []string
	for _, key := range claudeManagedEnvKeys {
		changedByOthers := !owner.ownsManagedKey(liveEnv, key) && !sameEntry(liveEnv, snapEnv, key)
		switch {
		case changedByOthers && !revert:
			conflicts = append(conflicts, claudeEnvKey+"."+key)
		case changedByOthers || owner.ownsManagedKey(liveEnv, key):
			restoreKeyFromSnapshot(liveEnv, snapEnv, key)
		}
	}
	owner.scrub(liveEnv, snapEnv, isClaudeManagedEnvKey)
	owner.scrub(live, snapshot, func(key string) bool { return key == claudeEnvKey })
	if len(liveEnv) != 0 {
		live[claudeEnvKey] = liveEnv
	} else if _, had := snapshot[claudeEnvKey]; had {
		live[claudeEnvKey] = map[string]any{}
	} else {
		delete(live, claudeEnvKey)
	}
	return live, conflicts
}

// scrub 把 target 里(skip 之外)的我方值换回快照原值,快照没有就删。
func (owner claudeOwnership) scrub(target map[string]any, snapshot map[string]any, skip func(string) bool) {
	for key, value := range target {
		if skip(key) || !owner.owns(value) {
			continue
		}
		restoreKeyFromSnapshot(target, snapshot, key)
	}
}

func restoreKeyFromSnapshot(target map[string]any, snapshot map[string]any, key string) {
	if value, ok := snapshot[key]; ok {
		target[key] = value
		return
	}
	delete(target, key)
}

func sameEntry(left map[string]any, right map[string]any, key string) bool {
	leftValue, leftOK := left[key]
	rightValue, rightOK := right[key]
	return leftOK == rightOK && reflect.DeepEqual(leftValue, rightValue)
}

func isClaudeManagedEnvKey(key string) bool {
	for _, managed := range claudeManagedEnvKeys {
		if key == managed {
			return true
		}
	}
	return false
}

// writeClaudeRestored 落盘合并结果;捕获时不存在且合并后为空才删除文件,
// 不吞掉用户在接管期间新建的内容。
func writeClaudeRestored(path string, merged map[string]any, existed bool) error {
	if !existed && len(merged) == 0 {
		if err := removeFileNoFollow(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("删除 %s 失败: %w", path, err)
		}
		return nil
	}
	encoded, err := encodeJSONFile(merged)
	if err != nil {
		return err
	}
	return atomicWrite(path, encoded)
}

// logClaudeRestoreConflicts 记下恢复时保留的冲突键(只记键名,不记值,值可能是密钥)。
func logClaudeRestoreConflicts(conflicts []string) {
	if len(conflicts) == 0 {
		return
	}
	logger.Infof("恢复 Claude Code 配置时保留了接管期间被改动的受管键 keys=%s", strings.Join(conflicts, ","))
}
