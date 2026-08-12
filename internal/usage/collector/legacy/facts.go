package legacy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cursor/internal/usage"
)

func (document document) dailyFacts(ctx context.Context, hash string, importedAt time.Time) ([]usage.LegacyDailyUsage, error) {
	facts := make([]usage.LegacyDailyUsage, 0, len(document.Daily))
	for _, item := range document.Daily {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		facts = append(facts, dailyFact(item, hash, importedAt))
	}
	return facts, nil
}

func dailyFact(item daily, hash string, importedAt time.Time) usage.LegacyDailyUsage {
	total := item.Counters.TotalTokens
	return usage.LegacyDailyUsage{ID: dailyID(item.Date, "UTC"), SourceID: SourceID, Date: item.Date, Timezone: "UTC", ProviderCalls: item.Counters.ProviderCalls, TurnsTotal: item.Counters.TurnsTotal, ValidTurnsTotal: item.Counters.ValidTurnsTotal, InvalidTurnsTotal: item.Counters.InvalidTurnsTotal, TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(item.Counters.InputTokens), InputCacheRead: usage.Int64(item.Counters.CacheReadTokens), InputCacheWrite: usage.Int64(item.Counters.CacheWriteTokens), OutputNonReasoning: usage.Int64(item.Counters.OutputTokens)}, TotalTokens: &total, ArtifactID: hash, ImportedAt: importedAt}
}

func (document document) recentObservations(ctx context.Context, hash string) ([]usage.Observation, error) {
	facts := make([]usage.Observation, 0, len(document.RecentEvents))
	for _, item := range document.RecentEvents {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		facts = append(facts, usage.Observation{ID: legacyID("recent", hash, item.EventID), SourceID: SourceID, SubjectType: "legacy_recent_event", SubjectID: item.EventID, Kind: eventKind(item.Kind), ObservedAt: item.At.UTC(), CaptureLevel: usage.CaptureLevelSessionOnly, ArtifactID: hash, RollupExcluded: true})
	}
	return facts, nil
}

func eventKind(kind string) string {
	switch strings.TrimSpace(kind) {
	case "provider_call":
		return "legacy_recent_provider_call"
	case "turn_finalized":
		return "legacy_recent_turn_finalized"
	default:
		return "legacy_recent_unknown"
	}
}

func rawArtifact(hash string, info os.FileInfo, content []byte, capturedAt time.Time) usage.Artifact {
	return usage.Artifact{ID: hash, SourceID: SourceID, MediaType: "application/json", Filename: filepath.Base(info.Name()), SizeBytes: int64(len(content)), CapturedAt: capturedAt, CaptureLevel: usage.CaptureLevelSessionOnly, Content: content}
}

func sha256Hex(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

func dailyID(date, timezone string) string {
	sum := sha256.Sum256([]byte("legacy-daily\x00" + SourceID + "\x00" + date + "\x00" + timezone))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func legacyID(kind, hash, native string) string {
	sum := sha256.Sum256([]byte(SourceID + "\x00" + kind + "\x00" + hash + "\x00" + native))
	return "sha256:" + hex.EncodeToString(sum[:])
}
