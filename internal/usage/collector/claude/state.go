package claude

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"cursor/internal/usage"
)

const checkpointStateVersion = 2

type checkpointState struct {
	Version        int             `json:"version"`
	ParserVersion  string          `json:"parserVersion"`
	SnapshotDigest string          `json:"snapshotDigest"`
	WinnerDigest   string          `json:"winnerDigest"`
	RawRootID      string          `json:"rawRootId,omitempty"`
	RawGeneration  uint64          `json:"rawGeneration,omitempty"`
	RawHashState   []byte          `json:"rawHashState,omitempty"`
	RawLineCount   int64           `json:"rawLineCount,omitempty"`
	FileID         string          `json:"fileId,omitempty"`
	HeadGuard      string          `json:"headGuard,omitempty"`
	Session        sessionProgress `json:"session"`
}

type sessionProgress struct {
	Project          string                 `json:"project"`
	WorkingDir       string                 `json:"workingDir"`
	Device           usage.DeviceIdentity   `json:"device"`
	Terminal         usage.TerminalIdentity `json:"terminal"`
	MessageCount     int64                  `json:"messageCount"`
	UserMessageCount int64                  `json:"userMessageCount"`
	StartedAt        time.Time              `json:"startedAt"`
	EndedAt          time.Time              `json:"endedAt"`
	ActiveSeconds    int64                  `json:"activeSeconds"`
	Waiting          bool                   `json:"waiting"`
	TurnStart        time.Time              `json:"turnStart"`
	TurnEnd          time.Time              `json:"turnEnd"`
	LastModel        string                 `json:"lastModel"`
	PrimaryModel     string                 `json:"primaryModel"`
	Models           []string               `json:"models"`
	TokenUsage       usage.TokenUsage       `json:"tokenUsage"`
	HadRequest       bool                   `json:"hadRequest"`
	LineCount        int64                  `json:"lineCount"`
}

func loadState(raw string) (checkpointState, bool) {
	if raw == "" {
		return checkpointState{}, false
	}
	var state checkpointState
	if json.Unmarshal([]byte(raw), &state) != nil || state.Version != checkpointStateVersion ||
		state.ParserVersion != parserVersion {
		return checkpointState{}, false
	}
	return state, true
}

func newCheckpointState() checkpointState {
	return checkpointState{Version: checkpointStateVersion, ParserVersion: parserVersion}
}

func encodeState(state checkpointState) string {
	content, err := json.Marshal(state)
	if err != nil {
		return ""
	}
	return string(content)
}

func (state *sessionProgress) observe(record rawRecord, at time.Time, fallback string) {
	state.observeLocation(record, fallback)
	state.observeIdentity(record)
	role, timing := timingRole(record.Type)
	if !timing {
		return
	}
	state.MessageCount++
	if state.StartedAt.IsZero() || at.Before(state.StartedAt) {
		state.StartedAt = at
	}
	if state.EndedAt.IsZero() || at.After(state.EndedAt) {
		state.EndedAt = at
	}
	state.observeActive(role, at)
}

func (state *sessionProgress) observeLocation(record rawRecord, fallback string) {
	if state.Project == "" {
		state.Project = fallback
	}
	if state.WorkingDir != "" || strings.TrimSpace(record.Cwd) == "" {
		return
	}
	state.WorkingDir = strings.TrimSpace(record.Cwd)
	state.Project = projectFromCwd(state.WorkingDir, fallback)
}

func (state *sessionProgress) observeIdentity(record rawRecord) {
	if state.Device.ID == "" {
		state.Device.ID = firstValue(record.Device.ID, record.DeviceID)
	}
	if state.Device.Name == "" {
		state.Device.Name = firstValue(record.Device.Name, record.DeviceName, record.Hostname)
	}
	if state.Device.OS == "" {
		state.Device.OS = firstValue(record.Device.OS, record.Platform)
	}
	if state.Terminal.ID == "" {
		state.Terminal.ID = firstValue(record.Terminal.ID, record.TerminalID)
	}
	if state.Terminal.Name == "" {
		state.Terminal.Name = firstValue(record.Terminal.Name, record.TerminalName)
	}
	if state.Terminal.Kind == "" {
		state.Terminal.Kind = firstValue(record.Terminal.Kind, record.Terminal.Type, record.TerminalType)
	}
	if state.Terminal.DeviceID == "" && state.Device.ID != "" {
		state.Terminal.DeviceID = state.Device.ID
	}
}

func (state *sessionProgress) observeActive(role string, at time.Time) {
	if role == "user" {
		state.finishTurn()
		state.Waiting = true
		state.UserMessageCount++
		return
	}
	if state.Waiting {
		state.TurnStart, state.TurnEnd, state.Waiting = at, at, false
		return
	}
	if !state.TurnStart.IsZero() {
		state.TurnEnd = at
	}
}

func (state *sessionProgress) finishTurn() {
	if !state.TurnStart.IsZero() && state.TurnEnd.After(state.TurnStart) {
		state.ActiveSeconds += int64(state.TurnEnd.Sub(state.TurnStart).Round(time.Second) / time.Second)
	}
	state.TurnStart, state.TurnEnd = time.Time{}, time.Time{}
}

func (state sessionProgress) activeSeconds() int64 {
	active := state.ActiveSeconds
	if !state.TurnStart.IsZero() && state.TurnEnd.After(state.TurnStart) {
		active += int64(state.TurnEnd.Sub(state.TurnStart).Round(time.Second) / time.Second)
	}
	return active
}

func (state *sessionProgress) addUsage(tokens usage.TokenUsage, model string, inferred bool) error {
	var total tokenAccumulator
	total, err := total.with(state.TokenUsage)
	if err != nil {
		return err
	}
	total, err = total.with(tokens)
	if err != nil {
		return err
	}
	combined, err := total.usage()
	if err != nil {
		return err
	}
	state.TokenUsage = combined
	state.PrimaryModel = model
	state.Models = appendUnique(state.Models, model)
	state.HadRequest = state.HadRequest || inferred
	return nil
}

func (state sessionProgress) captureLevel() usage.CaptureLevel {
	if state.HadRequest {
		return usage.CaptureLevelRequestInferred
	}
	return usage.CaptureLevelSessionOnly
}

func timingRole(recordType string) (string, bool) {
	switch recordType {
	case "user":
		return "user", true
	case "assistant", "tool_use", "tool_result":
		return "assistant", true
	default:
		return "", false
	}
}

func projectFromCwd(cwd, fallback string) string {
	clean := strings.TrimRight(strings.TrimSpace(strings.ReplaceAll(cwd, `\`, "/")), "/")
	if clean == "" {
		return fallback
	}
	parts := strings.Split(clean, "/")
	if parts[len(parts)-1] == "" {
		return fallback
	}
	return parts[len(parts)-1]
}

func appendUnique(values []string, value string) []string {
	if value == "" {
		return values
	}
	for _, current := range values {
		if current == value {
			return values
		}
	}
	values = append(values, value)
	sort.Strings(values)
	return values
}

func firstValue(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
