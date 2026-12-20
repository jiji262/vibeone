package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"cursor/internal/usage"
)

// mergeStored* 把传入的事实与库里已有的同一条归并,并一起返回库里的那条(没有则为 nil)。
func mergeStoredSession(ctx context.Context, tx *sql.Tx, incoming usage.Session) (usage.Session, *usage.Session, error) {
	existing, err := querySession(ctx, tx, incoming.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return incoming, nil, nil
	}
	if err != nil {
		return incoming, nil, err
	}
	oldLevel, newLevel := existing.CaptureLevel, incoming.CaptureLevel
	merge := evidenceMerge{oldLevel: oldLevel, newLevel: newLevel}
	incoming.SourceID = preserveIdentity(existing.SourceID, incoming.SourceID)
	incoming.NativeID = preserveIdentity(existing.NativeID, incoming.NativeID)
	incoming.ParentID = preserveIdentity(existing.ParentID, incoming.ParentID)
	incoming.Project = merge.text(existing.Project, incoming.Project)
	incoming.WorkingDir = merge.text(existing.WorkingDir, incoming.WorkingDir)
	incoming.Device = merge.device(existing.Device, incoming.Device)
	incoming.Terminal = merge.terminal(existing.Terminal, incoming.Terminal)
	incoming.MessageCount = maxInt64(existing.MessageCount, incoming.MessageCount)
	incoming.UserMessageCount = maxInt64(existing.UserMessageCount, incoming.UserMessageCount)
	incoming.ActiveSeconds = maxInt64(existing.ActiveSeconds, incoming.ActiveSeconds)
	incoming.PrimaryModel = merge.text(existing.PrimaryModel, incoming.PrimaryModel)
	incoming.Models = merge.models(existing.Models, incoming.Models)
	incoming.Status = merge.status(existing.Status, incoming.Status)
	incoming.TokenUsage = merge.tokens(existing.TokenUsage, incoming.TokenUsage, false)
	mergeFactRange(&incoming.StartedAt, &incoming.EndedAt, factRange{existing.StartedAt, existing.EndedAt})
	incoming.CaptureLevel = strongerCapture(oldLevel, newLevel)
	return incoming, &existing, nil
}

func mergeStoredRequest(
	ctx context.Context, tx *sql.Tx, incoming usage.LogicalRequest,
) (usage.LogicalRequest, *usage.LogicalRequest, error) {
	existing, err := queryRequest(ctx, tx, incoming.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return incoming, nil, nil
	}
	if err != nil {
		return incoming, nil, err
	}
	oldLevel, newLevel := existing.CaptureLevel, incoming.CaptureLevel
	merge := evidenceMerge{oldLevel: oldLevel, newLevel: newLevel}
	incoming.SessionID = preserveIdentity(existing.SessionID, incoming.SessionID)
	incoming.SourceID = preserveIdentity(existing.SourceID, incoming.SourceID)
	incoming.NativeID = preserveIdentity(existing.NativeID, incoming.NativeID)
	incoming.Provider = merge.text(existing.Provider, incoming.Provider)
	incoming.Model = merge.text(existing.Model, incoming.Model)
	incoming.Device = merge.device(existing.Device, incoming.Device)
	incoming.Terminal = merge.terminal(existing.Terminal, incoming.Terminal)
	incoming.Status = merge.status(existing.Status, incoming.Status)
	incoming.TokenUsage = merge.tokens(existing.TokenUsage, incoming.TokenUsage, false)
	mergeFactRange(&incoming.StartedAt, &incoming.EndedAt, factRange{existing.StartedAt, existing.EndedAt})
	incoming.CaptureLevel = strongerCapture(oldLevel, newLevel)
	return incoming, &existing, nil
}

func mergeStoredAttempt(
	ctx context.Context, tx *sql.Tx, incoming usage.NetworkAttempt,
) (usage.NetworkAttempt, *usage.NetworkAttempt, error) {
	existing, err := queryAttempt(ctx, tx, incoming.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return incoming, nil, nil
	}
	if err != nil {
		return incoming, nil, err
	}
	oldLevel, newLevel := existing.CaptureLevel, incoming.CaptureLevel
	merge := evidenceMerge{oldLevel: oldLevel, newLevel: newLevel}
	incoming.RequestID = preserveIdentity(existing.RequestID, incoming.RequestID)
	incoming.SourceID = preserveIdentity(existing.SourceID, incoming.SourceID)
	incoming.Provider = merge.frozenText(existing.Provider, incoming.Provider)
	incoming.Model = merge.frozenText(existing.Model, incoming.Model)
	incoming.BillingSurface = merge.frozenText(existing.BillingSurface, incoming.BillingSurface)
	incoming.Region = merge.frozenText(existing.Region, incoming.Region)
	incoming.Tier = merge.frozenText(existing.Tier, incoming.Tier)
	incoming.Device = merge.device(existing.Device, incoming.Device)
	incoming.Terminal = merge.terminal(existing.Terminal, incoming.Terminal)
	if existing.AttemptNumber != 0 {
		incoming.AttemptNumber = existing.AttemptNumber
	}
	incoming.ToolCalls = maxInt64(existing.ToolCalls, incoming.ToolCalls)
	incoming.Status = merge.status(existing.Status, incoming.Status)
	incoming.HTTPStatus = merge.httpStatus(existing.HTTPStatus, incoming.HTTPStatus)
	incoming.Error = merge.text(existing.Error, incoming.Error)
	incoming.TokenUsage = merge.tokens(existing.TokenUsage, incoming.TokenUsage, true)
	incoming.CostMicroUSD, incoming.CostCovered = existing.CostMicroUSD, existing.CostCovered
	incoming.CostFormula, incoming.CostUnknownReason = existing.CostFormula, existing.CostUnknownReason
	incoming.PricingSnapshotID, incoming.CostSource = existing.PricingSnapshotID, existing.CostSource
	mergeFactRange(&incoming.StartedAt, &incoming.EndedAt, factRange{existing.StartedAt, existing.EndedAt})
	incoming.CaptureLevel = strongerCapture(oldLevel, newLevel)
	return incoming, &existing, nil
}

