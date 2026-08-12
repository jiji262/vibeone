package store

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"cursor/internal/appdata"
)

const (
	mutationCancelTimeout = time.Second
	mutationDeadline      = 100 * time.Millisecond
)

func assertCanceledMutation(t *testing.T, call func(context.Context) error) {
	t.Helper()
	assertCanceledMutationAfter(t, call, func() {})
}

func assertCanceledMutationAfter(t *testing.T, call func(context.Context) error, beforeCancel func()) {
	t.Helper()
	usageMutationMu.Lock()
	locked := true
	defer func() {
		if locked {
			usageMutationMu.Unlock()
		}
	}()
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- call(ctx) }()
	beforeCancel()
	cancel()
	err, returned := waitMutationResult(result)
	usageMutationMu.Unlock()
	locked = false
	if !returned {
		var completed bool
		err, completed = waitMutationResult(result)
		if !completed {
			t.Fatal("canceled mutation did not terminate after lock release")
		}
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("canceled mutation error = %v", err)
	}
	if !returned {
		t.Error("canceled mutation remained blocked on the global mutation lock")
	}
}

func assertMutationDeadlineAfter(t *testing.T, call func(context.Context) error, beforeDeadline func()) {
	t.Helper()
	usageMutationMu.Lock()
	locked := true
	defer func() {
		if locked {
			usageMutationMu.Unlock()
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), mutationDeadline)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- call(ctx) }()
	beforeDeadline()
	err, returned := waitMutationResult(result)
	usageMutationMu.Unlock()
	locked = false
	if !returned {
		var completed bool
		err, completed = waitMutationResult(result)
		if !completed {
			t.Fatal("deadline mutation did not terminate after lock release")
		}
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("deadline mutation error = %v", err)
	}
	if !returned {
		t.Error("deadline mutation remained blocked on the global mutation lock")
	}
}

func waitMutationResult(result <-chan error) (error, bool) {
	select {
	case err := <-result:
		return err, true
	case <-time.After(mutationCancelTimeout):
		return nil, false
	}
}

func waitMutationSignal(t *testing.T, signal <-chan struct{}, stage string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(mutationCancelTimeout):
		t.Fatalf("mutation did not reach %s", stage)
	}
}

func assertTablesEmpty(t *testing.T, db *Store, tables ...string) {
	t.Helper()
	for _, table := range tables {
		if got := rowCount(t, db, table); got != 0 {
			t.Errorf("canceled mutation left %d rows in %s", got, table)
		}
	}
}

func assertNoCASFiles(t *testing.T) {
	t.Helper()
	assertNoRegularFiles(t, appdata.UsageBlobsRootPath(), "CAS")
}

func assertNoUsageFiles(t *testing.T) {
	t.Helper()
	assertNoCASFiles(t)
	assertNoRegularFiles(t, appdata.UsageTempRootPath(), "temporary usage")
}

func assertNoRegularFiles(t *testing.T, root, label string) {
	t.Helper()
	files := make([]string, 0)
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			files = append(files, path)
		}
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Errorf("canceled mutation left %s files: %v", label, files)
	}
}

type eofSignalReader struct {
	reader *bytes.Reader
	eof    chan struct{}
	once   sync.Once
}

func newEOFSignalReader(content []byte) *eofSignalReader {
	return &eofSignalReader{reader: bytes.NewReader(content), eof: make(chan struct{})}
}

func (reader *eofSignalReader) Read(buffer []byte) (int, error) {
	count, err := reader.reader.Read(buffer)
	if errors.Is(err, io.EOF) {
		reader.once.Do(func() { close(reader.eof) })
	}
	return count, err
}
