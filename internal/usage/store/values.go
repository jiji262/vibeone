package store

import (
	"time"

	"cursor/internal/usage"
)

const (
	placeholders26 = "?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?"
	placeholders31 = "?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?"
	placeholders38 = "?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?"
)

func timestamp(value time.Time) int64 {
	return value.UTC().UnixMicro()
}

func nullableTimestamp(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return timestamp(value)
}

func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableInt(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func deviceTerminalArgs(device usage.DeviceIdentity, terminal usage.TerminalIdentity) []any {
	return []any{
		device.ID, device.Name, device.OS,
		terminal.ID, terminal.DeviceID, terminal.Name, terminal.Kind,
	}
}

func tokenArgs(tokens usage.TokenUsage) []any {
	return []any{
		nullableInt(tokens.InputNonCached), nullableInt(tokens.InputCacheRead),
		nullableInt(tokens.InputCacheWrite), nullableInt(tokens.InputCacheWrite5m),
		nullableInt(tokens.InputCacheWrite1h), nullableInt(tokens.InputCacheWriteUnknown),
		nullableInt(tokens.OutputNonReasoning), nullableInt(tokens.OutputReasoning),
	}
}
