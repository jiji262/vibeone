package forwarder

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	usageFileName          = "usage.json"
	usageFileSchemaVersion = 4
	usageRecentEventLimit  = 500

	usageEventKindProvider = "provider_call"
	usageEventKindTurn     = "turn_finalized"
	usageTurnStatusDone    = "completed"
)

type UsageFileStore struct {
	path string
}

type usageFileDocument struct {
	SchemaVersion int                       `json:"schema_version"`
	UpdatedAt     time.Time                 `json:"updated_at"`
	Totals        usageFileTotals           `json:"totals"`
	Models        []usageFileModel          `json:"models,omitempty"`
	Daily         []usageFileDaily          `json:"daily"`
	RecentEvents  []usageFileEvent          `json:"recent_events"`
	EventIndex    map[string]usageFileEvent `json:"event_index,omitempty"`
}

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

type usageFileTotals struct {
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

// usageFileModel 是按模型的用量桶；schema 3 起才有，之前的历史请求没有模型归属。
type usageFileModel struct {
	Model            string `json:"model"`
	Provider         string `json:"provider,omitempty"`
	ProviderCalls    int64  `json:"provider_calls"`
	InputTokens      int64  `json:"input_tokens"`
	OutputTokens     int64  `json:"output_tokens"`
	CacheReadTokens  int64  `json:"cache_read_tokens"`
	CacheWriteTokens int64  `json:"cache_write_tokens"`
	TotalTokens      int64  `json:"total_tokens"`
	usageFileCacheObservation
}

type usageFileDaily struct {
	Date              string           `json:"date"`
	ProviderCalls     int64            `json:"provider_calls"`
	TurnsTotal        int64            `json:"turns_total"`
	ValidTurnsTotal   int64            `json:"valid_turns_total"`
	InvalidTurnsTotal int64            `json:"invalid_turns_total"`
	InputTokens       int64            `json:"input_tokens"`
	OutputTokens      int64            `json:"output_tokens"`
	CacheReadTokens   int64            `json:"cache_read_tokens"`
	CacheWriteTokens  int64            `json:"cache_write_tokens"`
	TotalTokens       int64            `json:"total_tokens"`
	Models            []usageFileModel `json:"models,omitempty"`
	usageFileCacheObservation
}

type usageFileEvent struct {
	EventID                 string    `json:"event_id"`
	Kind                    string    `json:"kind,omitempty"`
	Status                  string    `json:"status,omitempty"`
	Model                   string    `json:"model,omitempty"`
	Provider                string    `json:"provider,omitempty"`
	ResolvedChannelID       string    `json:"resolved_channel_id,omitempty"`
	ResolvedModelID         string    `json:"resolved_model_id,omitempty"`
	Endpoint                string    `json:"endpoint,omitempty"`
	RequestPath             string    `json:"request_path,omitempty"`
	CacheDomainID           string    `json:"cache_domain_id,omitempty"`
	CacheRouteID            string    `json:"cache_route_id,omitempty"`
	CachePolicy             string    `json:"cache_policy,omitempty"`
	CanonicalBodyHash       string    `json:"canonical_body_hash,omitempty"`
	StableFrontierHash      string    `json:"stable_frontier_hash,omitempty"`
	StableFrontierPath      string    `json:"stable_frontier_path,omitempty"`
	CacheResetReason        string    `json:"cache_reset_reason,omitempty"`
	At                      time.Time `json:"at"`
	InputTokens             int64     `json:"input_tokens"`
	OutputTokens            int64     `json:"output_tokens"`
	CacheReadTokens         int64     `json:"cache_read_tokens"`
	CacheWriteTokens        int64     `json:"cache_write_tokens"`
	TotalTokens             int64     `json:"total_tokens"`
	UsagePresent            bool      `json:"usage_present"`
	CacheReadPresent        bool      `json:"cache_read_present"`
	CacheWritePresent       bool      `json:"cache_write_present"`
	LegacyUnknown           bool      `json:"legacy_unknown,omitempty"`
	BreakpointCount         int       `json:"breakpoint_count,omitempty"`
	ExpectedCacheRead       bool      `json:"expected_cache_read,omitempty"`
	ActualCacheRead         bool      `json:"actual_cache_read,omitempty"`
	PreviousFrontierMatched bool      `json:"previous_frontier_matched,omitempty"`
}

type usageFileDelta struct {
	providerCalls     int64
	turnsTotal        int64
	validTurnsTotal   int64
	invalidTurnsTotal int64
	inputTokens       int64
	outputTokens      int64
	cacheReadTokens   int64
	cacheWriteTokens  int64
	totalTokens       int64
	cacheObservation  usageFileCacheObservation
}

func NewUsageFileStore(historyRoot string) *UsageFileStore {
	return &UsageFileStore{path: filepath.Join(strings.TrimSpace(historyRoot), usageFileName)}
}

func (store *UsageFileStore) UpsertEvent(event usageFileEvent) error {
	if store == nil || strings.TrimSpace(store.path) == "" {
		return nil
	}
	event.EventID = strings.TrimSpace(event.EventID)
	if event.EventID == "" {
		return nil
	}
	event.Kind = normalizeUsageEventKind(event.Kind)
	event.Status = strings.TrimSpace(event.Status)
	event.Model = strings.TrimSpace(event.Model)
	event.Provider = strings.TrimSpace(event.Provider)
	event.ResolvedChannelID = strings.TrimSpace(event.ResolvedChannelID)
	event.ResolvedModelID = strings.TrimSpace(event.ResolvedModelID)
	event.Endpoint = strings.TrimSpace(event.Endpoint)
	event.RequestPath = strings.TrimSpace(event.RequestPath)
	event.CacheDomainID = strings.TrimSpace(event.CacheDomainID)
	event.CacheRouteID = strings.TrimSpace(event.CacheRouteID)
	event.CachePolicy = strings.TrimSpace(event.CachePolicy)
	event.CanonicalBodyHash = strings.TrimSpace(event.CanonicalBodyHash)
	event.StableFrontierHash = strings.TrimSpace(event.StableFrontierHash)
	event.StableFrontierPath = strings.TrimSpace(event.StableFrontierPath)
	event.CacheResetReason = strings.TrimSpace(event.CacheResetReason)
	if event.BreakpointCount < 0 {
		event.BreakpointCount = 0
	}
	if event.At.IsZero() {
		event.At = time.Now().UTC()
	} else {
		event.At = event.At.UTC()
	}
	event.InputTokens = nonNegativeInt64(event.InputTokens)
	event.OutputTokens = nonNegativeInt64(event.OutputTokens)
	event.CacheReadTokens = nonNegativeInt64(event.CacheReadTokens)
	event.CacheWriteTokens = nonNegativeInt64(event.CacheWriteTokens)
	event.TotalTokens = event.InputTokens + event.OutputTokens + event.CacheReadTokens + event.CacheWriteTokens
	if event.LegacyUnknown {
		event.CacheReadPresent = false
		event.CacheWritePresent = false
	}
	event.ActualCacheRead = event.CacheReadPresent && event.CacheReadTokens > 0

	if err := os.MkdirAll(filepath.Dir(store.path), 0o755); err != nil {
		return fmt.Errorf("create usage directory: %w", err)
	}
	release, err := acquireConversationLock(store.path + ".lock")
	if err != nil {
		return err
	}
	defer release()

	doc, err := readUsageFileDocument(store.path)
	if err != nil {
		return err
	}
	if doc.EventIndex == nil {
		doc.EventIndex = make(map[string]usageFileEvent)
	}
	oldEvent, found := doc.EventIndex[event.EventID]
	if found {
		// 同一个 event 可能被改写（补上 usage、换了模型），先按旧值整体减回去。
		applyUsageFileDelta(&doc, oldEvent, negateUsageFileDelta(usageFileEventDelta(oldEvent)))
	}
	applyUsageFileDelta(&doc, event, usageFileEventDelta(event))
	doc.RecentEvents = upsertRecentUsageEvent(doc.RecentEvents, event)
	doc.RecentEvents = trimRecentUsageEvents(doc.RecentEvents, usageRecentEventLimit)
	doc.EventIndex = buildUsageEventIndex(doc.RecentEvents)
	doc.SchemaVersion = usageFileSchemaVersion
	doc.UpdatedAt = time.Now().UTC()
	_, writeErr := writeJSONFileAtomic(store.path, doc)
	return writeErr
}

func (store *UsageFileStore) LookupEvent(needle string) (usageFileEvent, bool, error) {
	if store == nil || strings.TrimSpace(store.path) == "" {
		return usageFileEvent{}, false, nil
	}
	doc, err := readUsageFileDocument(store.path)
	if err != nil {
		return usageFileEvent{}, false, err
	}
	trimmed := strings.TrimSpace(needle)
	if trimmed == "" {
		return usageFileEvent{}, false, nil
	}
	var aggregate usageFileEvent
	found := false
	events := doc.EventIndex
	if len(events) == 0 {
		events = make(map[string]usageFileEvent, len(doc.RecentEvents))
		for _, event := range doc.RecentEvents {
			if eventID := strings.TrimSpace(event.EventID); eventID != "" {
				events[eventID] = event
			}
		}
	}
	for _, event := range events {
		eventID := strings.TrimSpace(event.EventID)
		if eventID != trimmed && !strings.HasPrefix(eventID, trimmed+"::") {
			continue
		}
		if !found {
			aggregate = usageFileEvent{EventID: trimmed, At: event.At}
			found = true
		}
		if event.At.After(aggregate.At) {
			aggregate.At = event.At
		}
		aggregate.InputTokens += nonNegativeInt64(event.InputTokens)
		aggregate.OutputTokens += nonNegativeInt64(event.OutputTokens)
		aggregate.CacheReadTokens += nonNegativeInt64(event.CacheReadTokens)
		aggregate.CacheWriteTokens += nonNegativeInt64(event.CacheWriteTokens)
		aggregate.TotalTokens += nonNegativeInt64(event.TotalTokens)
		aggregate.UsagePresent = aggregate.UsagePresent || event.UsagePresent
	}
	if found {
		return aggregate, true, nil
	}
	return usageFileEvent{}, false, nil
}

func readUsageFileDocument(path string) (usageFileDocument, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return usageFileDocument{
				SchemaVersion: usageFileSchemaVersion,
				Daily:         make([]usageFileDaily, 0),
				RecentEvents:  make([]usageFileEvent, 0),
				EventIndex:    make(map[string]usageFileEvent),
			}, nil
		}
		return usageFileDocument{}, fmt.Errorf("read usage file: %w", err)
	}
	var doc usageFileDocument
	if err := json.Unmarshal(body, &doc); err != nil {
		return usageFileDocument{}, fmt.Errorf("decode usage file: %w", err)
	}
	if doc.SchemaVersion == 0 {
		doc.SchemaVersion = 1
	}
	if doc.SchemaVersion < usageFileSchemaVersion {
		migrateUsageFileDocumentToSchema4(&doc)
		doc.EventIndex = buildUsageEventIndex(doc.RecentEvents)
	}
	doc.RecentEvents = trimRecentUsageEvents(doc.RecentEvents, usageRecentEventLimit)
	if len(doc.EventIndex) == 0 {
		doc.EventIndex = buildUsageEventIndex(doc.RecentEvents)
	}
	return doc, nil
}

