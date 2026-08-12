package realtime

import (
	"sort"
	"strings"
	"time"
)

func (rank evidenceRank) betterThan(other evidenceRank) bool {
	if rank.priority != other.priority {
		return rank.priority > other.priority
	}
	if !rank.at.Equal(other.at) {
		return rank.at.After(other.at)
	}
	return rank.tie > other.tie
}

func recordEvidenceRank(record SemanticRecord, provider bool) evidenceRank {
	priority := 1
	if provider {
		priority = 2
	}
	return evidenceRank{priority: priority, at: record.OccurredAt.UTC(), tie: recordTie(record)}
}

func relationEvidenceRank(record SemanticRecord) evidenceRank {
	priority := 1
	if record.Kind == providerUsageKind {
		priority = 0
	}
	return evidenceRank{priority: priority, at: record.OccurredAt.UTC(), tie: recordTie(record)}
}

func attemptRequestID(record SemanticRecord) string {
	const marker = ":attempt:"
	if index := strings.LastIndex(record.AttemptID, marker); index > 0 {
		return record.AttemptID[:index]
	}
	return record.RequestID
}

func recordTie(record SemanticRecord) string {
	keys := make([]string, 0, len(record.Attributes))
	for key := range record.Attributes {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var value strings.Builder
	value.WriteString(record.Kind + "\x00" + record.SessionID + "\x00" + record.RequestID + "\x00" + record.AttemptID)
	for _, key := range keys {
		value.WriteString("\x00" + key + "\x00" + record.Attributes[key])
	}
	return value.String()
}

func touchRange(start, end *time.Time, at time.Time) {
	at = at.UTC()
	if start.IsZero() || at.Before(*start) {
		*start = at
	}
	if end.IsZero() || at.After(*end) {
		*end = at
	}
}
