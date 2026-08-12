package collector

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFingerprintFileUsesCleanMetadataContentAndParserVersion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "..", "session.jsonl")
	content := []byte("first\nsecond\n")
	if err := os.WriteFile(filepath.Clean(path), content, 0o600); err != nil {
		t.Fatal(err)
	}
	modified := time.Date(2026, 8, 9, 4, 5, 6, 7, time.FixedZone("test", 8*60*60))
	if err := os.Chtimes(filepath.Clean(path), modified, modified); err != nil {
		t.Fatal(err)
	}

	fingerprint, err := FingerprintFile(path, "parser-v1")
	if err != nil {
		t.Fatal(err)
	}
	wantPath, err := filepath.Abs(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	wantHash := sha256.Sum256(content)
	wantEncoded := hex.EncodeToString(wantHash[:])
	if fingerprint.Path != wantPath || fingerprint.Size != int64(len(content)) {
		t.Fatalf("metadata = %#v, want path %q size %d", fingerprint, wantPath, len(content))
	}
	if !fingerprint.ModifiedAt.Equal(modified.UTC()) || fingerprint.ModifiedAt.Location() != time.UTC {
		t.Fatalf("modified at = %s, want UTC %s", fingerprint.ModifiedAt, modified.UTC())
	}
	if fingerprint.HeadSHA256 != wantEncoded || fingerprint.TailSHA256 != wantEncoded {
		t.Fatalf("head/tail = %q/%q, want %q", fingerprint.HeadSHA256, fingerprint.TailSHA256, wantEncoded)
	}
	if fingerprint.ParserVersion != "parser-v1" || fingerprint.Digest() == "" {
		t.Fatalf("parser/digest = %q/%q", fingerprint.ParserVersion, fingerprint.Digest())
	}

	updated, err := FingerprintFile(path, "parser-v2")
	if err != nil {
		t.Fatal(err)
	}
	if updated.Digest() == fingerprint.Digest() {
		t.Fatal("parser version must participate in the digest")
	}
}

func TestReadCompleteLinesStopsBeforePartialTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte("one\ntwo\npar"), 0o600); err != nil {
		t.Fatal(err)
	}
	var lines []string
	snapshotEnd := int64(len("one\ntwo\npar"))
	result, err := ReadCompleteLines(path, int64(len("one\n")), snapshotEnd, func(line []byte) error {
		lines = append(lines, string(line))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "two\n" {
		t.Fatalf("lines = %#v, want one complete appended line", lines)
	}
	wantOffset := int64(len("one\ntwo\n"))
	if result.NextOffset != wantOffset || !result.Partial || result.Lines != 1 {
		t.Fatalf("result = %#v, want offset %d with partial tail", result, wantOffset)
	}

	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("tial\n"); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	lines = nil
	result, err = ReadCompleteLines(path, wantOffset, int64(len("one\ntwo\npartial\n")), func(line []byte) error {
		lines = append(lines, string(line))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "partial\n" || result.Partial {
		t.Fatalf("completed append = %#v, result %#v", lines, result)
	}
}

func TestReadCompleteLinesRejectsOffsetPastEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCompleteLines(path, 99, 99, func([]byte) error { return nil }); err == nil {
		t.Fatal("offset past end must fail instead of silently advancing")
	}
}

func TestReadCompleteLinesRejectsOffsetInsideRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte("one\ntwo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadCompleteLines(path, 2, int64(len("one\ntwo\n")), func([]byte) error { return nil }); err == nil {
		t.Fatal("offset inside a record must not create a false complete line")
	}
}

func TestReadCompleteLinesStopsAtDiscoverySnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshotEnd := int64(len("one\n"))
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("two\n"); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	var lines []string
	result, err := ReadCompleteLines(path, 0, snapshotEnd, func(line []byte) error {
		lines = append(lines, string(line))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 || lines[0] != "one\n" || result.NextOffset != snapshotEnd {
		t.Fatalf("snapshot lines/result = %#v / %#v", lines, result)
	}
}

func TestReadBoundedLineRejectsOversizedRecord(t *testing.T) {
	reader := bufio.NewReaderSize(strings.NewReader("123456789"), 4)
	if _, err := readBoundedLine(reader, 8); !errors.Is(err, ErrLineTooLong) {
		t.Fatalf("oversized line error = %v, want ErrLineTooLong", err)
	}
}

func TestHeadTailSHA256RejectsConcurrentShortRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "changing.jsonl")
	if err := os.WriteFile(path, []byte("ab"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, _, err := headTailSHA256(file, 4); err == nil {
		t.Fatal("short read must reject a fingerprint that includes zero padding")
	}
}
