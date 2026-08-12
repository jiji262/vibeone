package claude

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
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

type usageWinner struct {
	path  string
	line  int64
	score int64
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

func indexUsageWinners(files []sourceFile) map[string]usageWinner {
	winners := map[string]usageWinner{}
	for _, file := range files {
		mergeWinners(winners, file.winners)
	}
	return winners
}

func mergeWinners(target, source map[string]usageWinner) {
	for uuid, winner := range source {
		if betterWinner(winner, target[uuid]) {
			target[uuid] = winner
		}
	}
}

type indexWinnerInput struct {
	path   string
	line   int64
	record rawRecord
}

func indexWinner(input indexWinnerInput, winners map[string]usageWinner) {
	record := input.record
	if record.Type != "assistant" || strings.TrimSpace(record.UUID) == "" {
		return
	}
	tokens, err := normalizeUsage(record.Message.Usage)
	if err != nil {
		return
	}
	score, err := usageScore(tokens)
	if err != nil {
		return
	}
	next := usageWinner{path: input.path, line: input.line, score: score}
	if next.score > 0 && betterWinner(next, winners[record.UUID]) {
		winners[record.UUID] = next
	}
}

func betterWinner(next, current usageWinner) bool {
	if current.path == "" || next.score != current.score {
		return current.path == "" || next.score > current.score
	}
	if next.path != current.path {
		return next.path < current.path
	}
	return next.line < current.line
}

func winnerDigest(refs []winnerReference, end int64, winners map[string]usageWinner) (string, error) {
	if end < 0 {
		return "", fmt.Errorf("winner digest end %d is negative", end)
	}
	hash := sha256.New()
	for _, ref := range refs {
		if ref.end > end {
			break
		}
		winner := winners[ref.uuid]
		values := []string{ref.uuid, winner.path, strconv.FormatInt(winner.line, 10), strconv.FormatInt(winner.score, 10)}
		for _, value := range values {
			_, _ = hash.Write([]byte(value))
			_, _ = hash.Write([]byte{0})
		}
	}
	return fmt.Sprintf("sha256:%x", hash.Sum(nil)), nil
}
