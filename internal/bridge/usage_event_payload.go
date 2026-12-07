package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/collector/legacy"
)

func bridgeEventPayload(event agent.UsageEvent) (any, bool, error) {
	switch event.Name {
	case agent.EventUsageUpdated:
		var payload UsageUpdatedPayload
		if err := decodeBridgeEvent(event.Payload, &payload); err != nil {
			return nil, false, err
		}
		if negativeUsagePayload(payload) {
			return nil, false, fmt.Errorf("usage updated event has negative counts")
		}
		payload.EventCursor = event.Cursor
		return payload, true, nil
	case agent.EventScanProgress:
		payload, err := bridgeScanEvent(event)
		return payload, err == nil, err
	case "usage:index-updated", "usage:index-rebuilt", "usage:exported", "usage:deleted":
		if err := validateInternalUsageEvent(event); err != nil {
			return nil, false, err
		}
		return nil, false, nil
	default:
		return nil, false, fmt.Errorf("usage event name is not allowlisted")
	}
}

func consumeUnrecognizedUsageEvent(name string) bool {
	return name != agent.EventUsageUpdated && name != agent.EventScanProgress
}

func validateInternalUsageEvent(event agent.UsageEvent) error {
	switch event.Name {
	case "usage:index-updated", "usage:index-rebuilt":
		return validateIndexUsageEvent(event.Payload)
	case "usage:exported":
		return validateExportUsageEvent(event.Payload)
	case "usage:deleted":
		return validateDeletedUsageEvent(event.Payload)
	}
	return nil
}

func validateIndexUsageEvent(data []byte) error {
	var payload struct {
		Documents int `json:"documents"`
	}
	if err := decodeBridgeEvent(data, &payload); err != nil || payload.Documents < 0 {
		return fmt.Errorf("usage internal event is invalid")
	}
	return nil
}

func validateExportUsageEvent(data []byte) error {
	var payload struct {
		ArtifactID string `json:"artifactId"`
	}
	if err := decodeBridgeEvent(data, &payload); err != nil || payload.ArtifactID == "" {
		return fmt.Errorf("usage internal event is invalid")
	}
	return nil
}

func validateDeletedUsageEvent(data []byte) error {
	var payload struct {
		SessionsDeleted int64     `json:"sessionsDeleted"`
		RequestsDeleted int64     `json:"requestsDeleted"`
		DeletedAt       time.Time `json:"deletedAt"`
	}
	if err := decodeBridgeEvent(data, &payload); err != nil ||
		payload.SessionsDeleted < 0 || payload.RequestsDeleted < 0 || payload.DeletedAt.IsZero() {
		return fmt.Errorf("usage internal event is invalid")
	}
	return nil
}

func bridgeScanEvent(event agent.UsageEvent) (UsageScanProgressPayload, error) {
	var wire struct {
		SourceID                                    string              `json:"sourceId"`
		Status                                      usage.CollectStatus `json:"status"`
		CompletedCandidates                         int                 `json:"completedCandidates"`
		PreparedCandidates                          int                 `json:"preparedCandidates"`
		Discovered, Imported, Deduplicated, Skipped int
		PendingWork                                 bool   `json:"pendingWork"`
		Phase                                       string `json:"phase"`
	}
	if err := decodeBridgeEvent(event.Payload, &wire); err != nil {
		return UsageScanProgressPayload{}, err
	}
	values := []int{wire.Discovered, wire.CompletedCandidates, wire.PreparedCandidates,
		wire.Imported, wire.Deduplicated, wire.Skipped}
	if !validBridgeEventSource(wire.SourceID) || !validBridgeCollectStatus(wire.Status) ||
		!validBridgeScanPhase(wire.Phase) || hasNegative(values) {
		return UsageScanProgressPayload{}, fmt.Errorf("usage scan event is invalid")
	}
	// Completed 必须与 Total(Discovered) 同单位。Imported/Deduplicated/Skipped
	// 是事实条数,拿它们求和会得到 16610/7110 这种越界进度。
	completed := wire.CompletedCandidates
	if completed > wire.Discovered {
		completed = wire.Discovered
	}
	prepared := wire.PreparedCandidates
	if prepared > wire.Discovered {
		prepared = wire.Discovered
	}
	phase := string(wire.Status)
	if wire.Phase != "" {
		phase = wire.Phase
	}
	return UsageScanProgressPayload{
		SourceID: wire.SourceID, Status: wire.Status, Phase: phase,
		Discovered: wire.Discovered, Imported: wire.Imported, Deduplicated: wire.Deduplicated,
		Skipped: wire.Skipped, Completed: completed, Prepared: prepared, Total: wire.Discovered,
		PendingWork: wire.PendingWork, EventCursor: event.Cursor,
	}, nil
}

func validBridgeScanPhase(value string) bool {
	return value == "" || value == "preparing"
}

func validBridgeEventSource(value string) bool {
	// legacy.SourceID 是 legacy collector 的 source id。这里引常量而不是抄字面量:
	// 抄的那份不会跟着改名,常量一改,legacy 采集器的事件会被整片静默判非法。
	return value == usage.SourceClaude || value == usage.SourceCodex ||
		value == usage.SourceRelay || value == legacy.SourceID
}

func validBridgeCollectStatus(value usage.CollectStatus) bool {
	return value == usage.CollectStatusComplete || value == usage.CollectStatusPartial ||
		value == usage.CollectStatusSkipped || value == usage.CollectStatusFailed
}

func addBridgeCounts(values ...int) (int, bool) {
	total, maximum := 0, int(^uint(0)>>1)
	for _, value := range values {
		if value < 0 || value > maximum-total {
			return 0, false
		}
		total += value
	}
	return total, true
}

func hasNegative(values []int) bool {
	for _, value := range values {
		if value < 0 {
			return true
		}
	}
	return false
}

func decodeBridgeEvent(data []byte, destination any) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("decode usage event payload: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("usage event payload has trailing JSON")
	}
	return nil
}
