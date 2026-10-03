package historymetrics

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

const (
	recentEventLimit       = 200
	recentCacheEventWindow = 100
	usageSchemaObserved    = 4
)

type usageFileCacheObservation struct {
	CacheReadObservedCalls     int64 `json:"cache_read_observed_calls"`
	CacheReadUnknownCalls      int64 `json:"cache_read_unknown_calls"`
	CacheWriteObservedCalls    int64 `json:"cache_write_observed_calls"`
	CacheWriteUnknownCalls     int64 `json:"cache_write_unknown_calls"`
	CacheCompleteObservedCalls int64 `json:"cache_complete_observed_calls"`
	ObservedInputTokens        int64 `json:"observed_input_tokens"`
	ObservedCacheReadTokens    int64 `json:"observed_cache_read_tokens"`
	CompleteInputTokens        int64 `json:"complete_input_tokens"`
	CompleteCacheReadTokens    int64 `json:"complete_cache_read_tokens"`
	CompleteCacheWriteTokens   int64 `json:"complete_cache_write_tokens"`
	UnknownPromptTokens        int64 `json:"unknown_prompt_tokens"`
	LegacyUnknownCalls         int64 `json:"legacy_unknown_calls"`
	LegacyUnknownPromptTokens  int64 `json:"legacy_unknown_prompt_tokens"`
	LegacyInputTokens          int64 `json:"legacy_input_tokens"`
	LegacyCacheReadTokens      int64 `json:"legacy_cache_read_tokens"`
	LegacyCacheWriteTokens     int64 `json:"legacy_cache_write_tokens"`
}

type usageFileCounters struct {
	ProviderCalls     int64 `json:"provider_calls"`
	TurnsTotal        int64 `json:"turns_total"`
	ValidTurnsTotal   int64 `json:"valid_turns_total"`
	InvalidTurnsTotal int64 `json:"invalid_turns_total"`
	InputTokens       int64 `json:"input_tokens"`
	OutputTokens      int64 `json:"output_tokens"`
	CacheReadTokens   int64 `json:"cache_read_tokens"`
	CacheWriteTokens  int64 `json:"cache_write_tokens"`
	TotalTokens       int64 `json:"total_tokens"`
	usageFileCacheObservation
}

type usageFileModel struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	usageFileCounters
}

type usageFileDay struct {
	Date   string           `json:"date"`
	Models []usageFileModel `json:"models"`
	usageFileCounters
}

type usageFileEvent struct {
	Kind                    string `json:"kind"`
	At                      string `json:"at"`
	Model                   string `json:"model"`
	Provider                string `json:"provider"`
	ResolvedChannelID       string `json:"resolved_channel_id"`
	ResolvedModelID         string `json:"resolved_model_id"`
	Endpoint                string `json:"endpoint"`
	RequestPath             string `json:"request_path"`
	CacheDomainID           string `json:"cache_domain_id"`
	CacheRouteID            string `json:"cache_route_id"`
	CachePolicy             string `json:"cache_policy"`
	CanonicalBodyHash       string `json:"canonical_body_hash"`
	StableFrontierHash      string `json:"stable_frontier_hash"`
	StableFrontierPath      string `json:"stable_frontier_path"`
	CacheResetReason        string `json:"cache_reset_reason"`
	InputTokens             int64  `json:"input_tokens"`
	OutputTokens            int64  `json:"output_tokens"`
	CacheReadTokens         int64  `json:"cache_read_tokens"`
	CacheWriteTokens        int64  `json:"cache_write_tokens"`
	TotalTokens             int64  `json:"total_tokens"`
	UsagePresent            bool   `json:"usage_present"`
	CacheReadPresent        bool   `json:"cache_read_present"`
	CacheWritePresent       bool   `json:"cache_write_present"`
	LegacyUnknown           bool   `json:"legacy_unknown"`
	BreakpointCount         int    `json:"breakpoint_count"`
	ExpectedCacheRead       bool   `json:"expected_cache_read"`
	ActualCacheRead         bool   `json:"actual_cache_read"`
	PreviousFrontierMatched bool   `json:"previous_frontier_matched"`
}