func migrateUsageFileDocumentToSchema4(doc *usageFileDocument) {
	if doc == nil || doc.SchemaVersion >= usageFileSchemaVersion {
		return
	}
	doc.Totals.usageFileCacheObservation = legacyUsageFileObservation(
		doc.Totals.ProviderCalls,
		doc.Totals.InputTokens,
		doc.Totals.CacheReadTokens,
		doc.Totals.CacheWriteTokens,
	)
	for index := range doc.Models {
		model := &doc.Models[index]
		model.usageFileCacheObservation = legacyUsageFileObservation(
			model.ProviderCalls,
			model.InputTokens,
			model.CacheReadTokens,
			model.CacheWriteTokens,
		)
	}
	for dayIndex := range doc.Daily {
		day := &doc.Daily[dayIndex]
		day.usageFileCacheObservation = legacyUsageFileObservation(
			day.ProviderCalls,
			day.InputTokens,
			day.CacheReadTokens,
			day.CacheWriteTokens,
		)
		for modelIndex := range day.Models {
			model := &day.Models[modelIndex]
			model.usageFileCacheObservation = legacyUsageFileObservation(
				model.ProviderCalls,
				model.InputTokens,
				model.CacheReadTokens,
				model.CacheWriteTokens,
			)
		}
	}
	for index := range doc.RecentEvents {
		event := &doc.RecentEvents[index]
		if normalizeUsageEventKind(event.Kind) != usageEventKindProvider {
			continue
		}
		event.LegacyUnknown = true
		event.CacheReadPresent = false
		event.CacheWritePresent = false
		event.ActualCacheRead = false
	}
	doc.EventIndex = nil
	doc.SchemaVersion = usageFileSchemaVersion
}

