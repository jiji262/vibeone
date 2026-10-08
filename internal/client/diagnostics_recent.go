package client

import (
	"sort"
	"strings"

	"cursor/internal/reqdiag"
)

// RecentRequestQuery 是诊断抽屉「最近失败」的筛选条件;空值表示不限。
type RecentRequestQuery struct {
	// ClientID 是 claude-code、codex 或 cursor;空串表示三个工具合并。
	ClientID string `json:"clientId,omitempty"`
	// Status 是状态码分组:4xx、5xx、other(其余状态,含开流后中断的 200);空串表示不限。
	Status string `json:"status,omitempty"`
}

const (
	httpStatusClientErrorFloor = 400
	httpStatusServerErrorFloor = 500
	httpStatusServerErrorCeil  = 600
)

// diagnosticClients 是有摘要的三个工具,决定合并与诊断信息里的输出顺序。
var diagnosticClients = []string{reqdiag.ClientClaudeCode, reqdiag.ClientCodex, reqdiag.ClientCursor}

var recentStatusMatchers = map[string]func(int) bool{
	"": func(int) bool { return true },
	"4xx": func(status int) bool {
		return status >= httpStatusClientErrorFloor && status < httpStatusServerErrorFloor
	},
	"5xx": func(status int) bool {
		return status >= httpStatusServerErrorFloor && status < httpStatusServerErrorCeil
	},
	"other": func(status int) bool {
		return status < httpStatusClientErrorFloor || status >= httpStatusServerErrorCeil
	},
}

// ListRecentRequestSummaries 按工具与状态码分组筛选最近失败(新到旧,已脱敏)。
// 筛选在整个环形缓冲上做,不是只筛界面当前显示的几条;只读内存,重启即清空。
func (s *ProxyService) ListRecentRequestSummaries(query RecentRequestQuery) []reqdiag.Summary {
	return filterRecentSummaries(reqdiag.Default(), query)
}

// filterRecentSummaries 取值不在闭集里时返回空切片,不退化成「不筛选」。
func filterRecentSummaries(recorder *reqdiag.Recorder, query RecentRequestQuery) []reqdiag.Summary {
	clients := diagnosticClients
	if clientID := strings.TrimSpace(query.ClientID); clientID != "" {
		if !knownDiagClients[clientID] {
			return []reqdiag.Summary{}
		}
		clients = []string{clientID}
	}
	match, ok := recentStatusMatchers[strings.TrimSpace(query.Status)]
	if !ok {
		return []reqdiag.Summary{}
	}
	items := []reqdiag.Summary{}
	for _, client := range clients {
		for _, item := range recorder.Recent(client) {
			if match(item.Status) {
				items = append(items, item)
			}
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].At.After(items[j].At) })
	return items
}
