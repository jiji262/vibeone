package codex

import (
	"encoding/json"
	"path/filepath"
	"strings"

	"cursor/internal/usage"
)

// Codex 续写一个会话时另开一个文件:会话编号不变,文件名在编号后面多出「_分段编号」,计数从头编号,
// 内容接着前一个文件往下写。它不是前一个文件的副本,每个文件都要读。

// continuationSegment 取出续写文件的分段编号;会话的第一个文件没有分段编号,返回空。
func continuationSegment(path, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	_, segment, _ := strings.Cut(name, sessionID+"_")
	return segment
}

// logScope 给出一份日志记读取位置用的名字。同一份日志归档前后名字不变,续写文件各用各的。
func logScope(path, sessionID string) string {
	if segment := continuationSegment(path, sessionID); segment != "" {
		sessionID += "_" + segment
	}
	return usage.CanonicalSessionID(usage.SourceCodex, sessionID)
}

// replaysHistory 判断一条记录是不是别处已经记过的:分叉时带过来的父会话历史,或续写文件开头重复的数字。
// 续写文件开头会把前一个文件的最后一次计数再显示一遍,单看数字与真的调用分不开;但真的调用先有模型输出。
func replaysHistory(state *scanState, snapshot snapshot, record rolloutRecord) bool {
	boundary := snapshot.boundary
	if state.ParsedRecords < boundary.RecordIndex || state.RawTokenSeen < boundary.RawTokenCount {
		return true
	}
	if !snapshot.continued || state.Answered {
		return false
	}
	_, count := decodeTokenPayload(record.Payload)
	return count
}

// noteAnswer 记下模型在这份文件里已经有过输出。第一轮开始之前的输出是从前一个文件带过来的,不算。
func (state *scanState) noteAnswer(record rolloutRecord) {
	if state.Answered || state.TurnGroups == 0 || record.Type != "response_item" {
		return
	}
	var item struct{ Type, Role string }
	if json.Unmarshal(record.Payload, &item) == nil {
		state.Answered = item.Role == "assistant" || item.Type == "reasoning" || strings.HasSuffix(item.Type, "_call")
	}
}
