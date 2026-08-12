package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"cursor/internal/usage"
)

func TestDeleteFactsFTSRefsAndTombstonesIdentity(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	if err := db.IndexSearchDocuments(context.Background(), []SearchDocument{{EntityType: "request", EntityID: "request-1", Field: SearchFieldResponse, Text: "delete me", Project: "cursorhub"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`INSERT INTO observations(id,provenance_key,source_tool,subject_type,subject_id,kind,
		observed_at,capture_level) VALUES ('delete-observation','delete-proof','relay','request','request-1',
		'transcript',?,'transport_full')`, timestamp(queryTestFilter().FromUTC.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := db.IndexSearchDocuments(context.Background(), []SearchDocument{{EntityType: "observation",
		EntityID: "delete-observation", Field: SearchFieldRawJSON, Text: "delete observation"}}); err != nil {
		t.Fatal(err)
	}
	result, err := db.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{Identities: []string{"request-1"}, Filter: queryTestFilter()}}, DeleteOptions{
		GarbageCollect: func(context.Context, *sql.DB) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.RequestsDeleted != 1 || rowCount(t, db, "logical_requests") != 0 || rowCount(t, db, "search_documents") != 0 {
		t.Fatalf("delete result/counts = %#v/%d/%d", result, rowCount(t, db, "logical_requests"), rowCount(t, db, "search_documents"))
	}
	deleted, err := db.IsTombstoned(context.Background(), "request-1")
	if err != nil || !deleted {
		t.Fatalf("tombstone = %v, err=%v", deleted, err)
	}
}

func TestDeleteCommitsWhenPostCommitMaintenanceFails(t *testing.T) {
	for _, test := range []struct {
		name    string
		options func(*testing.T) DeleteOptions
	}{
		{"rebuild", func(t *testing.T) DeleteOptions {
			return DeleteOptions{Rebuild: func(ctx context.Context) error {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("rebuild context has no maintenance deadline")
				}
				return errors.New("rebuild sentinel")
			}}
		}},
		{"garbage collect", func(t *testing.T) DeleteOptions {
			return DeleteOptions{Rebuild: func(context.Context) error { return nil },
				GarbageCollect: func(context.Context, *sql.DB) error { return errors.New("gc sentinel") }}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			db := openTestStore(t)
			seedQueryFacts(t, db)
			result, err := db.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{
				Identities: []string{"request:request-1"},
			}}, test.options(t))
			if err != nil {
				t.Fatalf("Delete() error = %v, want committed result", err)
			}
			if !result.MaintenancePending || result.MaintenanceAction != deleteMaintenanceAction {
				t.Fatalf("delete result = %#v, want pending %q", result, deleteMaintenanceAction)
			}
			assertDeleteCommitted(t, db)
			assertDeleteMaintenanceGap(t, db)
		})
	}
}

func TestDeleteRecoversPriorMaintenanceBeforeClearingMarker(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	if err := db.recordDeleteMaintenanceGap(context.Background(), nowUTC()); err != nil {
		t.Fatal(err)
	}
	result, err := db.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-1"},
	}}, DeleteOptions{Rebuild: func(context.Context) error { return nil },
		GarbageCollect: func(context.Context, *sql.DB) error { return nil }})
	if err != nil || result.MaintenancePending {
		t.Fatalf("delete result = %#v, err=%v", result, err)
	}
	assertNoDeleteMaintenanceGap(t, db)
}

func TestDeleteKeepsMaintenancePendingWhenMarkerClearFails(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	if err := db.recordDeleteMaintenanceGap(context.Background(), nowUTC()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`CREATE TRIGGER fail_delete_maintenance_clear BEFORE DELETE ON data_gaps
		WHEN OLD.id='usage-delete-maintenance' BEGIN SELECT RAISE(ABORT, 'clear sentinel'); END`); err != nil {
		t.Fatal(err)
	}
	result, err := db.Delete(context.Background(), usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-1"},
	}}, DeleteOptions{Rebuild: func(context.Context) error { return nil },
		GarbageCollect: func(context.Context, *sql.DB) error { return nil }})
	if err != nil || !result.MaintenancePending || result.MaintenanceAction != deleteMaintenanceAction {
		t.Fatalf("delete result = %#v, err=%v", result, err)
	}
	assertDeleteMaintenanceGap(t, db)
}

func TestDeleteMaintenanceContextIgnoresParentCancellation(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	cancelParent()
	ctx, cancel := deleteMaintenanceContext(parent)
	defer cancel()
	if ctx.Err() != nil {
		t.Fatalf("maintenance context error = %v", ctx.Err())
	}
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("maintenance context has no deadline")
	}
}

func TestDeleteMaintenanceMarkerContextIgnoresExpiredMaintenanceContext(t *testing.T) {
	maintenanceCtx, cancelMaintenance := context.WithCancel(context.Background())
	cancelMaintenance()
	ctx, cancel := deleteMaintenanceMarkerContext(maintenanceCtx)
	defer cancel()
	if ctx.Err() != nil {
		t.Fatalf("marker context error = %v", ctx.Err())
	}
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("marker context has no deadline")
	}
}

func TestDeletePersistsMarkerAfterMaintenanceCancelsParent(t *testing.T) {
	db := openTestStore(t)
	seedQueryFacts(t, db)
	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()
	_, err := db.Delete(parent, usage.DeleteRequest{Scope: usage.DeleteScope{
		Identities: []string{"request:request-1"},
	}}, DeleteOptions{Rebuild: func(context.Context) error {
		cancelParent()
		return errors.New("rebuild sentinel")
	}})
	if err != nil {
		t.Fatal(err)
	}
	assertDeleteCommitted(t, db)
	assertDeleteMaintenanceGap(t, db)
}

func assertDeleteCommitted(t *testing.T, db *Store) {
	t.Helper()
	if rowCount(t, db, "logical_requests") != 0 {
		t.Fatal("committed delete retained request")
	}
	deleted, err := db.IsTombstoned(context.Background(), "request-1")
	if err != nil || !deleted {
		t.Fatalf("tombstone = %v, err=%v", deleted, err)
	}
}

func assertDeleteMaintenanceGap(t *testing.T, db *Store) {
	t.Helper()
	health, err := db.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, gap := range health.Gaps {
		if gap.ID == deleteMaintenanceGapID && gap.Recoverable && gap.Action == deleteMaintenanceAction && gap.Reason == deleteMaintenanceReason {
			if strings.Contains(gap.Reason, "sentinel") || strings.Contains(gap.Action, "sentinel") {
				t.Fatal("maintenance signal exposed internal error text")
			}
			return
		}
	}
	t.Fatalf("health gaps = %#v, want delete maintenance marker", health.Gaps)
}

func assertNoDeleteMaintenanceGap(t *testing.T, db *Store) {
	t.Helper()
	health, err := db.GetHealth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, gap := range health.Gaps {
		if gap.ID == deleteMaintenanceGapID {
			t.Fatalf("health gaps = %#v, want recovered marker removed", health.Gaps)
		}
	}
}
