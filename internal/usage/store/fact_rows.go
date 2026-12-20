package store

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"cursor/internal/usage"
)

// factRow 是一条事实在底表里的取值:dim 是维度表各列(顺序同 dimTable.columns),span 是时刻、时长
// 与八个用量分量(顺序同 callSpanColumns),rest 是其余列。归并结果与库里一致时据此跳过写入。
type factRow struct{ dim, span, rest []any }

func (row factRow) equal(other factRow) bool {
	return slices.Equal(row.dim, other.dim) && slices.Equal(row.span, other.span) && slices.Equal(row.rest, other.rest)
}

func factSpan(started, ended time.Time, tokens usage.TokenUsage) []any {
	from := timestamp(started)
	return append([]any{from, timestamp(ended) - from}, tokenArgs(tokens)...)
}

func sessionFactRow(item usage.Session) (factRow, error) {
	models, err := json.Marshal(item.Models)
	if err != nil {
		return factRow{}, fmt.Errorf("encode session models %s: %w", item.ID, err)
	}
	dim := append([]any{item.SourceID}, deviceTerminalArgs(item.Device, item.Terminal)...)
	return factRow{
		dim:  append(dim, item.PrimaryModel, string(models), item.Status, string(item.CaptureLevel)),
		span: append([]any{timestamp(item.StartedAt), timestamp(item.EndedAt)}, tokenArgs(item.TokenUsage)...),
		rest: []any{item.Project, item.WorkingDir, item.NativeID, nullableID(item.ParentID),
			item.MessageCount, item.UserMessageCount, item.ActiveSeconds},
	}, nil
}

func requestFactRow(item usage.LogicalRequest) factRow {
	dim := append([]any{item.SourceID, item.Provider, item.Model}, deviceTerminalArgs(item.Device, item.Terminal)...)
	return factRow{
		dim:  append(dim, item.Status, string(item.CaptureLevel)),
		span: factSpan(item.StartedAt, item.EndedAt, item.TokenUsage),
		rest: []any{nullableID(item.SessionID), nullableText(item.NativeID)},
	}
}

func attemptFactRow(item usage.NetworkAttempt) factRow {
	dim := []any{item.SourceID, item.Provider, item.Model, item.BillingSurface, item.Region, item.Tier}
	dim = append(dim, deviceTerminalArgs(item.Device, item.Terminal)...)
	dim = append(dim, item.AttemptNumber, item.ToolCalls, item.Status, item.HTTPStatus, item.Error,
		string(item.CaptureLevel), boolInt(item.CostCovered), item.CostFormula, item.CostUnknownReason,
		item.PricingSnapshotID, item.CostSource)
	return factRow{
		dim:  dim,
		span: factSpan(item.StartedAt, item.EndedAt, item.TokenUsage),
		rest: []any{nullableInt(item.CostMicroUSD)},
	}
}

func nullableID(id string) any {
	if id == "" {
		return nil
	}
	return idArg(id)
}
