package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	maxExporterSnapshotJSONDepth  = 32
	maxExporterSnapshotJSONTokens = 100_000
)

func rejectDuplicateExporterSnapshotJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	tokens := 0
	if err := readUniqueExporterSnapshotJSON(decoder, 0, &tokens); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return errors.New("exporter snapshot catalog entry has trailing JSON")
	}
	return nil
}

func readUniqueExporterSnapshotJSON(decoder *json.Decoder, depth int, tokens *int) error {
	if depth > maxExporterSnapshotJSONDepth || *tokens >= maxExporterSnapshotJSONTokens {
		return errors.New("exporter snapshot catalog JSON exceeds complexity limit")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	*tokens++
	delimiter, compound := token.(json.Delim)
	if !compound {
		return nil
	}
	switch delimiter {
	case '{':
		return readUniqueExporterSnapshotObject(decoder, depth, tokens)
	case '[':
		return readUniqueExporterSnapshotArray(decoder, depth, tokens)
	default:
		return fmt.Errorf("unexpected exporter snapshot JSON delimiter %q", delimiter)
	}
}

func readUniqueExporterSnapshotObject(decoder *json.Decoder, depth int, tokens *int) error {
	seen := make(map[string]struct{})
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := keyToken.(string)
		if !ok {
			return errors.New("exporter snapshot catalog object key is invalid")
		}
		if _, duplicate := seen[key]; duplicate {
			return errors.New("exporter snapshot catalog object contains duplicate field")
		}
		seen[key] = struct{}{}
		if err := readUniqueExporterSnapshotJSON(decoder, depth+1, tokens); err != nil {
			return err
		}
	}
	_, err := decoder.Token()
	return err
}

func readUniqueExporterSnapshotArray(decoder *json.Decoder, depth int, tokens *int) error {
	for decoder.More() {
		if err := readUniqueExporterSnapshotJSON(decoder, depth+1, tokens); err != nil {
			return err
		}
	}
	_, err := decoder.Token()
	return err
}
