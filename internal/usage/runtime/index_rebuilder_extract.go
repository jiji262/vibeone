package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
	"cursor/internal/usage/store"
)

func extractIndexFields(mediaType string, content []byte) (map[string][]string, error) {
	if base, ok := normalizedMediaType(mediaType); ok && base == usage.EvidenceMediaType {
		return extractEvidenceFields(content)
	}
	return extractBodyFields(mediaType, content)
}

func extractEvidenceFields(content []byte) (map[string][]string, error) {
	evidence, err := realtime.DecodeEvidence(content)
	if err != nil {
		return nil, fmt.Errorf("decode evidence container: %w", err)
	}
	fields := extractHeaders(evidence.CanonicalHeaders)
	if evidence.ContentEncoding != "" {
		return fields, nil
	}
	bodyFields, err := extractBodyFields(evidence.ContentType, evidence.Body)
	return mergeIndexFields(fields, bodyFields), err
}

func extractBodyFields(mediaType string, content []byte) (map[string][]string, error) {
	base, ok := normalizedMediaType(mediaType)
	if !ok {
		return map[string][]string{}, nil
	}
	switch base {
	case "application/json", "application/x-ndjson", "application/jsonl":
		if !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
			return nil, errors.New("usage index text artifact is invalid")
		}
	default:
		return map[string][]string{}, nil
	}
	if base == "application/json" {
		return extractJSONFields(content)
	}
	return extractJSONLinesFields(content)
}

func normalizedMediaType(value string) (string, bool) {
	base, _, err := mime.ParseMediaType(strings.TrimSpace(value))
	return strings.ToLower(base), err == nil
}

func isIndexableMediaType(value string) bool {
	base, ok := normalizedMediaType(value)
	return ok && slices.Contains([]string{"application/json", "application/x-ndjson", "application/jsonl",
		usage.EvidenceMediaType}, base)
}

func extractJSONLinesFields(content []byte) (map[string][]string, error) {
	fields := make(map[string][]string)
	for _, line := range bytes.Split(content, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		item, err := extractJSONFields(line)
		if err != nil {
			return nil, fmt.Errorf("parse JSON lines evidence: %w", err)
		}
		mergeIndexFields(fields, item)
	}
	return fields, nil
}

func extractJSONFields(content []byte) (map[string][]string, error) {
	decoder := json.NewDecoder(bytes.NewReader(content))
	decoder.UseNumber()
	var value, extra any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("parse JSON evidence: %w", err)
	}
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("usage index JSON has trailing data")
	}
	fields := make(map[string][]string)
	walkIndexValue(value, "", fields)
	return fields, nil
}

func walkIndexValue(value any, role string, fields map[string][]string) {
	switch value := value.(type) {
	case map[string]any:
		walkIndexObject(value, role, fields)
	case []any:
		for _, item := range value {
			walkIndexValue(item, role, fields)
		}
	}
}

func walkIndexObject(object map[string]any, inheritedRole string, fields map[string][]string) {
	role := indexRole(object, inheritedRole)
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		value := object[key]
		if sensitiveIndexKey(key) {
			continue
		}
		if strings.EqualFold(key, "headers") {
			mergeIndexFields(fields, extractHeadersValue(value))
			continue
		}
		if field := indexField(key, role); field != "" {
			appendIndexValue(fields, field, value)
		}
		nextRole := role
		if isToolKey(key) {
			nextRole = "tool"
		}
		walkIndexValue(value, nextRole, fields)
	}
}

func indexRole(object map[string]any, inherited string) string {
	for _, key := range []string{"role", "type"} {
		if value, ok := object[key].(string); ok {
			switch strings.ToLower(value) {
			case "user", "input", "prompt":
				return "prompt"
			case "assistant", "response", "output", "completion":
				return "response"
			case "tool", "tool_use", "tool_call", "tool_result", "function_call", "function_result":
				return "tool"
			}
		}
	}
	return inherited
}

func indexField(key, role string) string {
	switch strings.ToLower(key) {
	case "prompt", "user_prompt", "input_text", "instructions":
		return store.SearchFieldPrompt
	case "response", "completion", "output_text":
		return store.SearchFieldResponse
	case "error", "error_message", "failure":
		return store.SearchFieldError
	case "raw_json":
		return store.SearchFieldRawJSON
	case "tool", "tool_name", "tool_input", "tool_output":
		return store.SearchFieldTool
	case "content", "text", "message":
		switch role {
		case "prompt":
			return store.SearchFieldPrompt
		case "response":
			return store.SearchFieldResponse
		case "tool":
			return store.SearchFieldTool
		}
	case "name":
		if role == "tool" {
			return store.SearchFieldTool
		}
	}
	return ""
}

func isToolKey(key string) bool {
	switch strings.ToLower(key) {
	case "tool", "tools", "tool_calls", "function", "function_call":
		return true
	}
	return false
}

func appendIndexValue(fields map[string][]string, field string, value any) {
	switch value := value.(type) {
	case string:
		fields[field] = append(fields[field], value)
	case []any:
		for _, item := range value {
			appendIndexValue(fields, field, item)
		}
	}
}

func extractHeaders(content []byte) map[string][]string {
	var value any
	if json.Unmarshal(content, &value) != nil {
		return map[string][]string{}
	}
	return extractHeadersValue(value)
}

func extractHeadersValue(value any) map[string][]string {
	fields := make(map[string][]string)
	switch headers := value.(type) {
	case map[string]any:
		for name, headerValue := range headers {
			appendSafeHeader(fields, name, headerValue)
		}
	case []any:
		for _, item := range headers {
			header, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name, _ := header["name"].(string)
			appendSafeHeader(fields, name, header["values"])
		}
	}
	return fields
}

func appendSafeHeader(fields map[string][]string, name string, value any) {
	if !safeHeaderName(name) {
		return
	}
	switch value := value.(type) {
	case string:
		fields[store.SearchFieldHeader] = append(fields[store.SearchFieldHeader], name+": "+value)
	case []any:
		for _, item := range value {
			appendSafeHeader(fields, name, item)
		}
	}
}

func safeHeaderName(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "accept", "anthropic-beta", "anthropic-version", "content-encoding", "content-type", "user-agent", "x-correlation-id", "x-request-id":
		return true
	}
	return false
}

func mergeIndexFields(target, source map[string][]string) map[string][]string {
	for field, values := range source {
		target[field] = append(target[field], values...)
	}
	return target
}
