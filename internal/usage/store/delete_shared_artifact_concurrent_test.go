package store

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func TestDeleteArtifactTombstoneRejectsPutAfterCommit(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	db, original := seedSharedRequestArtifact(t, ctx)
	t.Cleanup(func() { _ = db.Close() })
	gcStarted := make(chan struct{})
	releaseGC := make(chan struct{})
	deleteDone := make(chan error, 1)
	defer closeIfOpen(releaseGC)

	go func() {
		barrier := privacyGCBarrier{store: db, id: original.ID, started: gcStarted, release: releaseGC}
		_, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
			Identities: []string{"request:request-a"},
		}}, DeleteOptions{GarbageCollect: barrier.run,
			Rebuild: func(context.Context) error { return nil }})
		deleteDone <- err
	}()
	<-gcStarted // The delete transaction committed and released the mutation lock.

	if _, err := NewBlobStore().Put(ctx, bytes.NewReader(original.Content)); err == nil {
		t.Fatal("artifact publisher accepted a privacy-tombstoned hash after delete commit")
	}
	close(releaseGC)
	if err := <-deleteDone; err != nil {
		t.Fatal(err)
	}
	assertSharedArtifactShredded(t, db, original.ID)
	assertRetainedRequestDetached(t, db)
}

func TestDeleteForceGCTombstonedArtifactWithAbandonedPendingPublisher(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	db, original := seedSharedRequestArtifact(t, ctx)
	t.Cleanup(func() { _ = db.Close() })
	pending, err := NewBlobStore().Put(ctx, bytes.NewReader(original.Content))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { clearPendingArtifactLeases([]usage.Artifact{pending}) })
	if _, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-a"},
	}}, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	assertSharedArtifactShredded(t, db, original.ID)
}

func TestOpenReloadsArtifactPrivacyTombstonesBeforePublish(t *testing.T) {
	usagetest.WithRawEvidence(t)
	setUsageHome(t)
	ctx := context.Background()
	db, original := seedSharedRequestArtifact(t, ctx)
	path := db.path
	if _, err := db.Delete(ctx, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-a"},
	}}, DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	clearCurrentRootShreddedArtifacts()
	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	reopened.AwaitStartupMaintenance()
	t.Cleanup(func() { _ = reopened.Close() })
	if _, err := NewBlobStore().Put(ctx, bytes.NewReader(original.Content)); err == nil {
		t.Fatal("restart did not reload artifact privacy tombstone")
	}
	assertSharedArtifactShredded(t, reopened, original.ID)
}

type privacyGCBarrier struct {
	store   *Store
	id      string
	started chan<- struct{}
	release <-chan struct{}
}

func (barrier privacyGCBarrier) run(ctx context.Context, _ *sql.DB) error {
	close(barrier.started)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-barrier.release:
		return barrier.store.garbageCollectArtifactIDs(ctx, []string{barrier.id})
	}
}

func closeIfOpen(channel chan struct{}) {
	select {
	case <-channel:
	default:
		close(channel)
	}
}

func clearCurrentRootShreddedArtifacts() {
	prefix := filepath.Clean(appdata.UsageDataRootPath()) + "\x00"
	shreddedArtifactRegistry.Lock()
	defer shreddedArtifactRegistry.Unlock()
	for key := range shreddedArtifactRegistry.ids {
		if strings.HasPrefix(key, prefix) {
			delete(shreddedArtifactRegistry.ids, key)
		}
	}
}
