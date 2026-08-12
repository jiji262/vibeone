package codex

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	base "cursor/internal/usage/collector"
)

func TestSnapshotReaderRejectsOversizedLine(t *testing.T) {
	reader := bufio.NewReaderSize(strings.NewReader("123456789\n"), 4)
	if _, err := readSnapshotLine(reader, 8); !errors.Is(err, base.ErrLineTooLong) {
		t.Fatalf("oversized line error = %v", err)
	}
}

func TestSnapshotAllocationIsBounded(t *testing.T) {
	if _, err := checkedSnapshotLength(snapshotMemoryLimit + 1); err == nil {
		t.Fatal("oversized artifact snapshot must be rejected before allocation")
	}
}

func TestFileStampChangesOnRewriteWithRestoredMtime(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte("before\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(path)
	before, err := currentFileStamp(path)
	if err != nil || before == "" {
		t.Skip("platform has no stable file change stamp")
	}
	if err := os.WriteFile(path, []byte("after!\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := currentFileStamp(path)
	if err != nil || after == before {
		t.Fatalf("file stamp did not change: %q/%q, %v", before, after, err)
	}
}

func TestUnchangedSparseNineGiBUsesStampFastPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large-rollout.jsonl")
	const size int64 = 9 << 30
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Skipf("sparse fixture unavailable: %v", err)
	}
	stamp, err := currentFileStamp(path)
	if err != nil || stamp == "" {
		t.Skip("platform has no stable file change stamp")
	}
	state := scanState{Version: cursorVersion, NativeID: "large", HeadSHA256: "sha256:snapshot"}
	encoded, _ := json.Marshal(state)
	tail, err := tailHash(path, size)
	if err != nil {
		t.Fatal(err)
	}
	cursor := base.Cursor{Offset: size, Cursor: string(encoded), TailHash: tail}
	index := fileIndex{CompleteBytes: size, SnapshotSHA256: state.HeadSHA256, FileStamp: stamp,
		Header: sessionHeader{SessionID: state.NativeID}}
	started := time.Now()
	if _, ok := restoreUnchangedCursor(path, cursor, index); !ok {
		t.Fatal("unchanged large cursor did not use the stable stamp")
	}
	if elapsed := time.Since(started); elapsed >= 10*time.Second {
		t.Fatalf("unchanged large cursor took %s, want <10s", elapsed)
	}
}
