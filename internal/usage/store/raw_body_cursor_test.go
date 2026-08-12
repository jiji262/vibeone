package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testCursorPathHash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testCursorIdentity = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	testCursorSHA      = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
)

func TestRawBodyCursorPersistsAcrossReopenWithoutPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.db")
	first, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	record := validRawBodyCursorRecord()
	if err := first.SaveRawBodyCursor(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	var key, encoded string
	var revision uint64
	if err := first.db.QueryRow(`SELECT key,value_json,revision FROM settings WHERE key=?`, rawBodyCursorKey(record.PathHash)).Scan(&key, &encoded, &revision); err != nil {
		t.Fatal(err)
	}
	if key != "raw_body_cursor:"+testCursorPathHash || revision != 1 || strings.Contains(encoded, "/") || strings.Contains(encoded, `\\`) {
		t.Fatalf("unsafe persisted cursor key/value = %q %q", key, encoded)
	}
	if err := first.SaveRawBodyCursor(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	if err := first.db.QueryRow(`SELECT revision FROM settings WHERE key=?`, key).Scan(&revision); err != nil || revision != 2 {
		t.Fatalf("updated cursor revision = %d, %v; want 2", revision, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	got, found, err := second.LoadRawBodyCursor(context.Background(), record.PathHash)
	want := record
	want.Committed = true
	if err != nil || !found || got != want {
		t.Fatalf("reopened cursor = %#v, %t, %v", got, found, err)
	}
}

func TestRawBodyCursorStrictValidation(t *testing.T) {
	storage := openTestStore(t)
	invalid := []RawBodyCursorRecord{
		{},
		{PathHash: strings.ToUpper(testCursorPathHash), Identity: testCursorIdentity, Size: 1, SHA256: testCursorSHA},
		{PathHash: testCursorPathHash, Identity: "raw-id", Size: 1, SHA256: testCursorSHA},
		{PathHash: testCursorPathHash, Identity: testCursorIdentity, Size: -1, SHA256: testCursorSHA},
		{PathHash: testCursorPathHash, Identity: testCursorIdentity, Size: 1, SHA256: "short"},
		{PathHash: testCursorPathHash, Identity: testCursorIdentity, Size: 1, SHA256: testCursorSHA, Sequence: 1},
		{PathHash: testCursorPathHash, Identity: testCursorIdentity, Size: 1, SHA256: testCursorSHA, Committed: true},
	}
	for _, record := range invalid {
		if err := storage.SaveRawBodyCursor(context.Background(), record); err == nil {
			t.Fatalf("invalid record accepted: %#v", record)
		}
	}
	badJSON := `{"path_hash":"` + testCursorPathHash + `","identity":"` + testCursorIdentity + `","size":1,"sha256":"` + testCursorSHA + `","path":"/private/raw.json"}`
	if _, err := storage.db.Exec(`INSERT INTO settings(key,value_json,revision,updated_at) VALUES(?,?,1,1)`, rawBodyCursorKey(testCursorPathHash), badJSON); err != nil {
		t.Fatal(err)
	}
	if _, _, err := storage.LoadRawBodyCursor(context.Background(), testCursorPathHash); err == nil {
		t.Fatal("cursor JSON with unknown absolute path field accepted")
	}
	duplicate := `{"path_hash":"` + testCursorPathHash + `","path_hash":"` + testCursorPathHash + `","identity":"` + testCursorIdentity + `","size":1,"sha256":"` + testCursorSHA + `"}`
	if _, err := storage.db.Exec(`UPDATE settings SET value_json=? WHERE key=?`, duplicate, rawBodyCursorKey(testCursorPathHash)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := storage.LoadRawBodyCursor(context.Background(), testCursorPathHash); err == nil {
		t.Fatal("cursor JSON with duplicate field accepted")
	}
}

func TestRawBodyCursorLegacyCommitRemainsCommitted(t *testing.T) {
	storage := openTestStore(t)
	legacy := `{"path_hash":"` + testCursorPathHash + `","identity":"` + testCursorIdentity + `","size":1,"sha256":"` + testCursorSHA + `"}`
	if _, err := storage.db.Exec(`INSERT INTO settings(key,value_json,revision,updated_at) VALUES(?,?,1,1)`,
		rawBodyCursorKey(testCursorPathHash), legacy); err != nil {
		t.Fatal(err)
	}
	record, found, err := storage.LoadRawBodyCursor(context.Background(), testCursorPathHash)
	if err != nil || !found || !record.Committed || record.Sequence != 0 {
		t.Fatalf("legacy cursor = %#v, %t, %v", record, found, err)
	}
}

func TestRawBodyCursorConcurrentSavesRemainValid(t *testing.T) {
	storage := openTestStore(t)
	const writers = 24
	errorsCh := make(chan error, writers)
	var wait sync.WaitGroup
	for range writers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			record := validRawBodyCursorRecord()
			errorsCh <- storage.SaveRawBodyCursor(context.Background(), record)
		}()
	}
	wait.Wait()
	close(errorsCh)
	for err := range errorsCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, found, err := storage.LoadRawBodyCursor(context.Background(), testCursorPathHash)
	if err != nil || !found || got.Size != validRawBodyCursorRecord().Size || !got.Committed {
		t.Fatalf("concurrent cursor = %#v, %t, %v", got, found, err)
	}
}

func TestRawBodyCursorMutationLockHonorsCancellation(t *testing.T) {
	storage := openTestStore(t)
	usageMutationMu.Lock()
	defer usageMutationMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- storage.SaveRawBodyCursor(ctx, validRawBodyCursorRecord()) }()
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled save error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled cursor save remained blocked on mutation lock")
	}
}

func validRawBodyCursorRecord() RawBodyCursorRecord {
	return RawBodyCursorRecord{PathHash: testCursorPathHash, Identity: testCursorIdentity, Size: 7, SHA256: testCursorSHA}
}
