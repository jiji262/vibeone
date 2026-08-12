package otel

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestClaudeRawBodyRootReplacementDuringReadDoesNotCommit(t *testing.T) {
	base := newRawBodyTestRoot(t)
	root := filepath.Join(base, "raw")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRawBody(t, root, "original")
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	watcher := replacementWatcher(t, root, sink, cursors, func() {
		replaceRawBodyDirectory(t, root)
	})
	pollOK(t, watcher)
	pollOK(t, watcher)
	assertNoCapture(t, sink, cursors)
}

func TestClaudeRawBodyAncestorReplacementDuringReadDoesNotCommit(t *testing.T) {
	base := newRawBodyTestRoot(t)
	parent, root := filepath.Join(base, "parent"), filepath.Join(base, "parent", "raw")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRawBody(t, root, "original")
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	watcher := replacementWatcher(t, root, sink, cursors, func() {
		if err := os.Rename(parent, parent+"-old"); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		writeRawBody(t, root, "replacement")
	})
	pollOK(t, watcher)
	pollOK(t, watcher)
	assertNoCapture(t, sink, cursors)
}

func TestClaudeRawBodySubdirectoryReplacementDoesNotCommit(t *testing.T) {
	root, outside := newRawBodyTestRoot(t), newRawBodyTestRoot(t)
	directory := filepath.Join(root, "nested")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRawBody(t, directory, "original")
	sink, cursors := &recordingDurableSink{}, newMemoryCursorStore()
	watcher := newTestWatcher(t, root, sink, cursors, nil)
	pollOK(t, watcher)
	if err := os.RemoveAll(directory); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, directory); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	pollOK(t, watcher)
	assertNoCapture(t, sink, cursors)
}

func TestReadBoundedRawBodyAcceptsFinalBytesWithEOF(t *testing.T) {
	payload, _, err := readBoundedRawBody(context.Background(), &finalEOFReader{}, 1, 8)
	if err != nil || string(payload) != "x" {
		t.Fatalf("payload/error = %q/%v", payload, err)
	}
}

func TestReadBoundedRawBodyPreservesErrorAfterExtraByte(t *testing.T) {
	sentinel := errors.New("probe failure")
	_, _, err := readBoundedRawBody(context.Background(), &extraFaultReader{err: sentinel}, 1, 8)
	if !errors.Is(err, sentinel) {
		t.Fatalf("read error = %v, want sentinel", err)
	}
}

func TestReadBoundedRawBodyPreservesStalledEOFProbe(t *testing.T) {
	_, _, err := readBoundedRawBody(context.Background(), &stalledProbeReader{}, 1, 8)
	if !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("read error = %v, want no progress", err)
	}
}

func replacementWatcher(t *testing.T, root string, sink *recordingDurableSink, cursors *memoryCursorStore, hook func()) *RawBodyWatcher {
	t.Helper()
	called := false
	watcher, err := NewRawBodyWatcher(RawBodyWatcherConfig{Root: root, Sink: sink, Cursors: cursors,
		MaxFileSize: 1024, Sequencer: newRawBodyTestSequencer(), testHookBeforeRead: func() {
			if !called {
				called = true
				hook()
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	return watcher
}

func replaceRawBodyDirectory(t *testing.T, root string) {
	t.Helper()
	if err := os.Rename(root, root+"-old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeRawBody(t, root, "replacement")
}

type finalEOFReader struct{ done bool }

func (reader *finalEOFReader) Read(buffer []byte) (int, error) {
	if reader.done {
		return 0, io.EOF
	}
	buffer[0] = 'x'
	reader.done = true
	return 1, io.EOF
}

type extraFaultReader struct {
	reads int
	err   error
}

func (reader *extraFaultReader) Read(buffer []byte) (int, error) {
	reader.reads++
	buffer[0] = 'x'
	if reader.reads == 1 {
		return 1, nil
	}
	return 1, reader.err
}

type stalledProbeReader struct{ reads int }

func (reader *stalledProbeReader) Read(buffer []byte) (int, error) {
	reader.reads++
	if reader.reads == 1 {
		buffer[0] = 'x'
		return 1, nil
	}
	return 0, nil
}
