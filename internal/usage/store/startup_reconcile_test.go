package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

const crashPutHelper = "VIBEONE_USAGE_CRASH_PUT_HELPER"
const startupReferencedContent = "referenced startup evidence"

func TestOpenReconcilesCrashOnlyOrphanSubprocess(t *testing.T) {
	usagetest.WithRawEvidence(t)
	if os.Getenv(crashPutHelper) == "1" {
		runCrashPutHelper(t)
		return
	}
	setUsageHome(t)
	ctx := context.Background()
	path := appdata.UsageDatabasePath()
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	seedQueryFacts(t, db)
	referenced := seedStartupReferencedArtifact(t, ctx, db)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	orphanID := runCrashPutSubprocess(t)

	reopened, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	reopened.AwaitStartupMaintenance()
	t.Cleanup(func() { _ = reopened.Close() })
	if reader, err := NewBlobStore().Open(ctx, orphanID); err == nil {
		_ = reader.Close()
		t.Fatal("startup retained subprocess crash-only CAS orphan")
	}
	assertStartupReferencedArtifact(t, ctx, referenced.ID)
}

func TestStartupReconcileFailureLeavesHealthMarker(t *testing.T) {
	setUsageHome(t)
	db, err := Open(context.Background(), appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	db.AwaitStartupMaintenance()
	t.Cleanup(func() { _ = db.Close() })
	db.reconcile = func(context.Context, *sql.DB) (ReconcileReport, error) {
		return ReconcileReport{}, errors.New("reconcile failpoint")
	}
	db.recoverMaintenanceOnOpen(context.Background())
	assertStartupReconcileGap(t, db, true)
	blobs := NewBlobStore()
	db.reconcile = blobs.Reconcile
	db.recoverMaintenanceOnOpen(context.Background())
	assertStartupReconcileGap(t, db, false)
}

func TestCustomDeleteRecoveryDoesNotCollectProductionCAS(t *testing.T) {
	setUsageHome(t)
	ctx := context.Background()
	production, err := Open(ctx, appdata.UsageDatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	production.AwaitStartupMaintenance()
	seedQueryFacts(t, production)
	referenced := seedStartupReferencedArtifact(t, ctx, production)
	if err := production.Close(); err != nil {
		t.Fatal(err)
	}
	customPath := filepath.Join(t.TempDir(), "usage.db")
	custom, err := Open(ctx, customPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := custom.recordDeleteMaintenanceGap(ctx, nowUTC()); err != nil {
		t.Fatal(err)
	}
	if err := custom.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, customPath)
	if err != nil {
		t.Fatal(err)
	}
	reopened.AwaitStartupMaintenance()
	t.Cleanup(func() { _ = reopened.Close() })
	assertNoDeleteMaintenanceGap(t, reopened)
	assertStartupReferencedArtifact(t, ctx, referenced.ID)
}

func runCrashPutHelper(t *testing.T) {
	t.Helper()
	artifact, err := NewBlobStore().Put(context.Background(), strings.NewReader("crash-only orphan"))
	if err != nil {
		t.Fatal(err)
	}
	clearPendingArtifacts([]usage.Artifact{artifact})
	fmt.Printf("CRASH_ORPHAN_ID=%s\n", artifact.ID)
}

func runCrashPutSubprocess(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(executable, "-test.run=^TestOpenReconcilesCrashOnlyOrphanSubprocess$")
	command.Env = append(os.Environ(), crashPutHelper+"=1")
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("crash Put helper: %v\n%s", err, output)
	}
	for _, line := range strings.Split(string(output), "\n") {
		if id := strings.TrimPrefix(line, "CRASH_ORPHAN_ID="); id != line {
			return id
		}
	}
	t.Fatalf("crash Put helper omitted artifact ID: %s", output)
	return ""
}

func seedStartupReferencedArtifact(t *testing.T, ctx context.Context, db *Store) usage.Artifact {
	t.Helper()
	artifact := rawArtifact([]byte(startupReferencedContent))
	event := usage.Event{ID: "startup-referenced-event", SessionID: "session-parent",
		RequestID: "request-1", AttemptID: "attempt-1", Type: "raw", At: queryTestFilter().FromUTC,
		CaptureLevel: usage.CaptureLevelTransportFull, ArtifactID: artifact.ID}
	batch := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{artifact}, Events: []usage.Event{event}}
	if err := db.Ingest(ctx, batch); err != nil {
		t.Fatal(err)
	}
	return artifact
}

func assertStartupReferencedArtifact(t *testing.T, ctx context.Context, id string) {
	t.Helper()
	reader, err := NewBlobStore().Open(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	content, readErr := io.ReadAll(reader)
	if err := errors.Join(readErr, reader.Close()); err != nil || string(content) != startupReferencedContent {
		t.Fatalf("artifact content = %q, err=%v", content, err)
	}
}

func assertStartupReconcileGap(t *testing.T, db *Store, want bool) {
	t.Helper()
	health, err := db.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, gap := range health.Gaps {
		if gap.ID == startupReconcileGapID {
			if !want || !gap.Recoverable || gap.Action != startupReconcileAction || gap.Reason != startupReconcileReason {
				t.Fatalf("startup reconcile gap = %#v, want=%v", gap, want)
			}
			return
		}
	}
	if want {
		t.Fatalf("health gaps = %#v, want startup reconcile marker", health.Gaps)
	}
}
