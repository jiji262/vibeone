package claude

import (
	"encoding/json"
	"time"
)

type rawRecord struct {
	Type         string      `json:"type"`
	Timestamp    string      `json:"timestamp"`
	Cwd          string      `json:"cwd"`
	UUID         string      `json:"uuid"`
	DeviceID     string      `json:"deviceId"`
	DeviceName   string      `json:"deviceName"`
	Hostname     string      `json:"hostname"`
	Platform     string      `json:"platform"`
	TerminalID   string      `json:"terminalId"`
	TerminalName string      `json:"terminalName"`
	TerminalType string      `json:"terminalType"`
	Device       rawIdentity `json:"device"`
	Terminal     rawIdentity `json:"terminal"`
	Message      rawMessage  `json:"message"`
}

type rawIdentity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	OS   string `json:"os"`
	Kind string `json:"kind"`
	Type string `json:"type"`
}

type rawMessage struct {
	Model string          `json:"model"`
	Usage json.RawMessage `json:"usage"`
}

func decodeRecord(line []byte) (rawRecord, error) {
	var record rawRecord
	if err := json.Unmarshal(line, &record); err != nil {
		return rawRecord{}, err
	}
	return record, nil
}

func recordTime(record rawRecord) (time.Time, bool) {
	if record.Timestamp == "" {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339Nano, record.Timestamp)
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
}
