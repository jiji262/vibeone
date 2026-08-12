package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

func validateClaudeJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return errors.New("decode Claude original exporter settings")
	}
	if err := validateJSONObject(decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != nil {
		return errors.New("decode Claude original exporter settings")
	}
	if token, err := decoder.Token(); err != io.EOF || token != nil {
		return errors.New("decode Claude original exporter settings")
	}
	return nil
}

func validateJSONObject(decoder *json.Decoder) error {
	seen := map[string]struct{}{}
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return errors.New("decode Claude original exporter settings")
		}
		key, ok := token.(string)
		if !ok {
			return errors.New("decode Claude original exporter settings")
		}
		if _, exists := seen[key]; exists {
			return errors.New("duplicate Claude settings key")
		}
		seen[key] = struct{}{}
		if err := validateJSONValue(decoder); err != nil {
			return err
		}
	}
	return nil
}

func validateJSONArray(decoder *json.Decoder) error {
	for decoder.More() {
		if err := validateJSONValue(decoder); err != nil {
			return err
		}
	}
	_, err := decoder.Token()
	return err
}

func validateJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return errors.New("decode Claude original exporter settings")
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delimiter {
	case '{':
		if err := validateJSONObject(decoder); err != nil {
			return err
		}
	case '[':
		return validateJSONArray(decoder)
	default:
		return errors.New("decode Claude original exporter settings")
	}
	_, err = decoder.Token()
	return err
}
