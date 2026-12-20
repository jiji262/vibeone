package store

import (
	"context"
	"strings"
	"testing"
)

// callsByTimePlan 是按时刻区间走调用表主键的计划片段。
const callsByTimePlan = "SEARCH c USING PRIMARY KEY (started_at>? AND started_at<?)"

func TestFactQueriesUseStableTimeIndexes(t *testing.T) {
	db := openTestStore(t)
	filter := queryTestFilter()
	sessions := sessionFilter(filter)
	sessionSQL, sessionArgs := sessionListStatement(sessions, pageCursor{}, 50)
	assertPlanUses(t, db, sessionSQL, sessionArgs, "session_rows_ended_idx")

	requests := requestFilter(filter)
	requestSQL, requestArgs := requestListStatement(requests, "", pageCursor{}, 50)
	assertPlanUses(t, db, requestSQL, requestArgs, callsByTimePlan)

	search := searchFilter(filter)
	searchSQL, searchArgs := searchStatement(search, literalFTSQuery("needle"), pageCursor{}, 50)
	assertPlanUses(t, db, searchSQL, searchArgs, "VIRTUAL TABLE INDEX")
}

func TestPageSummaryQueriesUseRelationshipIndexes(t *testing.T) {
	db := openTestStore(t)
	requestIDs := []string{"request-1", "request-2"}
	requestSQL, requestArgs := attemptsByRequestStatement(requestIDs)
	assertPlanUses(t, db, requestSQL, requestArgs, "calls_uid_idx")

	sessionIDs := []string{"session-1", "session-2"}
	attemptSQL, attemptArgs := attemptsBySessionStatement(sessionIDs)
	assertPlanUses(t, db, attemptSQL, attemptArgs, "SEARCH owner USING")
	assertPlanUses(t, db, attemptSQL, attemptArgs, callsByTimePlan)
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
	for _, line := range strings.Split(plan.String(), "\n") {
		if strings.HasPrefix(line, "SCAN ") && !strings.Contains(line, " INDEX") {
			t.Fatalf("fact full scan in plan:\n%s", plan.String())
		}
	}
}