type usageFileDocument struct {
	SchemaVersion int               `json:"schema_version"`
	UpdatedAt     string            `json:"updated_at"`
	Totals        usageFileCounters `json:"totals"`
	Models        []usageFileModel  `json:"models"`
	Daily         []usageFileDay    `json:"daily"`
	RecentEvents  []usageFileEvent  `json:"recent_events"`
}

func LoadUsageSummary(path string) (Summary, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Summary{}, nil
		}
		return Summary{}, fmt.Errorf("read usage file: %w", err)
	}
	var doc usageFileDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return Summary{}, fmt.Errorf("decode usage file: %w", err)
	}
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = 1
	}
	totalsCounters := effectiveUsageCounters(doc.SchemaVersion, doc.Totals)
	totals := tokenTotals(totalsCounters)
	cache := cacheMetricsFromCounters(totalsCounters)
	return Summary{
		ProviderCallsTotal: int(totalsCounters.ProviderCalls),
		TurnsTotal:         int(totalsCounters.TurnsTotal),
		ValidTurnsTotal:    int(totalsCounters.ValidTurnsTotal),
		InvalidTurnsTotal:  int(totalsCounters.InvalidTurnsTotal),
		RequestTokensTotal: totals.RequestTokensTotal,
		PromptTokensTotal:  totals.PromptTokensTotal,
		CacheReadTokens:    totals.CacheReadTokens,
		CacheWriteTokens:   totals.CacheWriteTokens,
		CacheHitRate:       cache.HitRate,
		Cache:              cache,
		RecentCache:        recentCacheWindows(doc.SchemaVersion, doc.Daily, doc.RecentEvents),
		UpdatedAt:          doc.UpdatedAt,
		Models:             modelBuckets(doc.SchemaVersion, doc.Models),
		Daily:              dailyBuckets(doc.SchemaVersion, doc.Daily),
		RecentEvents:       recentEventRecords(doc.SchemaVersion, doc.RecentEvents),
	}, nil
}

func effectiveUsageCounters(schemaVersion int, counters usageFileCounters) usageFileCounters {
	if schemaVersion >= usageSchemaObserved {
		return counters
	}
	promptTokens := counters.InputTokens + counters.CacheReadTokens + counters.CacheWriteTokens
	counters.CacheReadObservedCalls = 0
	counters.CacheReadUnknownCalls = counters.ProviderCalls
	counters.CacheWriteObservedCalls = 0
	counters.CacheWriteUnknownCalls = counters.ProviderCalls
	counters.CacheCompleteObservedCalls = 0
	counters.ObservedInputTokens = 0
	counters.ObservedCacheReadTokens = 0
	counters.CompleteInputTokens = 0
	counters.CompleteCacheReadTokens = 0
	counters.CompleteCacheWriteTokens = 0
	counters.UnknownPromptTokens = promptTokens
	counters.LegacyUnknownCalls = counters.ProviderCalls
	counters.LegacyUnknownPromptTokens = promptTokens
	counters.LegacyInputTokens = counters.InputTokens
	counters.LegacyCacheReadTokens = counters.CacheReadTokens
	counters.LegacyCacheWriteTokens = counters.CacheWriteTokens
	return counters
}

func tokenTotals(counters usageFileCounters) Totals {
	return Totals{
		InputTokens:        counters.InputTokens,
		OutputTokens:       counters.OutputTokens,
		CacheReadTokens:    counters.CacheReadTokens,
		CacheWriteTokens:   counters.CacheWriteTokens,
		PromptTokensTotal:  counters.InputTokens + counters.CacheReadTokens + counters.CacheWriteTokens,
		RequestTokensTotal: counters.TotalTokens,
	}
}

