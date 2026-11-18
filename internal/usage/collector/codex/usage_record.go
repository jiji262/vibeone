package codex

import (
	"bytes"
	"encoding/json"
	"strconv"
)

var codexTokenCountFields = []string{
	"input_tokens",
	"cached_input_tokens",
	"cache_read_input_tokens",
	"cache_write_input_tokens",
	"output_tokens",
	"reasoning_output_tokens",
	"total_tokens",
}

type normalizedTokenRecordInfo struct {
	Last  map[string]int64 `json:"last_token_usage"`
	Total map[string]int64 `json:"total_token_usage"`
}

type normalizedTokenRecordPayload struct {
	Type        string                    `json:"type"`
	UsageRecord bool                      `json:"usage_record"`
	Info        normalizedTokenRecordInfo `json:"info"`
}

// normalizeRolloutRecord 将新版 Codex 持久化账本行 (type="token_usage_record")
// 归一化成采集器内部统一的 token_count 事件结构，同时标记 usage_record=true，
// 以便后续把紧随其后的 UI event_msg/token_count 镜像去重，并只保留安全数值字段。
// 字段缺失或为负数/非整数的损坏记录保持原样返回，避免误吞后续真实 token_count。
func normalizeRolloutRecord(record rolloutRecord) rolloutRecord {
	if record.Type != "token_usage_record" || len(record.Payload) == 0 {
		return record
	}
	decoder := json.NewDecoder(bytes.NewReader(record.Payload))
	decoder.UseNumber()
	var payload map[string]any
	if err := decoder.Decode(&payload); err != nil {
		return record
	}
	usageMap, ok := payload["usage"].(map[string]any)
	if !ok {
		return record
	}
	totalMap, ok := payload["thread_token_usage"].(map[string]any)
	if !ok {
		return record
	}
	lastClean, ok := sanitizeTokenUsageObject(usageMap)
	if !ok {
		return record
	}
	totalClean, ok := sanitizeTokenUsageObject(totalMap)
	if !ok {
		return record
	}
	if _, hasInput := lastClean["input_tokens"]; !hasInput {
		return record
	}
	if _, hasOutput := lastClean["output_tokens"]; !hasOutput {
		return record
	}
	if totalClean["total_tokens"] <= 0 {
		return record
	}
	encoded, err := json.Marshal(normalizedTokenRecordPayload{
		Type:        "token_count",
		UsageRecord: true,
		Info: normalizedTokenRecordInfo{
			Last:  lastClean,
			Total: totalClean,
		},
	})
	if err != nil {
		return record
	}
	return rolloutRecord{
		Timestamp: record.Timestamp,
		Type:      "event_msg",
		Payload:   encoded,
	}
}

func sanitizeTokenUsageObject(source map[string]any) (map[string]int64, bool) {
	cleaned := make(map[string]int64, len(codexTokenCountFields))
	for _, key := range codexTokenCountFields {
		raw, exists := source[key]
		if !exists || raw == nil {
			continue
		}
		num, ok := raw.(json.Number)
		if !ok {
			return nil, false
		}
		parsed, err := strconv.ParseInt(string(num), 10, 64)
		if err != nil || parsed < 0 {
			return nil, false
		}
		cleaned[key] = parsed
	}
	return cleaned, true
}