func legacyUsageFileObservation(providerCalls int64, inputTokens int64, cacheReadTokens int64, cacheWriteTokens int64) usageFileCacheObservation {
	providerCalls = nonNegativeInt64(providerCalls)
	inputTokens = nonNegativeInt64(inputTokens)
	cacheReadTokens = nonNegativeInt64(cacheReadTokens)
	cacheWriteTokens = nonNegativeInt64(cacheWriteTokens)
	promptTokens := inputTokens + cacheReadTokens + cacheWriteTokens
	return usageFileCacheObservation{
		CacheReadUnknownCalls:     providerCalls,
		CacheWriteUnknownCalls:    providerCalls,
		UnknownPromptTokens:       promptTokens,
		LegacyUnknownCalls:        providerCalls,
		LegacyUnknownPromptTokens: promptTokens,
		LegacyInputTokens:         inputTokens,
		LegacyCacheReadTokens:     cacheReadTokens,
		LegacyCacheWriteTokens:    cacheWriteTokens,
	}
}

func upsertRecentUsageEvent(items []usageFileEvent, event usageFileEvent) []usageFileEvent {
	event.EventID = strings.TrimSpace(event.EventID)
	if event.EventID == "" {
		return items
	}
	next := make([]usageFileEvent, 0, len(items)+1)
	next = append(next, event)
	for _, item := range items {
		if strings.TrimSpace(item.EventID) == event.EventID {
			continue
		}
		next = append(next, item)
	}
	return next
}

