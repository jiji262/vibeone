package runtime

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"unicode/utf8"

	"cursor/internal/usage/realtime"
	"cursor/internal/usage/store"
)

const (
	maxIncrementalDocumentBytes = 64 << 10
	maxIncrementalLineBytes     = 8 << 20
	incrementalReadBufferBytes  = 64 << 10
)

type incrementalDocumentEmitter func(store.SearchIndexDocument) error

func streamIncrementalDocuments(ctx context.Context, mediaType string, source io.Reader, emit incrementalDocumentEmitter) error {
	if ctx == nil || source == nil || emit == nil {
		return errors.New("usage incremental extractor dependencies are required")
	}
	base, ok := normalizedMediaType(mediaType)
	if !ok {
		return nil
	}
	ordinal := int64(0)
	switch base {
	case "application/x-ndjson", "application/jsonl":
		return streamJSONLinesDocuments(ctx, source, &ordinal, emit)
	case "application/json", realtime.EvidenceMediaType:
		content, err := readIncrementalSingleton(ctx, source)
		if err != nil {
			return err
		}
		fields, err := extractIndexFields(mediaType, content)
		if err != nil {
			return err
		}
		if base == "application/json" {
			fields[store.SearchFieldRawJSON] = append(fields[store.SearchFieldRawJSON], string(content))
		}
		return emitIncrementalFields(fields, &ordinal, emit)
	default:
		return nil
	}
}

func streamJSONLinesDocuments(ctx context.Context, source io.Reader, ordinal *int64, emit incrementalDocumentEmitter) error {
	reader := bufio.NewReaderSize(contextLimitedReader{ctx: ctx, reader: source}, incrementalReadBufferBytes)
	for {
		line, err := readIncrementalLine(reader)
		if len(bytes.TrimSpace(line)) > 0 {
			if extractErr := emitIncrementalJSONLine(line, ordinal, emit); extractErr != nil {
				return extractErr
			}
		}
		if errors.Is(err, io.EOF) {
			return contextError(ctx)
		}
		if err != nil {
			return err
		}
	}
}

func readIncrementalLine(reader *bufio.Reader) ([]byte, error) {
	line := make([]byte, 0, incrementalReadBufferBytes)
	for {
		fragment, err := reader.ReadSlice('\n')
		if len(line)+len(fragment) > maxIncrementalLineBytes {
			return nil, fmt.Errorf("usage search JSON line exceeds %d bytes", maxIncrementalLineBytes)
		}
		line = append(line, fragment...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return line, err
	}
}

func emitIncrementalJSONLine(line []byte, ordinal *int64, emit incrementalDocumentEmitter) error {
	line = bytes.TrimSpace(line)
	if !utf8.Valid(line) || bytes.IndexByte(line, 0) >= 0 {
		return errors.New("usage index text artifact is invalid")
	}
	fields, err := extractJSONFields(line)
	if err != nil {
		return fmt.Errorf("parse JSON lines evidence: %w", err)
	}
	fields[store.SearchFieldRawJSON] = append(fields[store.SearchFieldRawJSON], string(line))
	return emitIncrementalFields(fields, ordinal, emit)
}

func emitIncrementalFields(fields map[string][]string, ordinal *int64, emit incrementalDocumentEmitter) error {
	keys := make([]string, 0, len(fields))
	for field := range fields {
		keys = append(keys, field)
	}
	sort.Strings(keys)
	for _, field := range keys {
		for _, value := range fields[field] {
			if err := emitIncrementalValue(field, safeIndexText(value), ordinal, emit); err != nil {
				return err
			}
		}
	}
	return nil
}

func emitIncrementalValue(field, value string, ordinal *int64, emit incrementalDocumentEmitter) error {
	for value != "" {
		part, rest := splitIncrementalText(value)
		if err := emit(store.SearchIndexDocument{Field: field, Text: part, SourceOrdinal: *ordinal}); err != nil {
			return err
		}
		*ordinal = *ordinal + 1
		value = rest
	}
	return nil
}

func splitIncrementalText(value string) (string, string) {
	if len(value) <= maxIncrementalDocumentBytes {
		return value, ""
	}
	end := maxIncrementalDocumentBytes
	for end > 0 && !utf8.ValidString(value[:end]) {
		end--
	}
	return value[:end], value[end:]
}

func readIncrementalSingleton(ctx context.Context, source io.Reader) ([]byte, error) {
	content := bytes.NewBuffer(make([]byte, 0, incrementalReadBufferBytes))
	reader := contextLimitedReader{ctx: ctx, reader: source}
	buffer := make([]byte, incrementalReadBufferBytes)
	for {
		count, err := reader.Read(buffer)
		if content.Len()+count > maxIncrementalLineBytes {
			return nil, fmt.Errorf("usage search singleton exceeds %d bytes", maxIncrementalLineBytes)
		}
		_, _ = content.Write(buffer[:count])
		if errors.Is(err, io.EOF) {
			return content.Bytes(), contextError(ctx)
		}
		if err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, io.ErrNoProgress
		}
	}
}
