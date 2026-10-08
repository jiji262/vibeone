package relay

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"cursor/internal/reqdiag"
)

// relayWarningHeader 承载 VibeOne 对本次请求做过的降级说明;客户端会忽略未知响应头,
// 用户排障时可在抓包或日志里看到。
const relayWarningHeader = "X-VibeOne-Warning"

// unknownToolType 是缺 type 字段的工具在剔除清单里的占位名。
const unknownToolType = "unknown"

const (
	// maxDroppedToolObservations 限制进程内记录的工具组合数;type 可被客户端任意构造,
	// 上限防止刷日志与去重集合常驻增长(同入口观察与清单外路径)。
	maxDroppedToolObservations = 64
	// maxDroppedToolsLabelRunes 是日志与去重键里工具类型清单的最大字数,超出部分截掉。
	maxDroppedToolsLabelRunes = 256
)

// droppedToolObservations 让同一组被剔除的工具类型在进程内只记一次日志,避免 Codex 每轮都刷屏
// (挂在 Host 上,Stop/Start 不重置)。方法均 nil 安全。
type droppedToolObservations struct {
	once *onceSet[string]
	logf func(format string, args ...any)
}

func newDroppedToolObservations(logf func(format string, args ...any)) *droppedToolObservations {
	return &droppedToolObservations{once: newOnceSet[string](maxDroppedToolObservations), logf: logf}
}

// note 把剔除结果写进响应头,并按工具组合节流记日志;只记工具 type,不记参数和正文。
// type 来自客户端:日志里截断后用 %q 转义,伪造不了换行。
func (observations *droppedToolObservations) note(header http.Header, dropped []string) {
	if len(dropped) == 0 {
		return
	}
	joined := strings.Join(dropped, ",")
	header.Set(relayWarningHeader, "dropped-tools="+joined)
	if observations == nil {
		return
	}
	label := reqdiag.TruncateRunes(joined, maxDroppedToolsLabelRunes)
	first, capped := observations.once.record(label)
	if capped {
		observations.logf("relay: chat 渠道不支持的工具组合数已达上限 %d,之后的新组合不再记录", maxDroppedToolObservations)
	}
	if first {
		observations.logf("relay: chat 渠道不支持的工具已剔除 types=%q", label)
	}
}

// chatToolsFromResponsesTools 把 responses 扁平工具定义转成 chat 嵌套形态,并返回被剔除的工具 type。
// 非 function 工具(web_search 等内置工具)无 chat 等价物;Codex 每轮都会带上它们,
// 报错会让 chat-only 渠道每轮 400,所以剔除并交给调用方告知用户。结构错误仍然报错。
func chatToolsFromResponsesTools(tools []any) ([]any, []string, error) {
	converted := make([]any, 0, len(tools))
	var dropped []string
	for _, tool := range tools {
		entry, ok := tool.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("tools 数组元素必须是对象")
		}
		toolType, _ := entry["type"].(string)
		if toolType != "function" {
			dropped = append(dropped, droppedToolType(toolType))
			continue
		}
		function := map[string]any{}
		for _, key := range []string{"name", "description", "parameters", "strict"} {
			if value, ok := entry[key]; ok {
				function[key] = value
			}
		}
		if function["name"] == nil {
			return nil, nil, fmt.Errorf("function 工具缺少 name")
		}
		converted = append(converted, map[string]any{"type": "function", "function": function})
	}
	return converted, dropped, nil
}

// droppedToolType 给剔除清单取名;缺 type 的工具也要让用户看到「有东西被剔除了」。
func droppedToolType(toolType string) string {
	if toolType == "" {
		return unknownToolType
	}
	return toolType
}

// pruneDroppedToolFields 收拾剔除工具后的残留字段;本次没有剔除任何工具时什么都不动,
// 输出与引入剔除之前逐字节一致。tools 被剔空时连同 tool_choice 与 parallel_tool_calls 一起删除:
// 部分 chat 厂商对「有 tool_choice 无 tools」或空 tools 数组回 400。
// 非 function 形态的对象 tool_choice(如 allowed_tools)是 responses 形态,与 chat 形态不一致,
// 且可能指向被剔除的工具,所以剔除过工具时同样删除。
func pruneDroppedToolFields(output map[string]any, dropped []string) {
	if len(dropped) == 0 {
		return
	}
	if tools, _ := output["tools"].([]any); len(tools) == 0 {
		for _, key := range []string{"tools", "tool_choice", "parallel_tool_calls"} {
			delete(output, key)
		}
		return
	}
	if choice, ok := output["tool_choice"].(map[string]any); ok && choice["type"] != "function" {
		delete(output, "tool_choice")
	}
}

// uniqueSortedToolTypes 排序去重,让同一组工具无论出现顺序都得到同一份清单。
func uniqueSortedToolTypes(types []string) []string {
	slices.Sort(types)
	return slices.Compact(types)
}