func trimRecentUsageEvents(items []usageFileEvent, limit int) []usageFileEvent {
	if limit <= 0 || len(items) <= limit {
		return items
	}
	return items[:limit]
}

func buildUsageEventIndex(items []usageFileEvent) map[string]usageFileEvent {
	index := make(map[string]usageFileEvent, len(items))
	for _, event := range items {
		event.EventID = strings.TrimSpace(event.EventID)
		if event.EventID == "" {
			continue
		}
		event.Kind = normalizeUsageEventKind(event.Kind)
		index[event.EventID] = event
	}
	return index
}

func normalizeUsageEventKind(kind string) string {
	switch strings.TrimSpace(kind) {
	case usageEventKindTurn:
		return usageEventKindTurn
	default:
		return usageEventKindProvider
	}
}

func usageFileEventDelta(event usageFileEvent) usageFileDelta {
	switch normalizeUsageEventKind(event.Kind) {
	case usageEventKindTurn:
		delta := usageFileDelta{turnsTotal: 1}
		if strings.TrimSpace(event.Status) == usageTurnStatusDone {
			delta.validTurnsTotal = 1
		} else {
			delta.invalidTurnsTotal = 1
		}
		return delta
	default:
		return usageFileDelta{
			providerCalls:    1,
			inputTokens:      nonNegativeInt64(event.InputTokens),
			outputTokens:     nonNegativeInt64(event.OutputTokens),
			cacheReadTokens:  nonNegativeInt64(event.CacheReadTokens),
			cacheWriteTokens: nonNegativeInt64(event.CacheWriteTokens),
			totalTokens:      nonNegativeInt64(event.TotalTokens),
			cacheObservation: usageFileCacheObservationFromEvent(event),
		}
	}
}

