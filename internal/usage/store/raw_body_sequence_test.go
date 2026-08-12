package store

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestRawBodySequenceLeasePersistsAcrossRestartAndCommit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.db")
	first, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	record := validRawBodyCursorRecord()
	sequence, err := first.ReserveRawBodyCursorSequence(context.Background(), record, 41)
	if err != nil || sequence != 41 {
		t.Fatalf("reserve sequence = %d, %v", sequence, err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	leased, found, err := second.LoadRawBodyCursor(context.Background(), record.PathHash)
	if err != nil || !found || leased.Sequence != 41 || leased.Committed {
		t.Fatalf("reopened lease = %#v, %t, %v", leased, found, err)
	}
	if err := second.SaveRawBodyCursor(context.Background(), record); err != nil {
		t.Fatal(err)
	}
	committed, found, err := second.LoadRawBodyCursor(context.Background(), record.PathHash)
	if err != nil || !found || committed.Sequence != 41 || !committed.Committed {
		t.Fatalf("committed lease = %#v, %t, %v", committed, found, err)
	}
}

func TestRawBodySequenceReservationAndCommitAreConcurrentSafe(t *testing.T) {
	storage := openTestStore(t)
	record := validRawBodyCursorRecord()
	const workers = 24
	start := make(chan struct{})
	sequences := make(chan uint64, workers)
	errorsCh := make(chan error, workers*2)
	var wait sync.WaitGroup
	for index := range workers {
		wait.Add(2)
		go func() {
			defer wait.Done()
			<-start
			sequence, err := storage.ReserveRawBodyCursorSequence(context.Background(), record, uint64(index+1))
			sequences <- sequence
			errorsCh <- err
		}()
		go func() {
			defer wait.Done()
			<-start
			errorsCh <- storage.SaveRawBodyCursor(context.Background(), record)
		}()
	}
	close(start)
	wait.Wait()
	close(sequences)
	close(errorsCh)
	for err := range errorsCh {
		if err != nil {
			t.Fatal(err)
		}
	}
	var reserved uint64
	for sequence := range sequences {
		if reserved == 0 {
			reserved = sequence
		}
		if sequence != reserved {
			t.Fatalf("competing reservations = %d and %d", reserved, sequence)
		}
	}
	got, found, err := storage.LoadRawBodyCursor(context.Background(), record.PathHash)
	if err != nil || !found || !got.Committed || got.Sequence != reserved {
		t.Fatalf("concurrent committed lease = %#v, %t, %v; reserved %d", got, found, err, reserved)
	}
}

func TestRawBodySequenceReservationValidatesAndCancels(t *testing.T) {
	storage := openTestStore(t)
	record := validRawBodyCursorRecord()
	for _, sequence := range []uint64{0, uint64(math.MaxInt64) + 1} {
		if _, err := storage.ReserveRawBodyCursorSequence(context.Background(), record, sequence); err == nil {
			t.Fatalf("invalid sequence %d accepted", sequence)
		}
	}
	usageMutationMu.Lock()
	defer usageMutationMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := storage.ReserveRawBodyCursorSequence(ctx, record, 7)
		result <- err
	}()
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled sequence reserve error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled sequence reserve remained blocked")
	}
}

func TestRawBodyStaleCommitDoesNotReplaceNewLease(t *testing.T) {
	storage := openTestStore(t)
	oldCursor := validRawBodyCursorRecord()
	newCursor := oldCursor
	newCursor.Size++
	if _, err := storage.ReserveRawBodyCursorSequence(context.Background(), newCursor, 52); err != nil {
		t.Fatal(err)
	}
	if err := storage.SaveRawBodyCursor(context.Background(), oldCursor); !errors.Is(err, ErrSettingsConflict) {
		t.Fatalf("stale commit error = %v, want conflict", err)
	}
	got, found, err := storage.LoadRawBodyCursor(context.Background(), newCursor.PathHash)
	if err != nil || !found || got.Size != newCursor.Size || got.Sequence != 52 || got.Committed {
		t.Fatalf("new lease after stale commit = %#v, %t, %v", got, found, err)
	}
}

func TestRawBodySequenceFirstWriterWinsAcrossStoreConnections(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.db")
	first, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	record := validRawBodyCursorRecord()
	start := make(chan struct{})
	sequences := make(chan uint64, 2)
	errorsCh := make(chan error, 2)
	for index, storage := range []*Store{first, second} {
		go func() {
			<-start
			sequence, err := storage.ReserveRawBodyCursorSequence(context.Background(), record, uint64(index+61))
			sequences <- sequence
			errorsCh <- err
		}()
	}
	close(start)
	left, right := <-sequences, <-sequences
	if err := <-errorsCh; err != nil {
		t.Fatal(err)
	}
	if err := <-errorsCh; err != nil {
		t.Fatal(err)
	}
	if left == 0 || left != right {
		t.Fatalf("connection leases = %d and %d", left, right)
	}
}
