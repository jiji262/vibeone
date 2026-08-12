package runtime

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage/store"
)

func TestIncrementalIndexHookOwnsBackgroundDrainLifecycle(t *testing.T) {
	repository := &blockingIncrementalSearchStore{started: make(chan struct{}), stopped: make(chan struct{})}
	indexer, err := NewIncrementalIndexer(repository, &rangeReaderStub{})
	if err != nil {
		t.Fatal(err)
	}
	hook, err := NewIncrementalIndexHook(indexer)
	if err != nil {
		t.Fatal(err)
	}
	if err := hook.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-repository.started:
	case <-time.After(time.Second):
		t.Fatal("background pending drain did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := hook.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-repository.stopped:
	default:
		t.Fatal("shutdown returned before pending drain stopped")
	}
}

type blockingIncrementalSearchStore struct {
	started chan struct{}
	stopped chan struct{}
}

func (stub *blockingIncrementalSearchStore) ListPendingSearchIndexJobs(ctx context.Context, _ store.SearchIndexJobQuery) ([]store.SearchIndexJob, error) {
	close(stub.started)
	<-ctx.Done()
	close(stub.stopped)
	return nil, ctx.Err()
}

func (*blockingIncrementalSearchStore) CompleteSearchIndexJobStream(context.Context, store.SearchIndexJob, store.SearchIndexExtractFunc) (bool, error) {
	return false, nil
}

func (*blockingIncrementalSearchStore) FailSearchIndexJob(context.Context, store.SearchIndexJob, error) error {
	return nil
}
