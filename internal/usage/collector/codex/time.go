package codex

import (
	"encoding/json"
	"strconv"
	"time"
)

func timestampMillis(value string) (int64, bool) {
	at, ok := parseTimestamp(value)
	return at.UnixMilli(), ok
}

func parseTimestamp(value string) (time.Time, bool) {
	at, err := time.Parse(time.RFC3339Nano, value)
	return at.UTC(), err == nil
}

func epochMillis(raw json.RawMessage) int64 {
	var number json.Number
	if json.Unmarshal(raw, &number) != nil {
		var text string
		if json.Unmarshal(raw, &text) != nil {
			return 0
		}
		number = json.Number(text)
	}
	value, err := strconv.ParseFloat(number.String(), 64)
	if err != nil {
		return 0
	}
	millis := int64(value)
	if millis > 0 && millis < 1_000_000_000_000 {
		millis *= 1000
	}
	return millis
}
