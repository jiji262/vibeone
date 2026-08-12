package legacy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
)

func rejectDuplicateJSONKeys(ctx context.Context, body []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := walkJSONValue(ctx, decoder); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("legacy usage JSON has trailing data")
	}
	return nil
}

func walkJSONValue(ctx context.Context, decoder *json.Decoder) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		return walkJSONObject(ctx, decoder)
	case '[':
		for decoder.More() {
			if err := walkJSONValue(ctx, decoder); err != nil {
				return err
			}
		}
		_, err := decoder.Token()
		return err
	default:
		return fmt.Errorf("invalid legacy usage delimiter %q", delimiter)
	}
}

func walkJSONObject(ctx context.Context, decoder *json.Decoder) error {
	seen := map[string]struct{}{}
	for decoder.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return fmt.Errorf("legacy usage object key is not a string")
		}
		if _, exists := seen[key]; exists {
			return fmt.Errorf("duplicate legacy usage key %q", key)
		}
		seen[key] = struct{}{}
		if err := walkJSONValue(ctx, decoder); err != nil {
			return err
		}
	}
	_, err := decoder.Token()
	return err
}
