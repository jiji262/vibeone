package store

import (
	"context"
	"strings"
	"testing"
)

func TestFactQueriesUseStableTimeIndexes(t *testing.T) {
	db := openTestStore(t)
	filter := queryTestFilter()
	sessions := sessionFilter(filter)
	sessionSQL, sessionArgs := sessionListStatement(sessions, pageCursor{}, 50)
	assertPlanUses(t, db, sessionSQL, sessionArgs, "sessions_time_id_idx")

	requests := requestFilter(filter)
	requestSQL, requestArgs := requestListStatement(requests, "", pageCursor{}, 50)
	assertPlanUses(t, db, requestSQL, requestArgs, "logical_requests_time_id_idx")

	search := searchFilter(filter)
	searchSQL, searchArgs := searchStatement(search, literalFTSQuery("needle"), pageCursor{}, 50)
	assertPlanUses(t, db, searchSQL, searchArgs, "VIRTUAL TABLE INDEX")
}

func TestPageSummaryQueriesUseRelationshipIndexes(t *testing.T) {
	db := openTestStore(t)
	requestIDs := []string{"request-1", "request-2"}
	requestSQL, requestArgs := attemptsByRequestStatement(requestIDs)
	assertPlanUses(t, db, requestSQL, requestArgs, "network_attempts_request_time_idx")

	sessionIDs := []string{"session-1", "session-2"}
	countSQL, countArgs := sessionSummaryCountStatement(sessionIDs)
	assertPlanUses(t, db, countSQL, countArgs, "logical_requests_session_time_idx")
	assertPlanUses(t, db, countSQL, countArgs, "network_attempts_request_time_idx")
	attemptSQL, attemptArgs := attemptsBySessionStatement(sessionIDs)
	assertPlanUses(t, db, attemptSQL, attemptArgs, "logical_requests_session_time_idx")
	assertPlanUses(t, db, attemptSQL, attemptArgs, "network_attempts_request_time_idx")
}

func assertPlanUses(t *testing.T, store *Store, statement string, args []any, expected string) {
	t.Helper()
	rows, err := store.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+statement, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail)
		plan.WriteByte('\n')
	}
	if !strings.Contains(plan.String(), expected) {
		t.Fatalf("query plan does not use %q:\n%s", expected, plan.String())
	}
	for _, fullScan := range []string{"SCAN sessions", "SCAN logical_requests"} {
		if strings.Contains(plan.String(), fullScan) && !strings.Contains(plan.String(), "USING INDEX") {
			t.Fatalf("fact full scan in plan:\n%s", plan.String())
		}
	}
}
