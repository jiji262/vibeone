package legacy

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

type document struct {
	SchemaVersion int
	Daily         []daily
	RecentEvents  []recentEvent
}

type daily struct {
	Date     string
	Counters counters
}

type counters struct {
	ProviderCalls, TurnsTotal, ValidTurnsTotal, InvalidTurnsTotal             int64
	InputTokens, OutputTokens, CacheReadTokens, CacheWriteTokens, TotalTokens int64
}

type recentEvent struct {
	EventID string
	Kind    string
	At      time.Time
}

func parseDocument(ctx context.Context, body []byte) (document, error) {
	if err := rejectDuplicateJSONKeys(ctx, body); err != nil {
		return document{}, err
	}
	root, err := requiredObject(ctx, body, "legacy usage root")
	if err != nil {
		return document{}, err
	}
	if err := rejectUnknown(root, "schema_version", "updated_at", "totals", "daily", "recent_events", "event_index"); err != nil {
		return document{}, err
	}
	versionValue, err := schemaVersion(root)
	if err != nil || (versionValue != 1 && versionValue != 2) {
		return document{}, fmt.Errorf("unsupported legacy usage schema %d", versionValue)
	}
	if raw, present := root["updated_at"]; versionValue == 2 || present {
		if _, err := requiredTime(map[string]json.RawMessage{"updated_at": raw}, "updated_at"); err != nil {
			return document{}, err
		}
	}
	if _, err := parseCounters(ctx, root, "totals"); err != nil {
		return document{}, err
	}
	daily, err := parseDaily(ctx, root["daily"])
	if err != nil {
		return document{}, err
	}
	version := int(versionValue)
	events, err := parseEvents(ctx, root["recent_events"], version)
	if err != nil {
		return document{}, err
	}
	if raw, ok := root["event_index"]; ok {
		if _, err := requiredObject(ctx, raw, "event_index"); err != nil {
			return document{}, err
		}
	}
	return document{SchemaVersion: version, Daily: daily, RecentEvents: events}, nil
}

func schemaVersion(root map[string]json.RawMessage) (int64, error) {
	raw, present := root["schema_version"]
	if !present {
		return 1, nil
	}
	if string(raw) == "null" {
		return 0, fmt.Errorf("invalid schema_version")
	}
	var version int64
	if err := json.Unmarshal(raw, &version); err != nil {
		return 0, fmt.Errorf("invalid schema_version")
	}
	return version, nil
}

func parseDaily(ctx context.Context, raw json.RawMessage) ([]daily, error) {
	items, err := requiredArray(ctx, raw, "daily")
	if err != nil {
		return nil, err
	}
	if len(items) > maxLegacyDailyCount {
		return nil, fmt.Errorf("legacy daily record count exceeds limit")
	}
	seen := make(map[string]struct{}, len(items))
	result := make([]daily, 0, len(items))
	for _, raw := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		item, err := parseDailyItem(ctx, raw)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[item.Date]; exists {
			return nil, fmt.Errorf("duplicate legacy daily date %q", item.Date)
		}
		seen[item.Date] = struct{}{}
		result = append(result, item)
	}
	return result, nil
}

func parseDailyItem(ctx context.Context, raw json.RawMessage) (daily, error) {
	object, err := requiredObject(ctx, raw, "daily record")
	if err != nil {
		return daily{}, err
	}
	if err := rejectUnknown(object, append([]string{"date"}, counterKeys[:]...)...); err != nil {
		return daily{}, err
	}
	date, err := requiredString(object, "date")
	if err != nil || !validDate(date) {
		return daily{}, fmt.Errorf("invalid legacy daily date %q", date)
	}
	values, err := parseCounters(ctx, object, "daily record")
	if err != nil {
		return daily{}, err
	}
	return daily{Date: date, Counters: values}, nil
}

func parseEvents(ctx context.Context, raw json.RawMessage, version int) ([]recentEvent, error) {
	items, err := requiredArray(ctx, raw, "recent_events")
	if err != nil {
		return nil, err
	}
	if len(items) > maxLegacyRecentEvents {
		return nil, fmt.Errorf("legacy recent event count exceeds limit")
	}
	seen := make(map[string]struct{}, len(items))
	result := make([]recentEvent, 0, len(items))
	for _, raw := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		item, err := parseEvent(ctx, raw, version)
		if err != nil {
			return nil, err
		}
		if _, exists := seen[item.EventID]; exists {
			return nil, fmt.Errorf("duplicate legacy event ID %q", item.EventID)
		}
		seen[item.EventID] = struct{}{}
		result = append(result, item)
	}
	return result, nil
}

func parseEvent(ctx context.Context, raw json.RawMessage, version int) (recentEvent, error) {
	object, err := requiredObject(ctx, raw, "recent event")
	if err != nil {
		return recentEvent{}, err
	}
	id, err := requiredString(object, "event_id")
	if err != nil {
		return recentEvent{}, err
	}
	at, err := requiredTime(object, "at")
	if err != nil {
		return recentEvent{}, err
	}
	kind := "provider_call"
	if rawKind, ok := object["kind"]; ok {
		kind, err = decodeString(rawKind, "kind")
		if err != nil {
			return recentEvent{}, err
		}
	} else if version == 2 {
		return recentEvent{}, fmt.Errorf("recent event requires kind")
	}
	return recentEvent{EventID: id, Kind: kind, At: at.UTC()}, nil
}

func parseCounters(ctx context.Context, object map[string]json.RawMessage, name string) (counters, error) {
	if name == "totals" {
		var err error
		object, err = requiredObject(ctx, object[name], name)
		if err != nil {
			return counters{}, err
		}
		if err := rejectUnknown(object, counterKeys[:]...); err != nil {
			return counters{}, err
		}
	}
	values := make([]int64, 9)
	for index, key := range counterKeys {
		value, err := requiredInt(object, key)
		if err != nil || value < 0 {
			return counters{}, fmt.Errorf("%s requires non-negative %s", name, key)
		}
		values[index] = value
	}
	result := counters{ProviderCalls: values[0], TurnsTotal: values[1], ValidTurnsTotal: values[2], InvalidTurnsTotal: values[3], InputTokens: values[4], OutputTokens: values[5], CacheReadTokens: values[6], CacheWriteTokens: values[7], TotalTokens: values[8]}
	if err := result.validate(name); err != nil {
		return counters{}, err
	}
	return result, nil
}

var counterKeys = [...]string{"provider_calls", "turns_total", "valid_turns_total", "invalid_turns_total", "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "total_tokens"}

func (values counters) validate(name string) error {
	if values.ValidTurnsTotal > values.TurnsTotal || values.InvalidTurnsTotal > values.TurnsTotal || values.ValidTurnsTotal > math.MaxInt64-values.InvalidTurnsTotal || values.ValidTurnsTotal+values.InvalidTurnsTotal != values.TurnsTotal {
		return fmt.Errorf("%s turn totals are inconsistent", name)
	}
	tokens := []int64{values.InputTokens, values.OutputTokens, values.CacheReadTokens, values.CacheWriteTokens}
	total := int64(0)
	for _, value := range tokens {
		if total > math.MaxInt64-value {
			return fmt.Errorf("%s token total overflows", name)
		}
		total += value
	}
	if total != values.TotalTokens {
		return fmt.Errorf("%s token total is inconsistent", name)
	}
	return nil
}