type evidenceMerge struct{ oldLevel, newLevel usage.CaptureLevel }

func (merge evidenceMerge) text(existing, incoming string) string {
	if incoming == "" || (existing != "" && captureRank(merge.newLevel) < captureRank(merge.oldLevel)) {
		return existing
	}
	return incoming
}

func (merge evidenceMerge) frozenText(existing, incoming string) string {
	if existing == "" {
		return incoming
	}
	if merge.oldLevel == usage.CaptureLevelRequestInferred &&
		captureRank(merge.newLevel) > captureRank(merge.oldLevel) && incoming != "" {
		return incoming
	}
	return existing
}

func (merge evidenceMerge) status(existing, incoming string) string {
	if isProgressStatus(incoming) && existing != "" && !isProgressStatus(existing) {
		return existing
	}
	return merge.text(existing, incoming)
}

func isProgressStatus(value string) bool {
	switch strings.ToLower(value) {
	case "pending", "started", "running", "in_progress", "streaming":
		return true
	default:
		return false
	}
}

func (merge evidenceMerge) httpStatus(existing, incoming int) int {
	if incoming == 0 || (existing != 0 && captureRank(merge.newLevel) < captureRank(merge.oldLevel)) {
		return existing
	}
	return incoming
}

func (merge evidenceMerge) tokens(existing, incoming usage.TokenUsage, frozen bool) usage.TokenUsage {
	replace := !frozen || merge.oldLevel == usage.CaptureLevelRequestInferred &&
		captureRank(merge.newLevel) > captureRank(merge.oldLevel)
	mergeToken := func(old, next *int64) *int64 {
		if next == nil || old != nil && (!replace || captureRank(merge.newLevel) < captureRank(merge.oldLevel)) {
			return old
		}
		return next
	}
	result := usage.TokenUsage{
		InputNonCached:     mergeToken(existing.InputNonCached, incoming.InputNonCached),
		InputCacheRead:     mergeToken(existing.InputCacheRead, incoming.InputCacheRead),
		OutputNonReasoning: mergeToken(existing.OutputNonReasoning, incoming.OutputNonReasoning),
		OutputReasoning:    mergeToken(existing.OutputReasoning, incoming.OutputReasoning),
	}
	if hasCacheWrite(incoming) &&
		(replace && captureRank(merge.newLevel) >= captureRank(merge.oldLevel) || !hasCacheWrite(existing)) {
		result.InputCacheWrite, result.InputCacheWrite5m = incoming.InputCacheWrite, incoming.InputCacheWrite5m
		result.InputCacheWrite1h, result.InputCacheWriteUnknown = incoming.InputCacheWrite1h, incoming.InputCacheWriteUnknown
	} else {
		result.InputCacheWrite, result.InputCacheWrite5m = existing.InputCacheWrite, existing.InputCacheWrite5m
		result.InputCacheWrite1h, result.InputCacheWriteUnknown = existing.InputCacheWrite1h, existing.InputCacheWriteUnknown
	}
	return result
}

func hasCacheWrite(value usage.TokenUsage) bool {
	return value.InputCacheWrite != nil || value.InputCacheWrite5m != nil ||
		value.InputCacheWrite1h != nil || value.InputCacheWriteUnknown != nil
}

func (merge evidenceMerge) device(existing, incoming usage.DeviceIdentity) usage.DeviceIdentity {
	return usage.DeviceIdentity{ID: preserveIdentity(existing.ID, incoming.ID),
		Name: merge.text(existing.Name, incoming.Name),
		OS:   merge.text(existing.OS, incoming.OS)}
}

func (merge evidenceMerge) terminal(existing, incoming usage.TerminalIdentity) usage.TerminalIdentity {
	return usage.TerminalIdentity{ID: preserveIdentity(existing.ID, incoming.ID),
		DeviceID: preserveIdentity(existing.DeviceID, incoming.DeviceID),
		Name:     merge.text(existing.Name, incoming.Name),
		Kind:     merge.text(existing.Kind, incoming.Kind)}
}

func (merge evidenceMerge) models(existing, incoming []string) []string {
	if len(incoming) == 0 || len(existing) != 0 && captureRank(merge.newLevel) < captureRank(merge.oldLevel) {
		return existing
	}
	return incoming
}

func preserveIdentity(existing, incoming string) string {
	if existing != "" {
		return existing
	}
	return incoming
}

type factRange struct{ started, ended time.Time }

func mergeFactRange(started, ended *time.Time, existing factRange) {
	if started.IsZero() || !existing.started.IsZero() && existing.started.Before(*started) {
		*started = existing.started
	}
	if ended.IsZero() || existing.ended.After(*ended) {
		*ended = existing.ended
	}
}

func strongerCapture(existing, incoming usage.CaptureLevel) usage.CaptureLevel {
	if captureRank(existing) > captureRank(incoming) {
		return existing
	}
	return incoming
}

func captureRank(level usage.CaptureLevel) int {
	switch level {
	case usage.CaptureLevelSessionOnly:
		return 1
	case usage.CaptureLevelRequestInferred:
		return 2
	case usage.CaptureLevelRequestReported:
		return 3
	case usage.CaptureLevelTransportFull:
		return 4
	default:
		return 0
	}
}

func maxInt64(left, right int64) int64 {
	if left > right {
		return left
	}
	return right
}
