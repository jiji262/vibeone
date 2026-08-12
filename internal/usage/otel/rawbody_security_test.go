package otel

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"cursor/internal/usage/realtime"
)

func TestClaudeRawBodyRejectsAncestorSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires platform privileges")
	}
	base := newRawBodyTestRoot(t)
	actualParent := filepath.Join(base, "actual")
	actualRoot := filepath.Join(actualParent, "raw")
	if err := os.MkdirAll(actualRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRawBody(t, actualRoot, "outside")
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(actualParent, alias); err != nil {
		t.Fatal(err)
	}
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	watcher := newTestWatcher(t, filepath.Join(alias, "raw"), sink, cursors, nil)
	if err := watcher.Poll(context.Background()); err == nil {
		t.Fatal("ancestor symlink accepted")
	}
	assertNoCapture(t, sink, cursors)
}

func TestClaudeRawBodyRejectsRootSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires platform privileges")
	}
	base, actual := newRawBodyTestRoot(t), newRawBodyTestRoot(t)
	alias := filepath.Join(base, "raw-link")
	if err := os.Symlink(actual, alias); err != nil {
		t.Fatal(err)
	}
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	watcher := newTestWatcher(t, alias, sink, cursors, nil)
	if err := watcher.Poll(context.Background()); err == nil {
		t.Fatal("root symlink accepted")
	}
	assertNoCapture(t, sink, cursors)
}

func TestClaudeRawBodyReplacementDuringReadDoesNotCommit(t *testing.T) {
	root := newRawBodyTestRoot(t)
	path := writeRawBody(t, root, "original")
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	var gaps []RawBodyGap
	var replaced bool
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1024, Sequencer: newRawBodyTestSequencer(),
		OnGap: func(_ context.Context, gap RawBodyGap) { gaps = append(gaps, gap) },
		testHookBeforeRead: func() {
			if replaced {
				return
			}
			replaced = true
			if err := os.Rename(path, path+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("replacement"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, watcher)
	pollOK(t, watcher)
	assertGap(t, gaps, "file_changed")
	assertNoCapture(t, sink, cursors)
}

func TestClaudeRawBodyCancellationBeforePollDoesNoIOCommit(t *testing.T) {
	root := newRawBodyTestRoot(t)
	writeRawBody(t, root, "cancel")
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	watcher := newTestWatcher(t, root, sink, cursors, nil)
	pollOK(t, watcher)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := watcher.Poll(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Poll error = %v, want context canceled", err)
	}
	assertNoCapture(t, sink, cursors)
}

func TestClaudeRawBodyCancellationDuringReadDoesNotCommit(t *testing.T) {
	root := newRawBodyTestRoot(t)
	writeRawBody(t, root, strings.Repeat("x", 96<<10))
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	ctx, cancel := context.WithCancel(context.Background())
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1 << 20, Sequencer: newRawBodyTestSequencer(),
		testHookBeforeRead: cancel,
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, watcher)
	if err := watcher.Poll(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Poll error = %v, want context canceled", err)
	}
	assertNoCapture(t, sink, cursors)
}

func TestClaudeRawBodyCancellationAfterCursorLookupDoesNotSubmit(t *testing.T) {
	root := newRawBodyTestRoot(t)
	writeRawBody(t, root, "cancel")
	sink := &recordingDurableSink{}
	ctx, cancel := context.WithCancel(context.Background())
	cursors := &cancelOnContainsStore{cancel: cancel}
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: 1024, Sequencer: newRawBodyTestSequencer(),
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, watcher)
	if err := watcher.Poll(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Poll error = %v, want context canceled", err)
	}
	if sink.count() != 0 || cursors.saved != 0 {
		t.Fatalf("submissions/saves = %d/%d", sink.count(), cursors.saved)
	}
}

func TestClaudeRawBodyCancellationAfterExistingCursorLookupReturnsCanceled(t *testing.T) {
	root := newRawBodyTestRoot(t)
	writeRawBody(t, root, "cancel")
	ctx, cancel := context.WithCancel(context.Background())
	cursors := &cancelOnContainsStore{cancel: cancel, exists: true}
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: &recordingDurableSink{}, Cursors: cursors, MaxFileSize: 1024,
		Sequencer: newRawBodyTestSequencer(),
	})
	if err != nil {
		t.Fatal(err)
	}
	pollOK(t, watcher)
	if err := watcher.Poll(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Poll error = %v, want context canceled", err)
	}
}

