package legacy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

func requiredObject(ctx context.Context, raw json.RawMessage, name string) (map[string]json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, fmt.Errorf("%s must be an object", name)
	}
	var object map[string]json.RawMessage
	if err := decodeContext(ctx, raw, &object); err != nil || object == nil {
		return nil, fmt.Errorf("%s must be an object", name)
	}
	return object, nil
}

func requiredArray(ctx context.Context, raw json.RawMessage, name string) ([]json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, fmt.Errorf("%s must be an array", name)
	}
	var items []json.RawMessage
	if err := decodeContext(ctx, raw, &items); err != nil || items == nil {
		return nil, fmt.Errorf("%s must be an array", name)
	}
	return items, nil
}

func requiredString(object map[string]json.RawMessage, key string) (string, error) {
	raw, ok := object[key]
	if !ok {
		return "", fmt.Errorf("missing %s", key)
	}
	return decodeString(raw, key)
}

func requiredInt(object map[string]json.RawMessage, key string) (int64, error) {
	raw, ok := object[key]
	if !ok || string(raw) == "null" {
		return 0, fmt.Errorf("missing %s", key)
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil {
		return 0, fmt.Errorf("invalid %s", key)
	}
	return value, nil
}

func requiredTime(object map[string]json.RawMessage, key string) (time.Time, error) {
	value, err := requiredString(object, key)
	if err != nil {
		return time.Time{}, err
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid %s", key)
	}
	return parsed.UTC(), nil
}

func decodeString(raw json.RawMessage, key string) (string, error) {
	if string(raw) == "null" {
		return "", fmt.Errorf("invalid %s", key)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil || strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("invalid %s", key)
	}
	return value, nil
}

func rejectUnknown(object map[string]json.RawMessage, allowed ...string) error {
	known := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		known[key] = struct{}{}
	}
	for key := range object {
		if _, ok := known[key]; !ok {
			return fmt.Errorf("unknown legacy usage field %q", key)
		}
	}
	return nil
}

func validDate(value string) bool {
	parsed, err := time.Parse("2006-01-02", value)
	return err == nil && parsed.Format("2006-01-02") == value
}

func decodeContext(ctx context.Context, raw []byte, target any) error {
	decoder := json.NewDecoder(&contextReader{ctx: ctx, reader: bytes.NewReader(raw)})
	return decoder.Decode(target)
}

type contextReader struct {
	ctx    context.Context
	reader *bytes.Reader
}

func (reader *contextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}