func usageFileCacheObservationFromEvent(event usageFileEvent) usageFileCacheObservation {
	promptTokens := nonNegativeInt64(event.InputTokens) + nonNegativeInt64(event.CacheReadTokens) + nonNegativeInt64(event.CacheWriteTokens)
	if event.LegacyUnknown {
		return legacyUsageFileObservation(1, event.InputTokens, event.CacheReadTokens, event.CacheWriteTokens)
	}
	observation := usageFileCacheObservation{}
	if event.CacheReadPresent {
		observation.CacheReadObservedCalls = 1
		observation.ObservedInputTokens = nonNegativeInt64(event.InputTokens)
		observation.ObservedCacheReadTokens = nonNegativeInt64(event.CacheReadTokens)
	} else {
		observation.CacheReadUnknownCalls = 1
		observation.UnknownPromptTokens = promptTokens
	}
	if event.CacheWritePresent {
		observation.CacheWriteObservedCalls = 1
	} else {
		observation.CacheWriteUnknownCalls = 1
	}
	if event.CacheReadPresent && event.CacheWritePresent {
		observation.CacheCompleteObservedCalls = 1
		observation.CompleteInputTokens = nonNegativeInt64(event.InputTokens)
		observation.CompleteCacheReadTokens = nonNegativeInt64(event.CacheReadTokens)
		observation.CompleteCacheWriteTokens = nonNegativeInt64(event.CacheWriteTokens)
	}
	return observation
}

func negateUsageFileDelta(value usageFileDelta) usageFileDelta {
	return usageFileDelta{
		providerCalls:     -value.providerCalls,
		turnsTotal:        -value.turnsTotal,
		validTurnsTotal:   -value.validTurnsTotal,
		invalidTurnsTotal: -value.invalidTurnsTotal,
		inputTokens:       -value.inputTokens,
		outputTokens:      -value.outputTokens,
		cacheReadTokens:   -value.cacheReadTokens,
		cacheWriteTokens:  -value.cacheWriteTokens,
		totalTokens:       -value.totalTokens,
		cacheObservation:  negateUsageFileCacheObservation(value.cacheObservation),
	}
}

func negateUsageFileCacheObservation(value usageFileCacheObservation) usageFileCacheObservation {
	return usageFileCacheObservation{
		CacheReadObservedCalls:     -value.CacheReadObservedCalls,
		CacheReadUnknownCalls:      -value.CacheReadUnknownCalls,
		CacheWriteObservedCalls:    -value.CacheWriteObservedCalls,
		CacheWriteUnknownCalls:     -value.CacheWriteUnknownCalls,
		CacheCompleteObservedCalls: -value.CacheCompleteObservedCalls,
		ObservedInputTokens:        -value.ObservedInputTokens,
		ObservedCacheReadTokens:    -value.ObservedCacheReadTokens,
		CompleteInputTokens:        -value.CompleteInputTokens,
		CompleteCacheReadTokens:    -value.CompleteCacheReadTokens,
		CompleteCacheWriteTokens:   -value.CompleteCacheWriteTokens,
		UnknownPromptTokens:        -value.UnknownPromptTokens,
		LegacyUnknownCalls:         -value.LegacyUnknownCalls,
		LegacyUnknownPromptTokens:  -value.LegacyUnknownPromptTokens,
		LegacyInputTokens:          -value.LegacyInputTokens,
		LegacyCacheReadTokens:      -value.LegacyCacheReadTokens,
		LegacyCacheWriteTokens:     -value.LegacyCacheWriteTokens,
	}
}

