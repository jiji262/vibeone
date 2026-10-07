package clients

import (
	"bytes"
	"strings"
)

// codexProviderID 是接管写入的 provider id。保持 custom 不改名:Codex 按 model_provider 给会话分桶,
// 改名会让历史会话落到另一个桶里。
const codexProviderID = "custom"

// codexProvidersKey 是 Codex 存放各 provider 表的顶层键。
const codexProvidersKey = "model_providers"

// Codex 根部受管键:接管期间写成我方值。顺序即模板顺序,缺失时按此顺序补写。
const (
	codexModelProviderKey   = "model_provider"
	codexModelKey           = "model"
	codexReasoningEffortKey = "model_reasoning_effort"
	codexDisableStorageKey  = "disable_response_storage"
)

var codexManagedRootKeys = []string{codexModelProviderKey, codexModelKey, codexReasoningEffortKey, codexDisableStorageKey}

// ourProviderTable 返回 [model_providers.custom],且它是我方模板写的(name = "VibeOne")。
func (doc codexDoc) ourProviderTable() (codexSection, bool) {
	section, ok := doc.table(codexProvidersKey, codexProviderID)
	return section, ok && isOurProviderSection(section)
}

// ownsRootKey 判定根部受管键的当前取值是否我方写入:
//   - model:vibeone- 别名;
//   - model_reasoning_effort:与 model 成对写入,model 是我方值时才算(Codex 的 /model 也是成对持久化);
//   - model_provider:custom,且没有用户自己的 [model_providers.custom](没有这张表或它是我方表);
//   - disable_response_storage:true,且 [model_providers.custom] 是我方表。
func (doc codexDoc) ownsRootKey(key string) bool {
	field, ok := doc.rootField(key)
	if !ok {
		return false
	}
	_, ourTable := doc.ourProviderTable()
	_, anyTable := doc.table(codexProvidersKey, codexProviderID)
	switch key {
	case codexModelKey:
		value, isString := tomlStringValue(field.Value)
		return isString && isOurAliasValue(value)
	case codexReasoningEffortKey:
		return doc.ownsRootKey(codexModelKey)
	case codexModelProviderKey:
		value, _ := tomlStringValue(field.Value)
		return value == codexProviderID && (ourTable || !anyTable)
	case codexDisableStorageKey:
		return ourTable && string(field.Value) == "true"
	default:
		return false
	}
}

// routesToRelay 判定 config.toml 是否经我方表把请求送往回环中继:
// model_provider = custom,且 [model_providers.custom] 是我方表、base_url 是回环 /codex/v1。
func (doc codexDoc) routesToRelay() bool {
	section, ok := doc.ourProviderTable()
	if !ok || !doc.ownsRootKey(codexModelProviderKey) {
		return false
	}
	baseURL, _ := section.stringField("base_url")
	return isOurCodexBaseURL(baseURL)
}

// isOurCodexBaseURL 判定是否回环且以 /codex/v1 结尾的地址。
func isOurCodexBaseURL(value string) bool {
	trimmed := strings.ToLower(strings.TrimRight(strings.TrimSpace(value), "/"))
	return isLocalhost(trimmed) && strings.HasSuffix(trimmed, codexRelayPathSuffix)
}

// codexConfigRoutesToRelay 是「已接管」的配置侧标记;无法严格解析时为假。
func codexConfigRoutesToRelay(data []byte) bool {
	doc, err := parseCodexDoc(data)
	return err == nil && doc.routesToRelay()
}

// stripOwnedCodexConfig 从带接管证据的 config.toml 里只剥掉我方写入的根键与 [model_providers.custom],
// 其余原样保留。无法严格解析时清空;剥完只剩空白时也清空——空 config 即 Codex 官方默认。
func stripOwnedCodexConfig(data []byte) []byte {
	doc, err := parseCodexDoc(data)
	if err != nil {
		return []byte{}
	}
	var edits []byteEdit
	for _, key := range codexManagedRootKeys {
		if doc.ownsRootKey(key) {
			field, _ := doc.rootField(key)
			edits = append(edits, byteEdit{start: field.Start, end: field.End})
		}
	}
	if section, ok := doc.ourProviderTable(); ok {
		edits = append(edits, sectionRemoval(data, section))
	}
	result := applyByteEdits(data, edits)
	if len(bytes.TrimSpace(result)) == 0 {
		return []byte{}
	}
	return result
}
