package realtime

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"cursor/internal/appdata"
	"cursor/internal/filelock"
	"github.com/google/uuid"
)

var producerStateOpenMu sync.Mutex

func loadProducerState(path string) (producerState, error) {
	relative, err := producerStateRelative(path)
	if err != nil {
		return producerState{}, err
	}
	file, err := appdata.SecureOpenFile(relative, os.O_RDONLY, 0)
	if os.IsNotExist(err) {
		return producerState{}, nil
	}
	if err != nil {
		return producerState{}, err
	}
	data, err := io.ReadAll(file)
	closeErr := file.Close()
	if err != nil {
		return producerState{}, err
	}
	if closeErr != nil {
		return producerState{}, closeErr
	}
	var state producerState
	if err := json.Unmarshal(data, &state); err != nil {
		return producerState{}, fmt.Errorf("decode producer state: %w", err)
	}
	if _, err := uuid.Parse(state.ProducerID); err != nil {
		return producerState{}, fmt.Errorf("invalid producer ID: %w", err)
	}
	return state, nil
}

func reserveProducerState(path string, state *producerState, amount uint64) error {
	limit := uint64(math.MaxInt64)
	if amount == 0 || amount > limit || state.ReservedThrough > limit-amount {
		return fmt.Errorf("producer sequence lease exhausted")
	}
	state.ReservedThrough += amount
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeProducerState(path, data)
}

func writeProducerState(path string, data []byte) error {
	relative, err := producerStateRelative(path)
	if err != nil {
		return err
	}
	directory := filepath.Dir(relative)
	if err := appdata.EnsureUsageSubdir(directory); err != nil {
		return err
	}
	temp, tempRelative, err := appdata.SecureCreateTemp(directory, ".producer")
	if err != nil {
		return err
	}
	defer appdata.SecureRemove(tempRelative)
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return appdata.FinalizeUsageAtomic(tempRelative, relative)
}

func acquireProducerStateLock(path string) (*filelock.Lock, error) {
	producerStateOpenMu.Lock()
	defer producerStateOpenMu.Unlock()
	relative, err := producerStateRelative(path + ".lock")
	if err != nil {
		return nil, err
	}
	if err := appdata.EnsureUsageSubdir(filepath.Dir(relative)); err != nil {
		return nil, fmt.Errorf("prepare producer lock directory: %w", err)
	}
	file, err := appdata.SecureOpenFile(relative, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("secure-open producer lock %s: %w", relative, err)
	}
	lock, err := filelock.AcquireFile(file)
	closeErr := file.Close()
	if err != nil {
		return nil, fmt.Errorf("lock producer state file %s: %w", relative, err)
	}
	if closeErr != nil {
		lock.Release()
		return nil, fmt.Errorf("close producer lock %s: %w", relative, closeErr)
	}
	return lock, nil
}

func producerStateRelative(path string) (string, error) {
	relative, err := filepath.Rel(appdata.UsageDataRootPath(), path)
	outside := relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator))
	if err != nil || filepath.IsAbs(relative) || outside {
		return "", fmt.Errorf("producer state outside usage root: %s", path)
	}
	return relative, nil
}