func applyUsageFileDelta(doc *usageFileDocument, event usageFileEvent, delta usageFileDelta) {
	if doc == nil {
		return
	}
	at := event.At
	doc.Totals.ProviderCalls = clampNonNegativeInt64(doc.Totals.ProviderCalls + delta.providerCalls)
	doc.Totals.TurnsTotal = clampNonNegativeInt64(doc.Totals.TurnsTotal + delta.turnsTotal)
	doc.Totals.ValidTurnsTotal = clampNonNegativeInt64(doc.Totals.ValidTurnsTotal + delta.validTurnsTotal)
	doc.Totals.InvalidTurnsTotal = clampNonNegativeInt64(doc.Totals.InvalidTurnsTotal + delta.invalidTurnsTotal)
	doc.Totals.InputTokens = clampNonNegativeInt64(doc.Totals.InputTokens + delta.inputTokens)
	doc.Totals.OutputTokens = clampNonNegativeInt64(doc.Totals.OutputTokens + delta.outputTokens)
	doc.Totals.CacheReadTokens = clampNonNegativeInt64(doc.Totals.CacheReadTokens + delta.cacheReadTokens)
	doc.Totals.CacheWriteTokens = clampNonNegativeInt64(doc.Totals.CacheWriteTokens + delta.cacheWriteTokens)
	doc.Totals.TotalTokens = clampNonNegativeInt64(doc.Totals.TotalTokens + delta.totalTokens)
	applyUsageFileCacheObservation(&doc.Totals.usageFileCacheObservation, delta.cacheObservation)

	doc.Models = applyUsageModelDelta(doc.Models, event, delta)

	date := at.UTC().Format("2006-01-02")
	for index := range doc.Daily {
		if doc.Daily[index].Date != date {
			continue
		}
		applyUsageDailyDelta(&doc.Daily[index], delta)
		doc.Daily[index].Models = applyUsageModelDelta(doc.Daily[index].Models, event, delta)
		return
	}
	item := usageFileDaily{Date: date}
	applyUsageDailyDelta(&item, delta)
	item.Models = applyUsageModelDelta(item.Models, event, delta)
	doc.Daily = append(doc.Daily, item)
}

// applyUsageModelDelta 只处理带模型名的 provider_call；回合事件没有模型，
// 不该造出一个空名的桶。
func applyUsageModelDelta(items []usageFileModel, event usageFileEvent, delta usageFileDelta) []usageFileModel {
	model := strings.TrimSpace(event.Model)
	if model == "" {
		return items
	}
	provider := strings.TrimSpace(event.Provider)
	for index := range items {
		if strings.TrimSpace(items[index].Model) != model || strings.TrimSpace(items[index].Provider) != provider {
			continue
		}
		applyUsageModelCounters(&items[index], delta)
		return items
	}
	if delta.totalTokens <= 0 && delta.providerCalls <= 0 {
		return items
	}
	item := usageFileModel{Model: model, Provider: provider}
	applyUsageModelCounters(&item, delta)
	return append(items, item)
}

func applyUsageModelCounters(item *usageFileModel, delta usageFileDelta) {
	if item == nil {
		return
	}
	item.ProviderCalls = clampNonNegativeInt64(item.ProviderCalls + delta.providerCalls)
	item.InputTokens = clampNonNegativeInt64(item.InputTokens + delta.inputTokens)
	item.OutputTokens = clampNonNegativeInt64(item.OutputTokens + delta.outputTokens)
	item.CacheReadTokens = clampNonNegativeInt64(item.CacheReadTokens + delta.cacheReadTokens)
	item.CacheWriteTokens = clampNonNegativeInt64(item.CacheWriteTokens + delta.cacheWriteTokens)
	item.TotalTokens = clampNonNegativeInt64(item.TotalTokens + delta.totalTokens)
	applyUsageFileCacheObservation(&item.usageFileCacheObservation, delta.cacheObservation)
}

