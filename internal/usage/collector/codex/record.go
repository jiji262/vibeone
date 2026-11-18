package codex

import (
	"encoding/json"
	"time"

	"cursor/internal/usage"
)

func applyRecord(state *scanState, snapshot snapshot, rawRecord rolloutRecord) *usage.LogicalRequest {
	state.ParsedRecords++
	inReplay := (snapshot.boundary.RecordIndex > 0 && state.ParsedRecords < snapshot.boundary.RecordIndex) ||
		state.RawTokenSeen < snapshot.boundary.RawTokenCount
	if rawRecord.Type == "session_meta" || rawRecord.Type == "turn_context" || rawRecord.Type == "token_usage_record" {
		state.PendingUsageMirror = nil
	}
	record := normalizeRolloutRecord(rawRecord)
	at, validTime := parseTimestamp(record.Timestamp)
	switch record.Type {
	case "session_meta":
		canonical := !state.FirstMetaSeen
		state.FirstMetaSeen = true
		if canonical || (!inReplay && metaID(record.Payload) == state.NativeID) {
			state.noteRecord(at, validTime, true)
		}
	case "turn_context":
		if model := payloadModel(record.Payload); model != "" {
			state.CurrentModel = model
		}
		if !inReplay {
			state.TurnGroups++
			state.noteRecord(at, validTime, true)
		}
	case "event_msg":
		return state.applyEvent(snapshot.index.Header, record, inReplay, at, validTime)
	default:
		if !inReplay {
			state.noteRecord(at, validTime, false)
		}
	}
	return nil
}

func (state *scanState) applyEvent(header sessionHeader, record rolloutRecord, replay bool, at time.Time, validTime bool) *usage.LogicalRequest {
	payload, token := decodeTokenPayload(record.Payload)
	if !token {
		state.applyNonTokenEvent(record.Payload)
		if !replay {
			state.noteRecord(at, validTime, false)
		}
		return nil
	}
	state.RawTokenSeen++
	isUsageRecord := payload.UsageRecord
	isMirror := !isUsageRecord && state.PendingUsageMirror != nil && sameRequestUsage(state.PendingUsageMirror, payload.Info.Last)
	if isUsageRecord {
		state.PendingUsageMirror = copyCounts(payload.Info.Last)
	} else {
		state.PendingUsageMirror = nil
	}

	var seriesDuplicate bool
	if isUsageRecord {
		seriesDuplicate = samePositiveTotal(payload.Info.Total, state.PrevRecordTotal)
		if payload.Info.Total != nil {
			state.PrevRecordTotal = copyCounts(payload.Info.Total)
		}
	} else {
		seriesDuplicate = samePositiveTotal(payload.Info.Total, state.PrevUITotal)
		if payload.Info.Total != nil {
			state.PrevUITotal = copyCounts(payload.Info.Total)
		}
	}

	var counts *tokenCounts
	var deltaDuplicate bool
	if payload.Info.Last != nil {
		counts = copyCounts(payload.Info.Last)
	} else {
		counts, deltaDuplicate = selectCounts(payload.Info, state.PrevTotal)
	}
	if payload.Info.Total != nil {
		state.PrevTotal = copyCounts(payload.Info.Total)
	}

	duplicate := isMirror || seriesDuplicate || deltaDuplicate
	if duplicate {
		state.DuplicateCount++
	}
	if counts == nil || replay || duplicate || !validTime {
		return nil
	}
	normalized := normalizeCounts(counts)
	if !state.Totals.add(normalized) {
		state.SkippedTokenCount++
		state.noteRecord(at, true, false)
		return nil
	}
	state.UsageRecords++
	state.noteRecord(at, true, false)
	model := firstNonempty(payload.Info.Model, payload.Model, state.CurrentModel, "unknown")
	state.addModel(model)
	if state.TurnGroups == 0 {
		return nil
	}
	return inferredRequest(header, state, at, model, normalized)
}

func (state *scanState) applyNonTokenEvent(raw json.RawMessage) {
	var event struct {
		Type           string `json:"type"`
		ThreadSettings struct {
			Model string `json:"model"`
		} `json:"thread_settings"`
	}
	if json.Unmarshal(raw, &event) != nil {
		return
	}
	if event.Type == "task_started" || event.Type == "turn_started" {
		state.PendingUsageMirror = nil
	}
	if event.Type == "thread_settings_applied" && event.ThreadSettings.Model != "" {
		state.CurrentModel = event.ThreadSettings.Model
	}
}

func inferredRequest(header sessionHeader, state *scanState, at time.Time, model string, tokens tokenTotals) *usage.LogicalRequest {
	sessionID := usage.CanonicalSessionID(usage.SourceCodex, state.NativeID)
	nativeID, requestID := requestIdentity(state.NativeID, state.RawTokenSeen)
	return &usage.LogicalRequest{
		ID: requestID, SessionID: sessionID,
		SourceID: usage.SourceCodex, NativeID: nativeID, Provider: "openai", Model: model,
		Device: header.Device, Terminal: header.Terminal, Status: "completed",
		CaptureLevel: usage.CaptureLevelRequestInferred, StartedAt: at, EndedAt: at, TokenUsage: tokens.usage(),
	}
}

func requestIdentity(nativeID string, rawTokenSeen int) (string, string) {
	native := nativeID + ":token:" + stringInt(int64(rawTokenSeen))
	return native, stableID("request", usage.SourceCodex, native)
}

func (state *scanState) noteRecord(at time.Time, valid, user bool) {
	if !valid {
		return
	}
	millis := at.UnixMilli()
	if state.StartedAtMS == 0 || millis < state.StartedAtMS {
		state.StartedAtMS = millis
	}
	if millis > state.EndedAtMS {
		state.EndedAtMS = millis
	}
	state.MessageCount++
	if user {
		state.completeTurn()
		state.WaitingResponse = true
		state.UserMessages++
		return
	}
	if state.WaitingResponse {
		state.TurnStartMS, state.TurnEndMS = millis, millis
		state.WaitingResponse = false
	} else if state.TurnStartMS > 0 {
		state.TurnEndMS = millis
	}
}

func (state *scanState) completeTurn() {
	if state.TurnStartMS > 0 && state.TurnEndMS > state.TurnStartMS {
		state.CompletedActiveMS += state.TurnEndMS - state.TurnStartMS
	}
	state.TurnStartMS, state.TurnEndMS = 0, 0
}

func (state scanState) activeSeconds() int64 {
	total := state.CompletedActiveMS
	if state.TurnStartMS > 0 && state.TurnEndMS > state.TurnStartMS {
		total += state.TurnEndMS - state.TurnStartMS
	}
	return (total + 500) / 1000
}

func (state *scanState) addModel(model string) {
	for _, existing := range state.Models {
		if existing == model {
			return
		}
	}
	state.Models = append(state.Models, model)
}

func metaID(raw json.RawMessage) string {
	var meta struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(raw, &meta)
	return meta.ID
}

func payloadModel(raw json.RawMessage) string {
	var payload struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(raw, &payload)
	return payload.Model
}
