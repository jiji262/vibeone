package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/aggregate"
)

type bucketCacheChangePlan struct {
	enabled                            bool
	instants                           []time.Time
	sessionIDs, requestIDs, attemptIDs []string
	observationIDs, legacyIDs          []string
}

func (store *Store) planBucketCacheChangesTx(ctx context.Context, tx *sql.Tx,
	batch usage.IngestBatch) (bucketCacheChangePlan, error) {
	plan := newBucketCacheChangePlan(batch)
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM bucket_cache_timezones)`).Scan(&plan.enabled); err != nil {
		return plan, err
	}
	if !plan.enabled {
		return plan, nil
	}
	if err := plan.expandObservationSubjects(ctx, tx); err != nil {
		return plan, err
	}
	if err := plan.collectStoredInstants(ctx, tx); err != nil {
		return plan, err
	}
	return plan, nil
}

func newBucketCacheChangePlan(batch usage.IngestBatch) bucketCacheChangePlan {
	plan := bucketCacheChangePlan{}
	for _, item := range batch.Sessions {
		plan.sessionIDs = append(plan.sessionIDs, item.ID)
		plan.instants = append(plan.instants, item.StartedAt)
	}
	for _, item := range batch.Requests {
		plan.requestIDs = append(plan.requestIDs, item.ID)
		plan.instants = append(plan.instants, item.StartedAt)
	}
	for _, item := range batch.Attempts {
		plan.attemptIDs = append(plan.attemptIDs, item.ID)
		plan.requestIDs = append(plan.requestIDs, item.RequestID)
	}
	for _, item := range batch.Observations {
		plan.observationIDs = append(plan.observationIDs, item.ID)
		plan.addSubject(item.SubjectType, item.SubjectID)
	}
	for _, item := range batch.LegacyDaily {
		plan.legacyIDs = append(plan.legacyIDs, item.ID)
		plan.addLegacyInstant(item.Date, item.Timezone)
	}
	plan.normalizeIDs()
	return plan
}

func (plan *bucketCacheChangePlan) addSubject(kind, id string) {
	switch kind {
	case "session":
		plan.sessionIDs = append(plan.sessionIDs, id)
	case "request":
		plan.requestIDs = append(plan.requestIDs, id)
	case "attempt":
		if request, inferred := usage.InferredAttemptRequest(id); inferred {
			plan.requestIDs = append(plan.requestIDs, request)
			return
		}
		plan.attemptIDs = append(plan.attemptIDs, id)
	}
}

func (plan *bucketCacheChangePlan) addLegacyInstant(date, timezone string) {
	location, err := time.LoadLocation(timezone)
	if err != nil {
		return
	}
	if at, err := time.ParseInLocation("2006-01-02", date, location); err == nil {
		plan.instants = append(plan.instants, at.UTC())
	}
}

func (plan *bucketCacheChangePlan) normalizeIDs() {
	plan.sessionIDs = uniqueStrings(plan.sessionIDs)
	plan.requestIDs = uniqueStrings(plan.requestIDs)
	plan.attemptIDs = uniqueStrings(plan.attemptIDs)
	plan.observationIDs = uniqueStrings(plan.observationIDs)
	plan.legacyIDs = uniqueStrings(plan.legacyIDs)
}

func (plan *bucketCacheChangePlan) expandObservationSubjects(ctx context.Context, tx *sql.Tx) error {
	if len(plan.observationIDs) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT subject_type,subject_id FROM observations WHERE id IN (`+
		placeholders(len(plan.observationIDs))+`)`, stringArgs(plan.observationIDs)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, id string
		if err := rows.Scan(&kind, &id); err != nil {
			return err
		}
		plan.addSubject(kind, id)
	}
	plan.normalizeIDs()
	return rows.Err()
}

func (plan *bucketCacheChangePlan) collectStoredInstants(ctx context.Context, tx *sql.Tx) error {
	queries := []struct {
		query string
		ids   []string
	}{{`SELECT started_at FROM sessions WHERE id IN (%s)`, plan.sessionIDs},
		{`SELECT r.started_at FROM logical_requests r WHERE r.id IN (%s)`, plan.requestIDs},
		{`SELECT s.started_at FROM logical_requests r JOIN sessions s ON s.session_row=r.session_row WHERE r.id IN (%s)`, plan.requestIDs},
		{`SELECT r.started_at FROM network_attempts a JOIN logical_requests r ON r.id=a.request_id WHERE a.attempt_uid IN (%s)`, plan.attemptIDs},
		{`SELECT s.started_at FROM network_attempts a JOIN sessions s ON s.session_row=a.session_row WHERE a.attempt_uid IN (%s)`, plan.attemptIDs}}
	for _, item := range queries {
		if err := plan.collectTimes(ctx, tx, item.query, item.ids); err != nil {
			return err
		}
	}
	return plan.collectLegacyTimes(ctx, tx)
}

func (plan *bucketCacheChangePlan) collectTimes(ctx context.Context, tx *sql.Tx, query string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, fmt.Sprintf(query, placeholders(len(ids))), idArgs(ids)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		if err := rows.Scan(&at); err != nil {
			return err
		}
		plan.instants = append(plan.instants, timeFromMicros(at))
	}
	return rows.Err()
}

func (plan *bucketCacheChangePlan) collectLegacyTimes(ctx context.Context, tx *sql.Tx) error {
	if len(plan.legacyIDs) == 0 {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT usage_date,timezone FROM legacy_usage_daily WHERE id IN (`+
		placeholders(len(plan.legacyIDs))+`)`, stringArgs(plan.legacyIDs)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var date, timezone string
		if err := rows.Scan(&date, &timezone); err != nil {
			return err
		}
		plan.addLegacyInstant(date, timezone)
	}
	return rows.Err()
}

func (store *Store) rebuildAffectedBucketCachesTx(ctx context.Context, tx *sql.Tx,
	plan bucketCacheChangePlan) error {
	if !plan.enabled {
		return nil
	}
	if err := plan.expandObservationSubjects(ctx, tx); err != nil {
		return err
	}
	if err := plan.collectStoredInstants(ctx, tx); err != nil {
		return err
	}
	zones, err := registeredBucketZones(ctx, tx)
	if err != nil {
		return err
	}
	for _, zone := range zones {
		if err := store.rebuildChangedStarts(ctx, newBucketWriter(tx, zone), plan.instants); err != nil {
			return err
		}
	}
	return nil
}

func (store *Store) rebuildChangedStarts(ctx context.Context, writer bucketWriter, instants []time.Time) error {
	location, err := time.LoadLocation(writer.zone.timezone)
	if err != nil {
		return err
	}
	starts := make(map[int64]time.Time)
	for _, at := range instants {
		start := aggregate.BucketStart(at, location)
		starts[timestamp(start)] = start
	}
	for _, start := range starts {
		if err := store.rebuildBucketStartTx(ctx, writer, location, start); err != nil {
			return err
		}
	}
	return nil
}
