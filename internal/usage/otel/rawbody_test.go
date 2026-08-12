package otel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

func TestClaudeRawBodyUsesAbsoluteDirectoryAndStableFiles(t *testing.T) {
	root := newRawBodyTestRoot(t)
	path := writeRawBody(t, root, `{"request":"first"}`)
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	watcher := newTestWatcher(t, root, sink, cursors, nil)
	pollOK(t, watcher)
	if sink.count() != 0 {
		t.Fatal("first observation captured an unstable file")
	}
	pollOK(t, watcher)
	got := sink.only(t)
	if got.Kind != "claude_raw_api_body" || got.Source != usage.SourceClaude {
		t.Fatalf("envelope source/kind = %q/%q", got.Source, got.Kind)
	}
	if err := realtime.ValidateCaptureEnvelope(got); err != nil {
		t.Fatalf("invalid capture envelope: %v", err)
	}
	if string(got.Payload) != `{"request":"first"}` {
		t.Fatalf("payload = %q", got.Payload)
	}
	if got.Attributes["path"] != filepath.Base(path) {
		t.Fatalf("relative path attribute = %q", got.Attributes["path"])
	}
	if cursors.count() != 1 {
		t.Fatalf("saved cursors = %d, want 1", cursors.count())
	}
}
func TestClaudeRawBodyDefersGrowingFiles(t *testing.T) {
	root := newRawBodyTestRoot(t)
	path := writeRawBody(t, root, `{"part":1`)
	sink := &recordingDurableSink{}
	watcher := newTestWatcher(t, root, sink, newMemoryCursorStore(), nil)
	pollOK(t, watcher)
	appendRawBody(t, path, `,"done":true}`)
	pollOK(t, watcher)
	if sink.count() != 0 {
		t.Fatal("growing file was captured")
	}
	pollOK(t, watcher)
	if string(sink.only(t).Payload) != `{"part":1,"done":true}` {
		t.Fatal("stable completed bytes were not captured")
	}
}
func TestClaudeRawBodyRejectsSymlinksAndOversizedFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires platform privileges")
	}
	root, outside := newRawBodyTestRoot(t), filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linked.json")); err != nil {
		t.Fatal(err)
	}
	writeRawBody(t, root, "123456789")
	replaced := filepath.Join(root, "replace.json")
	if err := os.WriteFile(replaced, []byte("inside"), 0o600); err != nil {
		t.Fatal(err)
	}
	var gaps []RawBodyGap
	sink := &recordingDurableSink{}
	watcher := newTestWatcherWithLimit(t, root, sink, newMemoryCursorStore(), 8, func(_ context.Context, gap RawBodyGap) {
		gaps = append(gaps, gap)
	})
	pollOK(t, watcher)
	if err := os.Remove(replaced); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, replaced); err != nil {
		t.Fatal(err)
	}
	pollOK(t, watcher)
	assertGap(t, gaps, "symlink")
	assertGap(t, gaps, "file_too_large")
	if sink.count() != 0 {
		t.Fatal("replacement symlink payload was captured")
	}
}
func TestClaudeRawBodyDoesNotTraverseSubdirectories(t *testing.T) {
	root := newRawBodyTestRoot(t)
	directory := filepath.Join(root, "dir")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRawBody(t, directory, "nested")
	sink := &recordingDurableSink{}
	var gaps []RawBodyGap
	watcher := newTestWatcher(t, root, sink, newMemoryCursorStore(), func(_ context.Context, gap RawBodyGap) {
		gaps = append(gaps, gap)
	})
	pollOK(t, watcher)
	pollOK(t, watcher)
	if sink.count() != 0 {
		t.Fatal("nested raw body was captured")
	}
	assertGap(t, gaps, "not_regular")
}
func TestClaudeRawBodyDurableFailureDoesNotAdvanceCursor(t *testing.T) {
	root := newRawBodyTestRoot(t)
	writeRawBody(t, root, `{"retry":true}`)
	sink, cursors := &recordingDurableSink{fail: errors.New("disk full")}, newMemoryCursorStore()
	var gaps []RawBodyGap
	watcher := newTestWatcher(t, root, sink, cursors, func(_ context.Context, gap RawBodyGap) {
		gaps = append(gaps, gap)
	})
	pollOK(t, watcher)
	if err := watcher.Poll(context.Background()); err == nil {
		t.Fatal("durable failure returned nil")
	}
	if cursors.count() != 0 {
		t.Fatal("cursor advanced before durable success")
	}
	assertGap(t, gaps, "durable_write")
	sink.setFailure(nil)
	pollOK(t, watcher)
	if sink.count() != 1 || cursors.count() != 1 {
		t.Fatalf("retry submissions/cursors = %d/%d", sink.count(), cursors.count())
	}
	if sequence := sink.only(t).Sequence; sequence != 1 {
		t.Fatalf("retry sequence = %d, want reserved lease value 1", sequence)
	}
}
func TestClaudeRawBodyConcurrentPollCapturesOnce(t *testing.T) {
	root := newRawBodyTestRoot(t)
	writeRawBody(t, root, `{"race":"safe"}`)
	sink := &recordingDurableSink{}
	watcher := newTestWatcher(t, root, sink, newMemoryCursorStore(), nil)
	pollOK(t, watcher)
	var group sync.WaitGroup
	for range 12 {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := watcher.Poll(context.Background()); err != nil {
				t.Errorf("Poll: %v", err)
			}
		}()
	}
	group.Wait()
	if sink.count() != 1 {
		t.Fatalf("concurrent durable submissions = %d, want 1", sink.count())
	}
}
func TestClaudeRawBodyRejectsRelativeRoot(t *testing.T) {
	_, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: "relative", Sink: &recordingDurableSink{}, Cursors: newMemoryCursorStore(), Sequencer: newRawBodyTestSequencer(),
	})
	if err == nil {
		t.Fatal("relative root accepted")
	}
}
func TestClaudeRawBodyReportsUnreadableRoot(t *testing.T) {
	root := filepath.Join(newRawBodyTestRoot(t), "missing")
	var gaps []RawBodyGap
	watcher := newTestWatcher(t, root, &recordingDurableSink{}, newMemoryCursorStore(), func(_ context.Context, gap RawBodyGap) {
		gaps = append(gaps, gap)
	})
	if err := watcher.Poll(context.Background()); err == nil {
		t.Fatal("missing root returned nil")
	}
	assertGap(t, gaps, "root_unreadable")
}
func newTestWatcher(t *testing.T, root string, sink *recordingDurableSink, cursors *memoryCursorStore, onGap RawBodyGapCallback) *RawBodyWatcher {
	t.Helper()
	return newTestWatcherWithLimit(t, root, sink, cursors, 1024, onGap)
}
func newTestWatcherWithLimit(t *testing.T, root string, sink *recordingDurableSink, cursors *memoryCursorStore, limit int64, onGap RawBodyGapCallback) *RawBodyWatcher {
	t.Helper()
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{
		Root: root, Sink: sink, Cursors: cursors, MaxFileSize: limit,
		Sequencer: newRawBodyTestSequencer(), OnGap: onGap,
	})
	if err != nil {
		t.Fatal(err)
	}
	return watcher
}
func writeRawBody(t *testing.T, root, body string) string {
	t.Helper()
	path := filepath.Join(root, "body.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
func appendRawBody(t *testing.T, path, body string) {
	t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(body); err != nil {
		t.Fatal(err)
	}
}
func pollOK(t *testing.T, watcher *RawBodyWatcher) {
	t.Helper()
	if err := watcher.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
}
func assertGap(t *testing.T, gaps []RawBodyGap, reason string) {
	t.Helper()
	for _, gap := range gaps {
		if gap.Reason == reason && gap.Recoverable {
			return
		}
	}
	t.Fatalf("recoverable gap %q not found in %+v", reason, gaps)
}