func TestClaudeRawBodyRejectsMaxAboveHardCap(t *testing.T) {
	_, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: newRawBodyTestRoot(t), Sink: &recordingDurableSink{}, Cursors: newMemoryCursorStore(),
		MaxFileSize: DefaultRawBodyMaxFileSize + 1, Sequencer: newRawBodyTestSequencer(),
	})
	if err == nil {
		t.Fatal("max file size above hard cap accepted")
	}
}

func TestClaudeRawBodyRejectsNegativeMax(t *testing.T) {
	_, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: newRawBodyTestRoot(t), Sink: &recordingDurableSink{}, Cursors: newMemoryCursorStore(),
		MaxFileSize: -1, Sequencer: newRawBodyTestSequencer(),
	})
	if err == nil {
		t.Fatal("negative max file size accepted")
	}
}

func TestClaudeRawBodyGapNeverExposesAbsolutePath(t *testing.T) {
	root := filepath.Join(newRawBodyTestRoot(t), "missing")
	var gaps []RawBodyGap
	watcher := newTestWatcher(t, root, &recordingDurableSink{}, newMemoryCursorStore(), func(_ context.Context, gap RawBodyGap) {
		gaps = append(gaps, gap)
	})
	if err := watcher.Poll(context.Background()); err == nil {
		t.Fatal("missing root returned nil")
	}
	if len(gaps) == 0 || filepath.IsAbs(gaps[0].Path) || strings.Contains(gaps[0].Err.Error(), root) {
		t.Fatalf("unsafe gap = %+v", gaps)
	}
}

func TestRawBodyGapErrorRedactsAndPreservesCause(t *testing.T) {
	root := newRawBodyTestRoot(t)
	sentinel := errors.New("read failed at " + root)
	err := safeGapError("file_unreadable", sentinel)
	if !errors.Is(err, sentinel) || strings.Contains(err.Error(), root) {
		t.Fatalf("unsafe or lost gap cause: %v", err)
	}
}

func TestReadBoundedRawBodyPreservesIOErrorAndChunkBound(t *testing.T) {
	sentinel := errors.New("read fault")
	if _, _, err := readBoundedRawBody(context.Background(), faultReader{sentinel}, 1, 8); !errors.Is(err, sentinel) {
		t.Fatalf("read error = %v, want sentinel", err)
	}
	reader := &trackingReader{remaining: 96 << 10}
	payload, _, err := readBoundedRawBody(context.Background(), reader, reader.remaining, 1<<20)
	if err != nil || len(payload) != 96<<10 || reader.maxRead > rawBodyReadChunkSize {
		t.Fatalf("payload/max/error = %d/%d/%v", len(payload), reader.maxRead, err)
	}
}

func newRawBodyTestRoot(t *testing.T) string {
	t.Helper()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(home, ".cursorhub-rawbody-tests")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(base, "case-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	return root
}

func assertNoCapture(t *testing.T, sink *recordingDurableSink, cursors *memoryCursorStore) {
	t.Helper()
	if sink.count() != 0 || cursors.count() != 0 {
		t.Fatalf("submissions/cursors = %d/%d", sink.count(), cursors.count())
	}
}

type cancelOnContainsStore struct {
	cancel context.CancelFunc
	saved  int
	exists bool
}

func (store *cancelOnContainsStore) Contains(context.Context, RawBodyCursor) (bool, error) {
	store.cancel()
	return store.exists, nil
}
func (store *cancelOnContainsStore) Save(context.Context, RawBodyCursor) error {
	store.saved++
	return nil
}
func (*cancelOnContainsStore) LoadSequence(context.Context, RawBodyCursor) (uint64, bool, error) {
	return 0, false, nil
}
func (*cancelOnContainsStore) ReserveSequence(_ context.Context, _ RawBodyCursor, sequence uint64) (uint64, error) {
	return sequence, nil
}

type faultReader struct{ err error }

func (reader faultReader) Read([]byte) (int, error) { return 0, reader.err }

type trackingReader struct {
	remaining int64
	maxRead   int
}

func (reader *trackingReader) Read(buffer []byte) (int, error) {
	if len(buffer) > reader.maxRead {
		reader.maxRead = len(buffer)
	}
	if reader.remaining == 0 {
		return 0, io.EOF
	}
	count := len(buffer)
	if int64(count) > reader.remaining {
		count = int(reader.remaining)
	}
	for index := range buffer[:count] {
		buffer[index] = 'x'
	}
	reader.remaining -= int64(count)
	return count, nil
}

var _ realtime.DurableSink = (*recordingDurableSink)(nil)
