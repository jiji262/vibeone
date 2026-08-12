package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
)

const (
	intentDocumentVersion  = 1
	intentDocumentMaxBytes = 4096
)

// AgentIntent is the versioned durable desired state for agent registration.
type AgentIntent struct {
	Version int  `json:"version"`
	Enabled bool `json:"enabled"`
}

// IntentStore owns the durable desired state for the background usage agent.
type IntentStore struct{}

func NewIntentStore() *IntentStore { return new(IntentStore) }

func (store *IntentStore) Desired(ctx context.Context) (bool, error) {
	var desired bool
	err := store.withControlLock(ctx, func() error {
		var err error
		desired, err = store.desiredLocked()
		return err
	})
	return desired, err
}

func (store *IntentStore) SetDesired(ctx context.Context, desired bool) error {
	return store.withControlLock(ctx, func() error { return store.writeLocked(desired) })
}

func (store *IntentStore) withControlLock(ctx context.Context, operation func() error) error {
	if store == nil || ctx == nil || operation == nil {
		return fmt.Errorf("usage agent intent store is not configured")
	}
	if err := appdata.EnsureAssistantHome(); err != nil {
		return fmt.Errorf("prepare usage agent intent: %w", err)
	}
	lock, err := acquireIntentControlLock(ctx)
	if err != nil {
		return fmt.Errorf("lock usage agent intent: %w", err)
	}
	return errors.Join(operation(), lock.Release())
}

func acquireIntentControlLock(ctx context.Context) (*filelock.Lock, error) {
	relative, err := intentUsageRelative(appdata.UsageAgentControlLockPath())
	if err != nil {
		return nil, err
	}
	file, err := appdata.SecureOpenFile(relative, os.O_CREATE|os.O_RDWR, appdata.UsageFileMode())
	if err != nil {
		return nil, err
	}
	lock, lockErr := filelock.AcquireFileContext(ctx, file)
	closeErr := file.Close()
	if lockErr != nil {
		return nil, errors.Join(lockErr, closeErr)
	}
	if closeErr != nil {
		return nil, errors.Join(closeErr, lock.Release())
	}
	return lock, nil
}

func (store *IntentStore) desiredLocked() (bool, error) {
	relative, err := intentUsageRelative(appdata.UsageAgentIntentPath())
	if err != nil {
		return false, err
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, appdata.UsageFileMode())
	if errors.Is(err, os.ErrNotExist) {
		if err := store.writeLocked(true); err != nil {
			return false, fmt.Errorf("materialize default usage agent intent: %w", err)
		}
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("open usage agent intent: %w", err)
	}
	document, readErr := readIntentDocument(file)
	closeErr := file.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return false, fmt.Errorf("read usage agent intent: %w", err)
	}
	return document.Enabled, nil
}

func readIntentDocument(reader io.Reader) (AgentIntent, error) {
	data, err := io.ReadAll(io.LimitReader(reader, intentDocumentMaxBytes+1))
	if err != nil {
		return AgentIntent{}, err
	}
	if len(data) > intentDocumentMaxBytes {
		return AgentIntent{}, fmt.Errorf("intent document exceeds %d bytes", intentDocumentMaxBytes)
	}
	return decodeIntentDocument(data)
}

func decodeIntentDocument(data []byte) (AgentIntent, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return AgentIntent{}, fmt.Errorf("intent document must be an object")
	}
	document, seen, err := decodeIntentFields(decoder)
	if err != nil {
		return AgentIntent{}, err
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || seen != 3 {
		return AgentIntent{}, fmt.Errorf("intent document is incomplete")
	}
	if token, err := decoder.Token(); err != io.EOF || token != nil {
		return AgentIntent{}, fmt.Errorf("intent document has trailing data")
	}
	return document, nil
}

func decodeIntentFields(decoder *json.Decoder) (AgentIntent, uint8, error) {
	var document AgentIntent
	var seen uint8
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return document, seen, err
		}
		name, ok := key.(string)
		if !ok {
			return document, seen, fmt.Errorf("intent field name is invalid")
		}
		bit := intentFieldBit(name)
		if bit == 0 || seen&bit != 0 {
			return document, seen, fmt.Errorf("intent field is unknown or duplicated")
		}
		seen |= bit
		if err := decodeIntentField(decoder, name, &document); err != nil {
			return document, seen, err
		}
	}
	return document, seen, nil
}

func intentFieldBit(name string) uint8 {
	switch name {
	case "version":
		return 1
	case "enabled":
		return 2
	default:
		return 0
	}
}

func decodeIntentField(decoder *json.Decoder, name string, document *AgentIntent) error {
	if name == "enabled" {
		value, err := decoder.Token()
		enabled, ok := value.(bool)
		if err != nil || !ok {
			return fmt.Errorf("intent desired state is invalid")
		}
		document.Enabled = enabled
		return nil
	}
	var version json.Number
	if err := decoder.Decode(&version); err != nil || version.String() != "1" {
		return fmt.Errorf("intent version is unsupported")
	}
	document.Version = intentDocumentVersion
	return nil
}

func (store *IntentStore) writeLocked(desired bool) error {
	document := AgentIntent{Version: intentDocumentVersion, Enabled: desired}
	data, err := json.Marshal(document)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	file, temporary, err := appdata.SecureCreateTemp(".", "agent-intent")
	if err != nil {
		return fmt.Errorf("create usage agent intent: %w", err)
	}
	if err := writeIntentTemporary(file, data); err != nil {
		_ = appdata.SecureRemove(temporary)
		return err
	}
	final, err := intentUsageRelative(appdata.UsageAgentIntentPath())
	if err != nil {
		_ = appdata.SecureRemove(temporary)
		return err
	}
	if err := appdata.FinalizeUsageAtomic(temporary, final); err != nil {
		_ = appdata.SecureRemove(temporary)
		return fmt.Errorf("publish usage agent intent: %w", err)
	}
	return nil
}

func writeIntentTemporary(file *os.File, data []byte) error {
	if _, err := file.Write(data); err != nil {
		return errors.Join(err, file.Close())
	}
	if err := file.Sync(); err != nil {
		return errors.Join(err, file.Close())
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close usage agent intent: %w", err)
	}
	return nil
}

func intentUsageRelative(path string) (string, error) {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), path)
	outside := relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))
	if err != nil || filepath.IsAbs(relative) || outside || relative == "." {
		return "", fmt.Errorf("usage agent intent path escapes usage root")
	}
	return relative, nil
}
