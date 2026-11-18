package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"runtime"
	"strings"
	"time"

	"cursor/internal/usage"
)

const ownTaskStartWindow = 5 * time.Second

var errCorruptRecord = errors.New("corrupt codex rollout record")

type sessionHeader struct {
	SessionID      string
	ForkedFromID   string
	ParentThreadID string
	Project        string
	WorkingDir     string
	StartedAt      time.Time
	IsSubagent     bool
	Device         usage.DeviceIdentity
	Terminal       usage.TerminalIdentity
}

type taskBoundary struct {
	RecordIndex  int
	RawTokenSeen int
	StartedAtMS  int64
}

type fileIndex struct {
	Path              string
	ContentSHA256     string
	SnapshotSHA256    string
	HeadSHA256        string
	TailSHA256        string
	FileStamp         string
	Header            sessionHeader
	SessionMetaCount  int
	ParsedRecords     int
	RawTokenCount     int
	CompleteBytes     int64
	Partial           bool
	Corrupt           bool
	TokenTimes        []int64
	TokenFingerprints []string
	PendingTokenTimes []int
	TaskBoundaries    []taskBoundary
	FirstTask         *taskBoundary
	OwnTask           *taskBoundary
}

type rolloutRecord struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type identityPayload struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	OS   string `json:"os"`
	Kind string `json:"kind"`
}

type metaPayload struct {
	ID             string          `json:"id"`
	Timestamp      string          `json:"timestamp"`
	CWD            string          `json:"cwd"`
	ForkedFromID   string          `json:"forked_from_id"`
	ParentThreadID string          `json:"parent_thread_id"`
	ThreadSource   string          `json:"thread_source"`
	Originator     string          `json:"originator"`
	Source         json.RawMessage `json:"source"`
	Host           identityPayload `json:"host"`
	Device         identityPayload `json:"device"`
	Terminal       identityPayload `json:"terminal"`
	Git            struct {
		RepositoryURL string `json:"repository_url"`
	} `json:"git"`
}

func indexSessionFile(path string, size int64) (fileIndex, error) {
	index := fileIndex{Path: path}
	digest := sha256.New()
	logicalTimestamp := int64(math.MinInt64)
	complete, partial, err := walkSnapshot(path, 0, size, func(line []byte, _ int64) error {
		var record rolloutRecord
		if err := json.Unmarshal(bytes.TrimSpace(line), &record); err != nil {
			index.Corrupt = true
			return errCorruptRecord
		}
		_, _ = digest.Write(line)
		index.ParsedRecords++
		if at, ok := timestampMillis(record.Timestamp); ok {
			if at > logicalTimestamp {
				logicalTimestamp = at
			}
			for _, pending := range index.PendingTokenTimes {
				index.TokenTimes[pending] = logicalTimestamp
			}
			index.PendingTokenTimes = nil
		}
		indexRecord(&index, normalizeRolloutRecord(record), logicalTimestamp)
		return nil
	})
	if err != nil && !errors.Is(err, errCorruptRecord) {
		return fileIndex{}, err
	}
	index.CompleteBytes = complete
	index.Partial = partial || index.Corrupt
	index.ContentSHA256 = hex.EncodeToString(digest.Sum(nil))
	return index, nil
}

func indexRecord(index *fileIndex, record rolloutRecord, logicalTimestamp int64) {
	switch record.Type {
	case "session_meta":
		index.SessionMetaCount++
		if index.SessionMetaCount == 1 {
			index.Header = decodeHeader(record)
		}
	case "event_msg":
		var kind struct {
			Type      string          `json:"type"`
			StartedAt json.RawMessage `json:"started_at"`
		}
		if json.Unmarshal(record.Payload, &kind) != nil {
			return
		}
		if kind.Type == "token_count" {
			index.RawTokenCount++
			index.TokenFingerprints = append(index.TokenFingerprints, fingerprintPayload(record.Payload))
			if _, valid := timestampMillis(record.Timestamp); !valid {
				index.TokenTimes = append(index.TokenTimes, math.MaxInt64)
				index.PendingTokenTimes = append(index.PendingTokenTimes, len(index.TokenTimes)-1)
			} else {
				index.TokenTimes = append(index.TokenTimes, logicalTimestamp)
			}
		}
		if kind.Type == "task_started" || kind.Type == "turn_started" {
			addTaskBoundary(index, kind.StartedAt)
		}
	}
}