func cacheMetricsFromCounters(counters usageFileCounters) CacheMetrics {
	unknownCompleteCalls := counters.ProviderCalls - counters.CacheCompleteObservedCalls
	if unknownCompleteCalls < 0 {
		unknownCompleteCalls = 0
	}
	return CacheMetrics{
		ObservedCalls:             int(counters.CacheReadObservedCalls),
		UnknownCalls:              int(counters.CacheReadUnknownCalls),
		WriteObservedCalls:        int(counters.CacheWriteObservedCalls),
		WriteUnknownCalls:         int(counters.CacheWriteUnknownCalls),
		CompleteObservedCalls:     int(counters.CacheCompleteObservedCalls),
		ObservedInputTokens:       counters.ObservedInputTokens,
		ObservedCacheReadTokens:   counters.ObservedCacheReadTokens,
		CompleteInputTokens:       counters.CompleteInputTokens,
		CompleteCacheReadTokens:   counters.CompleteCacheReadTokens,
		CompleteCacheWriteTokens:  counters.CompleteCacheWriteTokens,
		UnknownPromptTokens:       counters.UnknownPromptTokens,
		LegacyUnknownCalls:        int(counters.LegacyUnknownCalls),
		LegacyUnknownPromptTokens: counters.LegacyUnknownPromptTokens,
		LegacyInputTokens:         counters.LegacyInputTokens,
		LegacyCacheReadTokens:     counters.LegacyCacheReadTokens,
		LegacyCacheWriteTokens:    counters.LegacyCacheWriteTokens,
		HitRate:                   cacheHitRate(counters.ObservedInputTokens, counters.ObservedCacheReadTokens),
		HitRateWithWrite: cacheHitRateWithWrite(
			counters.CompleteInputTokens,
			counters.CompleteCacheReadTokens,
			counters.CompleteCacheWriteTokens,
		),
		Coverage:         coverageRate(counters.CacheReadObservedCalls, counters.CacheReadUnknownCalls),
		WriteCoverage:    coverageRate(counters.CacheWriteObservedCalls, counters.CacheWriteUnknownCalls),
		CompleteCoverage: coverageRate(counters.CacheCompleteObservedCalls, unknownCompleteCalls),
		LegacyHitRate:    cacheHitRate(counters.LegacyInputTokens, counters.LegacyCacheReadTokens),
	}
}

func recentEventRecords(schemaVersion int, events []usageFileEvent) []EventRecord {
	providerEvents := sortedProviderEvents(events)
	if len(providerEvents) > recentEventLimit {
		providerEvents = providerEvents[:recentEventLimit]
	}
	records := make([]EventRecord, 0, len(providerEvents))
	for _, event := range providerEvents {
		legacyUnknown := event.LegacyUnknown || schemaVersion < usageSchemaObserved
		records = append(records, EventRecord{
			At:                      event.At,
			Model:                   event.Model,
			Provider:                event.Provider,
			ResolvedChannelID:       event.ResolvedChannelID,
			ResolvedModelID:         event.ResolvedModelID,
			Endpoint:                event.Endpoint,
			RequestPath:             event.RequestPath,
			CacheDomainID:           event.CacheDomainID,
			CacheRouteID:            event.CacheRouteID,
			CachePolicy:             event.CachePolicy,
			CanonicalBodyHash:       event.CanonicalBodyHash,
			StableFrontierHash:      event.StableFrontierHash,
			StableFrontierPath:      event.StableFrontierPath,
			CacheResetReason:        event.CacheResetReason,
			InputTokens:             event.InputTokens,
			OutputTokens:            event.OutputTokens,
			CacheReadTokens:         event.CacheReadTokens,
			CacheWriteTokens:        event.CacheWriteTokens,
			TotalTokens:             event.TotalTokens,
			CacheReadPresent:        event.CacheReadPresent && !legacyUnknown,
			CacheWritePresent:       event.CacheWritePresent && !legacyUnknown,
			LegacyUnknown:           legacyUnknown,
			BreakpointCount:         event.BreakpointCount,
			ExpectedCacheRead:       event.ExpectedCacheRead,
			ActualCacheRead:         event.CacheReadPresent && event.CacheReadTokens > 0 && !legacyUnknown,
			PreviousFrontierMatched: event.PreviousFrontierMatched,
		})
	}
	return records
}

func sortedProviderEvents(events []usageFileEvent) []usageFileEvent {
	items := make([]usageFileEvent, 0, len(events))
	for _, event := range events {
		if strings.TrimSpace(event.Kind) == "turn_finalized" {
			continue
		}
		items = append(items, event)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].At > items[j].At })
	return items
}

