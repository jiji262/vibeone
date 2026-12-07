package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/collector/legacy"
)

var ErrUnavailable = errors.New("usage agent is unavailable")

type UnavailableError struct {
	Cause error
}

func (err *UnavailableError) Error() string {
	if err == nil || err.Cause == nil {
		return ErrUnavailable.Error()
	}
	return fmt.Sprintf("%s: %v", ErrUnavailable, err.Cause)
}

func (err *UnavailableError) Unwrap() error { return ErrUnavailable }

func disconnectedHealth(now time.Time) usage.Health {
	return usage.Health{
		ID: "local",
		Agent: usage.AgentHealth{
			ID:           "vibeone-usage-agent",
			Running:      false,
			IPCConnected: false,
			Recoverable:  true,
			Action:       "reconnect",
			LastError:    ErrUnavailable.Error(),
		},
		GeneratedAt: now.UTC(),
	}
}

type updatedEventPayload struct {
	Sessions     int    `json:"sessions"`
	Requests     int    `json:"requests"`
	Attempts     int    `json:"attempts"`
	Events       int    `json:"events"`
	Artifacts    int    `json:"artifacts"`
	Observations int    `json:"observations"`
	LegacyDaily  int    `json:"legacyDaily"`
	Reason       string `json:"reason"`
}

type scanEventPayload struct {
	SourceID   string              `json:"sourceId"`
	Status     usage.CollectStatus `json:"status"`
	Discovered int                 `json:"discovered"`
	// CompletedCandidates 与 Discovered 同单位(候选文件),专供进度显示。
	CompletedCandidates int    `json:"completedCandidates"`
	PreparedCandidates  int    `json:"preparedCandidates,omitempty"`
	Imported            int    `json:"imported"`
	Deduplicated        int    `json:"deduplicated"`
	Skipped             int    `json:"skipped"`
	PendingWork         bool   `json:"pendingWork,omitempty"`
	Phase               string `json:"phase,omitempty"`
}

type indexEventPayload struct {
	Documents int `json:"documents"`
}
type exportEventPayload struct {
	ArtifactID string `json:"artifactId"`
}
type deleteEventPayload struct {
	SessionsDeleted int64     `json:"sessionsDeleted"`
	RequestsDeleted int64     `json:"requestsDeleted"`
	DeletedAt       time.Time `json:"deletedAt"`
}
type invalidationPayload struct {
	Reason          string `json:"reason"`
	Documents       int    `json:"documents,omitempty"`
	SessionsDeleted int64  `json:"sessionsDeleted,omitempty"`
	RequestsDeleted int64  `json:"requestsDeleted,omitempty"`
}

func sanitizePersistedEvent(item PersistedEvent) (UsageEvent, error) {
	var payload any
	var fields []string
	name := item.Name
	switch item.Name {
	case EventUsageUpdated:
		payload = &updatedEventPayload{}
		fields = []string{"sessions", "requests", "attempts", "events", "artifacts", "observations", "legacyDaily", "reason"}
	case EventScanProgress:
		payload = &scanEventPayload{}
		fields = []string{"sourceId", "status", "discovered", "completedCandidates",
			"preparedCandidates", "imported", "deduplicated", "skipped", "pendingWork", "phase"}
	case eventIndexUpdated, eventIndexRebuilt:
		payload = &indexEventPayload{}
		fields = []string{"documents"}
	case eventExported:
		payload = &exportEventPayload{}
		fields = []string{"artifactId"}
	case eventDeleted:
		payload = &deleteEventPayload{}
		fields = []string{"sessionsDeleted", "requestsDeleted", "deletedAt"}
	default:
		return UsageEvent{}, fmt.Errorf("unsupported usage event %q", item.Name)
	}
	if err := decodeStrictObject(item.Payload, payload, fields); err != nil {
		return UsageEvent{}, fmt.Errorf("invalid usage event payload")
	}
	canonical, err := publicEventPayload(item.Name, payload)
	if err != nil {
		return UsageEvent{}, err
	}
	if item.Name != EventScanProgress {
		name = EventUsageUpdated
	}
	return UsageEvent{Name: name, Payload: canonical, CreatedAt: item.CreatedAt.UTC()}, nil
}

