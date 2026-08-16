package claude

import (
	"encoding/json"
	"strings"
	"time"
)

type rawRecord struct {
	Type         string      `json:"type"`
	Timestamp    string      `json:"timestamp"`
	Cwd          string      `json:"cwd"`
	UUID         string      `json:"uuid"`
	RequestID    string      `json:"requestId"`
	DeviceID     string      `json:"deviceId"`
	DeviceName   string      `json:"deviceName"`
	Hostname     string      `json:"hostname"`
	Platform     string      `json:"platform"`
	TerminalID   string      `json:"terminalId"`
	TerminalName string      `json:"terminalName"`
	TerminalType string      `json:"terminalType"`
	Device       rawIdentity `json:"device"`
	Terminal     rawIdentity `json:"terminal"`
	Message      rawMessage  `json:"message"`
}

type rawIdentity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	OS   string `json:"os"`
	Kind string `json:"kind"`
	Type string `json:"type"`
}

type rawMessage struct {
	ID    string          `json:"id"`
	Model string          `json:"model"`
	Usage json.RawMessage `json:"usage"`
}

// usageKey 是一次 API 调用的身份。Claude Code 把一次调用按 content block 拆成多行
// JSONL,每行 uuid 不同却携带同一份(或流式中途快照的)usage:按行计数会把同一次调用
// 的输入/缓存重复累加,真机 30 天实测虚高约 2 倍。以 message.id + requestId 为键
// (ccusage 等同类实现的事实标准),让 discovery winner 机制按 score 选出最终那条完整
// 记录;两者都缺失时回退行 uuid,退化为旧的按行语义而不是丢数据。
func (record rawRecord) usageKey() string {
	messageID := strings.TrimSpace(record.Message.ID)
	requestID := strings.TrimSpace(record.RequestID)
	if messageID == "" && requestID == "" {
		return strings.TrimSpace(record.UUID)
	}
	return "call:" + messageID + "\x00" + requestID
}

func decodeRecord(line []byte) (rawRecord, error) {
	var record rawRecord
	if err := json.Unmarshal(line, &record); err != nil {
		return rawRecord{}, err
	}
	return record, nil
}

func recordTime(record rawRecord) (time.Time, bool) {
	if record.Timestamp == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, record.Timestamp)
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}