func addTaskBoundary(index *fileIndex, raw json.RawMessage) {
	boundary := taskBoundary{
		RecordIndex: index.ParsedRecords, RawTokenSeen: index.RawTokenCount,
		StartedAtMS: epochMillis(raw),
	}
	index.TaskBoundaries = append(index.TaskBoundaries, boundary)
	if index.FirstTask == nil {
		copy := boundary
		index.FirstTask = &copy
	}
	started := index.Header.StartedAt
	if !started.IsZero() && boundary.StartedAtMS > 0 {
		delta := time.Duration(boundary.StartedAtMS-started.UnixMilli()) * time.Millisecond
		if delta >= -ownTaskStartWindow && delta <= ownTaskStartWindow {
			copy := boundary
			index.OwnTask = &copy
		}
	}
}

func decodeHeader(record rolloutRecord) sessionHeader {
	var meta metaPayload
	if json.Unmarshal(record.Payload, &meta) != nil {
		return sessionHeader{}
	}
	started, _ := parseTimestamp(meta.Timestamp)
	if started.IsZero() {
		started, _ = parseTimestamp(record.Timestamp)
	}
	parent, subagent := parentFromSource(meta.Source)
	if meta.ParentThreadID != "" {
		parent, subagent = meta.ParentThreadID, true
	}
	if meta.ThreadSource == "subagent" {
		subagent = true
	}
	device := meta.Host
	if device.ID == "" && device.Name == "" {
		device = meta.Device
	}
	terminal := meta.Terminal
	if terminal.Name == "" {
		terminal.Name = meta.Originator
	}
	if terminal.Kind == "" {
		terminal.Kind = sourceLabel(meta.Source)
	}
	resolvedDevice := deviceIdentity(device)
	return sessionHeader{
		SessionID: meta.ID, ForkedFromID: meta.ForkedFromID, ParentThreadID: parent,
		Project: projectName(meta.Git.RepositoryURL, meta.CWD), WorkingDir: meta.CWD,
		StartedAt: started, IsSubagent: subagent, Device: resolvedDevice,
		Terminal: terminalIdentity(terminal, resolvedDevice),
	}
}

func sourceLabel(raw json.RawMessage) string {
	var label string
	if json.Unmarshal(raw, &label) == nil && label != "subagent" {
		return label
	}
	return ""
}

func parentFromSource(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return "", false
	}
	var label string
	if json.Unmarshal(raw, &label) == nil {
		return "", label == "subagent"
	}
	var object map[string]any
	if json.Unmarshal(raw, &object) != nil {
		return "", false
	}
	subagent, ok := object["subagent"]
	if !ok {
		return "", false
	}
	return nestedString(subagent, "thread_spawn", "parent_thread_id"), true
}

func nestedString(value any, keys ...string) string {
	current := value
	for _, key := range keys {
		object, ok := current.(map[string]any)
		if !ok {
			return ""
		}
		current = object[key]
	}
	result, _ := current.(string)
	return result
}

func projectName(repositoryURL, cwd string) string {
	trimmed := strings.TrimSuffix(strings.TrimSpace(repositoryURL), ".git")
	if trimmed != "" {
		parts := strings.Split(strings.TrimRight(trimmed, "/"), "/")
		if len(parts) >= 2 {
			return parts[len(parts)-2] + "/" + parts[len(parts)-1]
		}
	}
	normalized := strings.ReplaceAll(strings.TrimRight(strings.TrimSpace(cwd), "/\\"), "\\", "/")
	if idx := strings.LastIndexByte(normalized, '/'); idx >= 0 {
		normalized = normalized[idx+1:]
	}
	if normalized != "" && normalized != "." && !isWindowsDriveRoot(normalized) {
		return normalized
	}
	return "unknown"
}

func isWindowsDriveRoot(segment string) bool {
	if len(segment) != 2 || segment[1] != ':' {
		return false
	}
	drive := segment[0]
	return (drive >= 'a' && drive <= 'z') || (drive >= 'A' && drive <= 'Z')
}

func deviceIdentity(raw identityPayload) usage.DeviceIdentity {
	name, osName := raw.Name, raw.OS
	if name == "" {
		name, _ = os.Hostname()
	}
	if osName == "" {
		osName = runtime.GOOS
	}
	id := raw.ID
	if id == "" {
		id = stableID("device", name, osName)
	}
	return usage.DeviceIdentity{ID: id, Name: name, OS: osName}
}

func terminalIdentity(raw identityPayload, device usage.DeviceIdentity) usage.TerminalIdentity {
	name, kind := raw.Name, raw.Kind
	if name == "" {
		name = os.Getenv("TERM_PROGRAM")
	}
	if kind == "" && name != "" {
		kind = "terminal"
	}
	id := raw.ID
	if id == "" {
		id = stableID("terminal", device.ID, name, kind)
	}
	return usage.TerminalIdentity{ID: id, DeviceID: device.ID, Name: name, Kind: kind}
}