func decodeStrictObject(data []byte, destination any, allowed []string) error {
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return fmt.Errorf("event payload must be an object")
	}
	allowedSet := make(map[string]struct{}, len(allowed))
	for _, field := range allowed {
		allowedSet[field] = struct{}{}
	}
	for field := range fields {
		if _, found := allowedSet[field]; !found {
			return fmt.Errorf("unknown event payload field")
		}
	}
	return decodeStrict(data, destination)
}

func publicEventPayload(name string, payload any) (json.RawMessage, error) {
	var output any = payload
	switch value := payload.(type) {
	case *indexEventPayload:
		if value.Documents < 0 {
			return nil, fmt.Errorf("invalid usage event count")
		}
		output = invalidationPayload{Reason: name, Documents: value.Documents}
	case *exportEventPayload:
		if value.ArtifactID == "" {
			return nil, fmt.Errorf("invalid usage export event")
		}
		output = invalidationPayload{Reason: name}
	case *deleteEventPayload:
		if value.SessionsDeleted < 0 || value.RequestsDeleted < 0 {
			return nil, fmt.Errorf("invalid usage delete event")
		}
		output = invalidationPayload{Reason: name, SessionsDeleted: value.SessionsDeleted, RequestsDeleted: value.RequestsDeleted}
	case *updatedEventPayload:
		if eventCountsNegative([]int{value.Sessions, value.Requests, value.Attempts, value.Events, value.Artifacts, value.Observations, value.LegacyDaily}) {
			return nil, fmt.Errorf("invalid usage event count")
		}
	case *scanEventPayload:
		if !validEventSource(value.SourceID) || !validCollectStatus(value.Status) ||
			!validScanProgressPhase(value.Phase) ||
			eventCountsNegative([]int{value.Discovered, value.CompletedCandidates, value.PreparedCandidates,
				value.Imported, value.Deduplicated, value.Skipped}) {
			return nil, fmt.Errorf("invalid usage scan event")
		}
	}
	encoded, err := json.Marshal(output)
	return json.RawMessage(encoded), err
}

func validScanProgressPhase(phase string) bool {
	return phase == "" || phase == "preparing"
}

func eventCountsNegative(values []int) bool {
	for _, value := range values {
		if value < 0 {
			return true
		}
	}
	return false
}

func validEventSource(source string) bool {
	// legacy.SourceID 是 legacy collector 的 source id，事件校验必须认它，
	// 否则该采集器的事件全被判非法。引常量而非抄字面量：抄的那份改不动，
	// 常量一旦改名，被判非法的会是全部 legacy 事件，且悄无声息。
	return source == usage.SourceClaude || source == usage.SourceCodex || source == usage.SourceRelay || source == legacy.SourceID
}

func validCollectStatus(status usage.CollectStatus) bool {
	return status == usage.CollectStatusComplete || status == usage.CollectStatusPartial || status == usage.CollectStatusSkipped || status == usage.CollectStatusFailed
}

func decodeStrict(data []byte, destination any) error {
	if err := rejectDuplicateJSONKeys(data); err != nil {
		return err
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("trailing JSON")
	}
	return nil
}

func rejectDuplicateJSONKeys(data []byte) error {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	if err := scanJSONValue(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("trailing JSON")
	}
	return nil
}

func scanJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if delimiter == '[' {
		return scanJSONArray(decoder)
	}
	if delimiter != '{' {
		return fmt.Errorf("unexpected JSON delimiter")
	}
	return scanJSONObject(decoder)
}

func scanJSONArray(decoder *json.Decoder) error {
	for decoder.More() {
		if err := scanJSONValue(decoder); err != nil {
			return err
		}
	}
	_, err := decoder.Token()
	return err
}

func scanJSONObject(decoder *json.Decoder) error {
	seen := make(map[string]struct{})
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := keyToken.(string)
		if !ok {
			return fmt.Errorf("invalid JSON key")
		}
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate JSON key %q", key)
		}
		seen[key] = struct{}{}
		if err := scanJSONValue(decoder); err != nil {
			return err
		}
	}
	_, err := decoder.Token()
	return err
}

func writeRequestError(writer http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeRPCError(writer, http.StatusRequestEntityTooLarge, "request_too_large")
		return
	}
	writeRPCError(writer, http.StatusBadRequest, "invalid_request")
}

func writeRPCError(writer http.ResponseWriter, status int, code string) {
	writeJSON(writer, status, map[string]any{"error": map[string]string{"code": code}})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "no-store")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}