func recentCacheWindows(schemaVersion int, days []usageFileDay, events []usageFileEvent) CacheWindows {
	providerEvents := sortedProviderEvents(events)
	anchor := time.Now().UTC()
	last24 := filterUsageEventsBetween(providerEvents, anchor.Add(-24*time.Hour), anchor)
	lastN := providerEvents
	if len(lastN) > recentCacheEventWindow {
		lastN = lastN[:recentCacheEventWindow]
	}
	return CacheWindows{
		Last24Hours: cacheWindowFromEvents(schemaVersion, last24),
		Last7Days:   cacheWindowFromDays(schemaVersion, days, anchor, 7),
		LastN:       cacheWindowFromEvents(schemaVersion, lastN),
		LastNLimit:  recentCacheEventWindow,
	}
}

func filterUsageEventsBetween(events []usageFileEvent, start time.Time, end time.Time) []usageFileEvent {
	filtered := make([]usageFileEvent, 0, len(events))
	for _, event := range events {
		parsed, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(event.At))
		if err != nil || parsed.Before(start) || parsed.After(end) {
			continue
		}
		filtered = append(filtered, event)
	}
	return filtered
}

func cacheWindowFromEvents(schemaVersion int, events []usageFileEvent) CacheWindow {
	counters := usageFileCounters{}
	for _, event := range events {
		legacyUnknown := event.LegacyUnknown || schemaVersion < usageSchemaObserved
		counters.ProviderCalls++
		counters.InputTokens += event.InputTokens
		counters.CacheReadTokens += event.CacheReadTokens
		counters.CacheWriteTokens += event.CacheWriteTokens
		promptTokens := event.InputTokens + event.CacheReadTokens + event.CacheWriteTokens
		if legacyUnknown {
			counters.CacheReadUnknownCalls++
			counters.CacheWriteUnknownCalls++
			counters.UnknownPromptTokens += promptTokens
			counters.LegacyUnknownCalls++
			counters.LegacyUnknownPromptTokens += promptTokens
			counters.LegacyInputTokens += event.InputTokens
			counters.LegacyCacheReadTokens += event.CacheReadTokens
			counters.LegacyCacheWriteTokens += event.CacheWriteTokens
			continue
		}
		if event.CacheReadPresent {
			counters.CacheReadObservedCalls++
			counters.ObservedInputTokens += event.InputTokens
			counters.ObservedCacheReadTokens += event.CacheReadTokens
		} else {
			counters.CacheReadUnknownCalls++
			counters.UnknownPromptTokens += promptTokens
		}
		if event.CacheWritePresent {
			counters.CacheWriteObservedCalls++
		} else {
			counters.CacheWriteUnknownCalls++
		}
		if event.CacheReadPresent && event.CacheWritePresent {
			counters.CacheCompleteObservedCalls++
			counters.CompleteInputTokens += event.InputTokens
			counters.CompleteCacheReadTokens += event.CacheReadTokens
			counters.CompleteCacheWriteTokens += event.CacheWriteTokens
		}
	}
	return CacheWindow{ProviderCalls: int(counters.ProviderCalls), Cache: cacheMetricsFromCounters(counters)}
}

func cacheWindowFromDays(schemaVersion int, days []usageFileDay, anchor time.Time, length int) CacheWindow {
	if len(days) == 0 {
		return CacheWindow{}
	}
	anchorDate := ""
	if !anchor.IsZero() {
		anchorDate = anchor.UTC().Format("2006-01-02")
	}
	if anchorDate == "" {
		for _, day := range days {
			if day.Date > anchorDate {
				anchorDate = day.Date
			}
		}
	}
	end, err := time.Parse("2006-01-02", anchorDate)
	if err != nil {
		return CacheWindow{}
	}
	start := end.AddDate(0, 0, -(length - 1)).Format("2006-01-02")
	merged := usageFileCounters{}
	for _, day := range days {
		if day.Date < start || day.Date > anchorDate {
			continue
		}
		merged = mergeUsageCounters(merged, effectiveUsageCounters(schemaVersion, day.usageFileCounters))
	}
	return CacheWindow{ProviderCalls: int(merged.ProviderCalls), Cache: cacheMetricsFromCounters(merged)}
}

