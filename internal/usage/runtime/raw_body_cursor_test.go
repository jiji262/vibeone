package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/store"
)

func TestRawBodyCursorStoreHashesPathAndMatchesPersistedCursor(t *testing.T) {
	repository := &rawBodyCursorRepositoryStub{}
	adapter, err := NewRawBodyCursorStore(repository)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "private", "body.json")
	cursor := validRuntimeRawBodyCursor(path)
	if err := adapter.Save(context.Background(), cursor); err != nil {
		t.Fatal(err)
	}
	wantHash := sha256.Sum256([]byte(filepath.Clean(path)))
	want := hex.EncodeToString(wantHash[:])
	if repository.saved.PathHash != want || strings.Contains(repository.saved.PathHash, path) {
		t.Fatalf("saved path hash = %q, want %q", repository.saved.PathHash, want)
	}
	if repository.saved.Identity != cursor.Identity || repository.saved.Size != cursor.Size || repository.saved.SHA256 != cursor.SHA256 {
		t.Fatalf("saved cursor = %#v", repository.saved)
	}
	repository.loaded, repository.found = repository.saved, true
	contains, err := adapter.Contains(context.Background(), cursor)
	if err != nil || !contains || repository.pathHash != want {
		t.Fatalf("Contains = %t, %v; path hash %q", contains, err, repository.pathHash)
	}
	cursor.Size++
	contains, err = adapter.Contains(context.Background(), cursor)
	if err != nil || contains {
		t.Fatalf("Contains changed cursor = %t, %v", contains, err)
	}
}

func TestRawBodyCursorStoreRejectsInvalidAndCanceledInput(t *testing.T) {
	if _, err := NewRawBodyCursorStore(nil); err == nil {
		t.Fatal("nil raw cursor repository accepted")
	}
	repository := &rawBodyCursorRepositoryStub{}
	adapter, _ := NewRawBodyCursorStore(repository)
	valid := validRuntimeRawBodyCursor(filepath.Join(t.TempDir(), "body.json"))
	invalid := []otel.RawBodyCursor{
		{},
		{Path: "relative.json", Identity: valid.Identity, Size: 1, SHA256: valid.SHA256},
		{Path: valid.Path, Identity: "file-id", Size: 1, SHA256: valid.SHA256},
		{Path: valid.Path, Identity: valid.Identity, Size: -1, SHA256: valid.SHA256},
		{Path: valid.Path, Identity: valid.Identity, Size: 1, SHA256: "short"},
	}
	for _, cursor := range invalid {
		if err := adapter.Save(context.Background(), cursor); err == nil {
			t.Fatalf("invalid cursor accepted: %#v", cursor)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := adapter.Save(ctx, valid); !errors.Is(err, context.Canceled) || repository.saves != 0 {
		t.Fatalf("canceled save = %v, calls=%d", err, repository.saves)
	}
}

func TestRawBodyCursorStoreLoadsAndAtomicallyReservesSequence(t *testing.T) {
	repository := &rawBodyCursorRepositoryStub{reserved: 17}
	adapter, _ := NewRawBodyCursorStore(repository)
	cursor := validRuntimeRawBodyCursor(filepath.Join(t.TempDir(), "body.json"))
	record, err := rawBodyCursorRecord(cursor)
	if err != nil {
		t.Fatal(err)
	}
	record.Sequence = 17
	repository.loaded, repository.found = record, true
	sequence, found, err := adapter.LoadSequence(context.Background(), cursor)
	if err != nil || !found || sequence != 17 {
		t.Fatalf("LoadSequence = %d, %t, %v", sequence, found, err)
	}
	sequence, err = adapter.ReserveSequence(context.Background(), cursor, 23)
	if err != nil || sequence != 17 || repository.reserves != 1 {
		t.Fatalf("ReserveSequence = %d, %v; calls=%d", sequence, err, repository.reserves)
	}
	if repository.reservedRecord.Sequence != 0 || repository.reservedRecord.Committed {
		t.Fatalf("adapter leaked persistence state into reservation input: %#v", repository.reservedRecord)
	}
}

func TestRawBodyCursorStoreRejectsInvalidAndCanceledSequences(t *testing.T) {
	repository := &rawBodyCursorRepositoryStub{reserved: 1}
	adapter, _ := NewRawBodyCursorStore(repository)
	cursor := validRuntimeRawBodyCursor(filepath.Join(t.TempDir(), "body.json"))
	for _, sequence := range []uint64{0, uint64(math.MaxInt64) + 1} {
		if _, err := adapter.ReserveSequence(context.Background(), cursor, sequence); err == nil {
			t.Fatalf("invalid sequence %d accepted", sequence)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := adapter.ReserveSequence(ctx, cursor, 1); !errors.Is(err, context.Canceled) || repository.reserves != 0 {
		t.Fatalf("canceled reserve = %v, calls=%d", err, repository.reserves)
	}
}

func TestRawBodyCursorStoreReopensLeaseBeforeCommit(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "usage.db")
	first, err := store.Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	adapter, _ := NewRawBodyCursorStore(first)
	cursor := validRuntimeRawBodyCursor(filepath.Join(t.TempDir(), "body.json"))
	sequence, err := adapter.ReserveSequence(context.Background(), cursor, 33)
	if err != nil || sequence != 33 {
		t.Fatalf("initial reserve = %d, %v", sequence, err)
	}
	if committed, err := adapter.Contains(context.Background(), cursor); err != nil || committed {
		t.Fatalf("leased cursor committed = %t, %v", committed, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := store.Open(context.Background(), databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	adapter, _ = NewRawBodyCursorStore(second)
	sequence, found, err := adapter.LoadSequence(context.Background(), cursor)
	if err != nil || !found || sequence != 33 {
		t.Fatalf("reopened sequence = %d, %t, %v", sequence, found, err)
	}
	if err := adapter.Save(context.Background(), cursor); err != nil {
		t.Fatal(err)
	}
	if committed, err := adapter.Contains(context.Background(), cursor); err != nil || !committed {
		t.Fatalf("saved cursor committed = %t, %v", committed, err)
	}
}

func validRuntimeRawBodyCursor(path string) otel.RawBodyCursor {
	return otel.RawBodyCursor{
		Path: filepath.Clean(path), Identity: "sha256:" + strings.Repeat("a", 64),
		Size: 7, SHA256: strings.Repeat("b", 64),
	}
}

type rawBodyCursorRepositoryStub struct {
	loaded         store.RawBodyCursorRecord
	saved          store.RawBodyCursorRecord
	pathHash       string
	found          bool
	loads          int
	saves          int
	reserves       int
	reserved       uint64
	reservedRecord store.RawBodyCursorRecord
}

func (stub *rawBodyCursorRepositoryStub) LoadRawBodyCursor(_ context.Context, pathHash string) (store.RawBodyCursorRecord, bool, error) {
	stub.loads++
	stub.pathHash = pathHash
	return stub.loaded, stub.found, nil
}

func (stub *rawBodyCursorRepositoryStub) SaveRawBodyCursor(_ context.Context, record store.RawBodyCursorRecord) error {
	stub.saves++
	record.Committed = true
	stub.saved = record
	return nil
}

func (stub *rawBodyCursorRepositoryStub) ReserveRawBodyCursorSequence(_ context.Context, record store.RawBodyCursorRecord, sequence uint64) (uint64, error) {
	stub.reserves++
	stub.reservedRecord = record
	if stub.reserved != 0 {
		return stub.reserved, nil
	}
	return sequence, nil
}