func applyUsageDailyDelta(item *usageFileDaily, delta usageFileDelta) {
	if item == nil {
		return
	}
	item.ProviderCalls = clampNonNegativeInt64(item.ProviderCalls + delta.providerCalls)
	item.TurnsTotal = clampNonNegativeInt64(item.TurnsTotal + delta.turnsTotal)
	item.ValidTurnsTotal = clampNonNegativeInt64(item.ValidTurnsTotal + delta.validTurnsTotal)
	item.InvalidTurnsTotal = clampNonNegativeInt64(item.InvalidTurnsTotal + delta.invalidTurnsTotal)
	item.InputTokens = clampNonNegativeInt64(item.InputTokens + delta.inputTokens)
	item.OutputTokens = clampNonNegativeInt64(item.OutputTokens + delta.outputTokens)
	item.CacheReadTokens = clampNonNegativeInt64(item.CacheReadTokens + delta.cacheReadTokens)
	item.CacheWriteTokens = clampNonNegativeInt64(item.CacheWriteTokens + delta.cacheWriteTokens)
	item.TotalTokens = clampNonNegativeInt64(item.TotalTokens + delta.totalTokens)
	applyUsageFileCacheObservation(&item.usageFileCacheObservation, delta.cacheObservation)
}

func applyUsageFileCacheObservation(item *usageFileCacheObservation, delta usageFileCacheObservation) {
	if item == nil {
		return
	}
	item.CacheReadObservedCalls = clampNonNegativeInt64(item.CacheReadObservedCalls + delta.CacheReadObservedCalls)
	item.CacheReadUnknownCalls = clampNonNegativeInt64(item.CacheReadUnknownCalls + delta.CacheReadUnknownCalls)
	item.CacheWriteObservedCalls = clampNonNegativeInt64(item.CacheWriteObservedCalls + delta.CacheWriteObservedCalls)
	item.CacheWriteUnknownCalls = clampNonNegativeInt64(item.CacheWriteUnknownCalls + delta.CacheWriteUnknownCalls)
	item.CacheCompleteObservedCalls = clampNonNegativeInt64(item.CacheCompleteObservedCalls + delta.CacheCompleteObservedCalls)
	item.ObservedInputTokens = clampNonNegativeInt64(item.ObservedInputTokens + delta.ObservedInputTokens)
	item.ObservedCacheReadTokens = clampNonNegativeInt64(item.ObservedCacheReadTokens + delta.ObservedCacheReadTokens)
	item.CompleteInputTokens = clampNonNegativeInt64(item.CompleteInputTokens + delta.CompleteInputTokens)
	item.CompleteCacheReadTokens = clampNonNegativeInt64(item.CompleteCacheReadTokens + delta.CompleteCacheReadTokens)
	item.CompleteCacheWriteTokens = clampNonNegativeInt64(item.CompleteCacheWriteTokens + delta.CompleteCacheWriteTokens)
	item.UnknownPromptTokens = clampNonNegativeInt64(item.UnknownPromptTokens + delta.UnknownPromptTokens)
	item.LegacyUnknownCalls = clampNonNegativeInt64(item.LegacyUnknownCalls + delta.LegacyUnknownCalls)
	item.LegacyUnknownPromptTokens = clampNonNegativeInt64(item.LegacyUnknownPromptTokens + delta.LegacyUnknownPromptTokens)
	item.LegacyInputTokens = clampNonNegativeInt64(item.LegacyInputTokens + delta.LegacyInputTokens)
	item.LegacyCacheReadTokens = clampNonNegativeInt64(item.LegacyCacheReadTokens + delta.LegacyCacheReadTokens)
	item.LegacyCacheWriteTokens = clampNonNegativeInt64(item.LegacyCacheWriteTokens + delta.LegacyCacheWriteTokens)
}

func clampNonNegativeInt64(value int64) int64 {
	if value < 0 {
		return 0
	}
	return value
}