func mergeUsageCounters(left usageFileCounters, right usageFileCounters) usageFileCounters {
	left.ProviderCalls += right.ProviderCalls
	left.CacheReadObservedCalls += right.CacheReadObservedCalls
	left.CacheReadUnknownCalls += right.CacheReadUnknownCalls
	left.CacheWriteObservedCalls += right.CacheWriteObservedCalls
	left.CacheWriteUnknownCalls += right.CacheWriteUnknownCalls
	left.CacheCompleteObservedCalls += right.CacheCompleteObservedCalls
	left.ObservedInputTokens += right.ObservedInputTokens
	left.ObservedCacheReadTokens += right.ObservedCacheReadTokens
	left.CompleteInputTokens += right.CompleteInputTokens
	left.CompleteCacheReadTokens += right.CompleteCacheReadTokens
	left.CompleteCacheWriteTokens += right.CompleteCacheWriteTokens
	left.UnknownPromptTokens += right.UnknownPromptTokens
	left.LegacyUnknownCalls += right.LegacyUnknownCalls
	left.LegacyUnknownPromptTokens += right.LegacyUnknownPromptTokens
	left.LegacyInputTokens += right.LegacyInputTokens
	left.LegacyCacheReadTokens += right.LegacyCacheReadTokens
	left.LegacyCacheWriteTokens += right.LegacyCacheWriteTokens
	return left
}

func dailyBuckets(schemaVersion int, days []usageFileDay) []DayBucket {
	if len(days) == 0 {
		return nil
	}
	buckets := make([]DayBucket, 0, len(days))
	for _, day := range days {
		counters := effectiveUsageCounters(schemaVersion, day.usageFileCounters)
		totals := tokenTotals(counters)
		cache := cacheMetricsFromCounters(counters)
		buckets = append(buckets, DayBucket{
			Date:               day.Date,
			ProviderCalls:      int(counters.ProviderCalls),
			TurnsTotal:         int(counters.TurnsTotal),
			ValidTurnsTotal:    int(counters.ValidTurnsTotal),
			InvalidTurnsTotal:  int(counters.InvalidTurnsTotal),
			InputTokens:        counters.InputTokens,
			OutputTokens:       counters.OutputTokens,
			CacheReadTokens:    counters.CacheReadTokens,
			CacheWriteTokens:   counters.CacheWriteTokens,
			TotalTokens:        counters.TotalTokens,
			PromptTokensTotal:  totals.PromptTokensTotal,
			RequestTokensTotal: totals.RequestTokensTotal,
			CacheHitRate:       cache.HitRate,
			Cache:              cache,
			Models:             modelBuckets(schemaVersion, day.Models),
		})
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].Date < buckets[j].Date })
	return buckets
}

func modelBuckets(schemaVersion int, models []usageFileModel) []ModelBucket {
	if len(models) == 0 {
		return nil
	}
	buckets := make([]ModelBucket, 0, len(models))
	for _, model := range models {
		counters := effectiveUsageCounters(schemaVersion, model.usageFileCounters)
		totals := tokenTotals(counters)
		cache := cacheMetricsFromCounters(counters)
		buckets = append(buckets, ModelBucket{
			Model:              model.Model,
			Provider:           model.Provider,
			ProviderCalls:      int(counters.ProviderCalls),
			InputTokens:        counters.InputTokens,
			OutputTokens:       counters.OutputTokens,
			CacheReadTokens:    counters.CacheReadTokens,
			CacheWriteTokens:   counters.CacheWriteTokens,
			TotalTokens:        counters.TotalTokens,
			PromptTokensTotal:  totals.PromptTokensTotal,
			RequestTokensTotal: totals.RequestTokensTotal,
			CacheHitRate:       cache.HitRate,
			Cache:              cache,
		})
	}
	sort.Slice(buckets, func(i, j int) bool { return buckets[i].TotalTokens > buckets[j].TotalTokens })
	return buckets
}
