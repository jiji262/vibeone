package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"cursor/internal/appdata"
)

func loadBridgeCursor() (string, error) {
	if err := appdata.EnsureAssistantHome(); err != nil {
		return "", err
	}
	file, err := appdata.SecureOpenFile(bridgeCursorRelativePath(), os.O_RDONLY, appdata.UsageFileMode())
	if os.IsNotExist(err) {
		return "0", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, bridgeCursorMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("read usage bridge cursor")
	}
	if len(data) > bridgeCursorMaxBytes {
		return "0", nil
	}
	cursor, err := decodeBridgeCursor(data)
	if err != nil {
		return "0", nil
	}
	return cursor, nil
}

func decodeBridgeCursor(data []byte) (string, error) {
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	cursor, err := readBridgeCursorObject(decoder)
	if err != nil {
		return "", err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	_, err = parseBridgeCursor(cursor)
	return cursor, err
}

func readBridgeCursorObject(decoder *json.Decoder) (string, error) {
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') || !decoder.More() {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	key, err := decoder.Token()
	if err != nil || key != "cursor" {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	var cursor string
	if err := decoder.Decode(&cursor); err != nil || decoder.More() {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') {
		return "", fmt.Errorf("usage bridge cursor is invalid")
	}
	return cursor, nil
}

func storeBridgeCursor(cursor string) error {
	if _, err := parseBridgeCursor(cursor); err != nil {
		return err
	}
	if err := appdata.EnsureAssistantHome(); err != nil {
		return err
	}
	file, temporary, err := appdata.SecureCreateTemp(bridgeCursorTempDir(), "bridge-cursor")
	if err != nil {
		return err
	}
	remove := true
	defer func() {
		_ = file.Close()
		if remove {
			_ = appdata.SecureRemove(temporary)
		}
	}()
	data, _ := json.Marshal(struct {
		Cursor string `json:"cursor"`
	}{Cursor: cursor})
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := appdata.FinalizeUsageAtomic(temporary, bridgeCursorRelativePath()); err != nil {
		return err
	}
	remove = false
	return nil
}
