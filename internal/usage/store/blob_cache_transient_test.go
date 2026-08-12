package store

import (
	"testing"

	"cursor/internal/appdata"
)

func TestBlobSnapshotWaiterReleasesTransientAfterFlightReplacement(t *testing.T) {
	setUsageHome(t)
	if err := appdata.EnsureAssistantHome(); err != nil {
		t.Fatal(err)
	}
	cache := newBlobSnapshotCache(1, 1)
	transient, relative := stageTransientSnapshot(t)
	flight := &blobSnapshotFlight{done: make(chan struct{}), complete: true,
		waiters: 1, transient: transient}
	close(flight.done)
	cache.inFlight["shared-key"] = &blobSnapshotFlight{done: make(chan struct{})}

	cache.releaseBlobSnapshotWaiter("shared-key", flight)

	requireSecureFileMissing(t, relative, "transient snapshot leaked after the flight was replaced")
}

func stageTransientSnapshot(t *testing.T) (*transientBlobSnapshot, string) {
	t.Helper()
	file, relative, err := appdata.SecureCreateTemp(usageTempRelativeRoot, "cache-transient-")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString("transient snapshot"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return newTransientBlobSnapshot(relative, blobFileIdentity{}, 1), relative
}
