package claude

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"cursor/internal/usage"
)

type tokenAccumulator struct {
	input          int64
	inputKnown     bool
	cacheRead      int64
	cacheReadKnown bool
	cacheGeneric   int64
	genericKnown   bool
	cache5m        int64
	cache5mKnown   bool
	cache1h        int64
	cache1hKnown   bool
	cacheUnknown   int64
	unknownKnown   bool
	output         int64
	outputKnown    bool
}

func normalizeUsage(raw json.RawMessage) (usage.TokenUsage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return usage.TokenUsage{}, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return usage.TokenUsage{}, fmt.Errorf("decode usage: %w", err)
	}
	if wipedUsage(fields) {
		return usage.TokenUsage{}, nil
	}
	input, inputKnown, err := countField(fields, "input_tokens")
	if err != nil {
		return usage.TokenUsage{}, err
	}
	read, readKnown, err := countField(fields, "cache_read_input_tokens")
	if err != nil {
		return usage.TokenUsage{}, err
	}
	output, outputKnown, err := countField(fields, "output_tokens")
	if err != nil {
		return usage.TokenUsage{}, err
	}
	result := usage.TokenUsage{
		InputNonCached: optionalCount(input, inputKnown), InputCacheRead: optionalCount(read, readKnown),
		OutputNonReasoning: optionalCount(output, outputKnown),
	}
	if err := applyCacheCreation(&result, fields); err != nil {
		return usage.TokenUsage{}, err
	}
	return result, nil
}

// wipedUsage 判断用量是不是清零过的。Claude Code 压缩历史时把留下的消息复制进新日志,主计数全部清零,
// 有时漏掉缓存写入的细分没清。真的调用至少有一项主计数大于 0;照抄副本会拿 0 盖掉已经记下的真实数字。
func wipedUsage(fields map[string]json.RawMessage) bool {
	for _, key := range []string{
		"input_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "output_tokens",
	} {
		if value, _, err := countField(fields, key); err != nil || value != 0 {
			return false
		}
	}
	return true
}

func applyCacheCreation(result *usage.TokenUsage, fields map[string]json.RawMessage) error {
	direct, directKnown, err := countField(fields, "cache_creation_input_tokens")
	if err != nil {
		return err
	}
	var breakdown map[string]json.RawMessage
	breakdownKnown := json.Unmarshal(fields["cache_creation"], &breakdown) == nil && breakdown != nil
	if !breakdownKnown {
		result.InputCacheWrite = optionalCount(direct, directKnown)
		return nil
	}
	five, fiveKnown, err := countField(breakdown, "ephemeral_5m_input_tokens")
	if err != nil {
		return err
	}
	oneHour, oneHourKnown, err := countField(breakdown, "ephemeral_1h_input_tokens")
	if err != nil {
		return err
	}
	unknown, unknownKnown, err := countField(breakdown, "ephemeral_unknown_input_tokens")
	if err != nil {
		return err
	}
	if !fiveKnown && !oneHourKnown && !unknownKnown {
		result.InputCacheWrite = optionalCount(direct, directKnown)
		return nil
	}
	split, err := checkedSum(five, oneHour, unknown)
	if err != nil {
		return fmt.Errorf("cache creation breakdown: %w", err)
	}
	total := split
	if directKnown && direct > total {
		total = direct
	}
	unknown, err = checkedAdd(unknown, total-split)
	if err != nil {
		return err
	}
	result.InputCacheWrite5m = optionalCount(five, fiveKnown)
	result.InputCacheWrite1h = optionalCount(oneHour, oneHourKnown)
	result.InputCacheWriteUnknown = optionalCount(unknown, unknownKnown || total > split)
	return nil
}

func countField(fields map[string]json.RawMessage, key string) (int64, bool, error) {
	raw, exists := fields[key]
	if !exists || len(raw) == 0 || string(raw) == "null" {
		return 0, false, nil
	}
	text := strings.TrimSpace(string(raw))
	if len(text) >= 2 && text[0] == '"' && text[len(text)-1] == '"' {
		if err := json.Unmarshal(raw, &text); err != nil {
			return 0, false, fmt.Errorf("%s is not an integer", key)
		}
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value < 0 {
		return 0, false, fmt.Errorf("%s must be a non-negative int64", key)
	}
	return value, true, nil
}

func optionalCount(value int64, known bool) *int64 {
	if !known {
		return nil
	}
	return usage.Int64(value)
}

func usageScore(tokens usage.TokenUsage) (int64, error) {
	values := []*int64{
		tokens.InputNonCached, tokens.InputCacheRead, tokens.InputCacheWrite,
		tokens.InputCacheWrite5m, tokens.InputCacheWrite1h, tokens.InputCacheWriteUnknown,
		tokens.OutputNonReasoning, tokens.OutputReasoning,
	}
	var total int64
	for _, value := range values {
		if value == nil {
			continue
		}
		var err error
		total, err = checkedAdd(total, *value)
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

func (total tokenAccumulator) with(tokens usage.TokenUsage) (tokenAccumulator, error) {
	fields := []struct {
		value *int64
		total *int64
		known *bool
	}{
		{tokens.InputNonCached, &total.input, &total.inputKnown},
		{tokens.InputCacheRead, &total.cacheRead, &total.cacheReadKnown},
		{tokens.InputCacheWrite, &total.cacheGeneric, &total.genericKnown},
		{tokens.InputCacheWrite5m, &total.cache5m, &total.cache5mKnown},
		{tokens.InputCacheWrite1h, &total.cache1h, &total.cache1hKnown},
		{tokens.InputCacheWriteUnknown, &total.cacheUnknown, &total.unknownKnown},
		{tokens.OutputNonReasoning, &total.output, &total.outputKnown},
	}
	for _, field := range fields {
		if field.value == nil {
			continue
		}
		value, err := checkedAdd(*field.total, *field.value)
		if err != nil {
			return tokenAccumulator{}, err
		}
		*field.total, *field.known = value, true
	}
	return total, nil
}

func (total tokenAccumulator) usage() (usage.TokenUsage, error) {
	result := usage.TokenUsage{
		InputNonCached:     optionalCount(total.input, total.inputKnown),
		InputCacheRead:     optionalCount(total.cacheRead, total.cacheReadKnown),
		OutputNonReasoning: optionalCount(total.output, total.outputKnown),
	}
	hasTTL := total.cache5mKnown || total.cache1hKnown || total.unknownKnown
	if !hasTTL {
		result.InputCacheWrite = optionalCount(total.cacheGeneric, total.genericKnown)
		return result, nil
	}
	unknown, err := checkedAdd(total.cacheUnknown, total.cacheGeneric)
	if err != nil {
		return usage.TokenUsage{}, err
	}
	result.InputCacheWrite5m = optionalCount(total.cache5m, total.cache5mKnown)
	result.InputCacheWrite1h = optionalCount(total.cache1h, total.cache1hKnown)
	result.InputCacheWriteUnknown = optionalCount(unknown, total.unknownKnown || total.genericKnown)
	return result, nil
}

func checkedSum(values ...int64) (int64, error) {
	var total int64
	var err error
	for _, value := range values {
		total, err = checkedAdd(total, value)
		if err != nil {
			return 0, err
		}
	}
	return total, nil
}

func checkedAdd(left, right int64) (int64, error) {
	if left < 0 || right < 0 || right > int64(^uint64(0)>>1)-left {
		return 0, fmt.Errorf("token total exceeds int64")
	}
	return left + right, nil
}
