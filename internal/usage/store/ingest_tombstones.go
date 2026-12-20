package store

import (
	"context"
	"database/sql"
	"fmt"

	"cursor/internal/usage"
)

type ingestFilter struct {
	ctx                              context.Context
	tx                               *sql.Tx
	sessions, requests, attempts     map[string]struct{}
	events, blockedEvents            map[string]struct{}
	blockedSessions, blockedRequests map[string]struct{}
	blockedAttempts                  map[string]struct{}
	removedArtifacts, keptArtifacts  map[string]struct{}
	tombstones                       map[string]bool
}

type ingestReference struct {
	kind, id      string
	kept, blocked map[string]struct{}
}

func (store *Store) filterIngestBatch(ctx context.Context, batch usage.IngestBatch) (usage.IngestBatch, error) {
	tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return batch, fmt.Errorf("begin usage tombstone filter: %w", err)
	}
	defer tx.Rollback()
	// 先定下每次调用的编号再看墓碑:删掉的是哪一次,墓碑上记的就是那一次的编号。
	if err := separateReusedIDs(ctx, tx, batch); err != nil {
		return batch, err
	}
	filtered, err := filterTombstonedBatch(ctx, tx, batch)
	if err != nil {
		return batch, err
	}
	if err := tx.Commit(); err != nil {
		return batch, fmt.Errorf("commit usage tombstone filter: %w", err)
	}
	return filtered, nil
}

func filterTombstonedBatch(ctx context.Context, tx *sql.Tx, batch usage.IngestBatch) (usage.IngestBatch, error) {
	filter := &ingestFilter{ctx: ctx, tx: tx, sessions: idSet(), requests: idSet(), attempts: idSet(),
		events: idSet(), blockedEvents: idSet(),
		blockedSessions: idSet(), blockedRequests: idSet(), blockedAttempts: idSet(),
		removedArtifacts: idSet(), keptArtifacts: idSet(), tombstones: make(map[string]bool)}
	var err error
	batch.Sessions, err = filter.sessionsFrom(batch.Sessions)
	if err == nil {
		batch.Requests, err = filter.requestsFrom(batch.Requests)
	}
	if err == nil {
		batch.Attempts, err = filter.attemptsFrom(batch.Attempts)
	}
	if err == nil {
		batch.Events, err = filter.eventsFrom(batch.Events)
	}
	if err == nil {
		batch.Observations, err = filter.observationsFrom(batch.Observations)
	}
	if err == nil {
		batch.LegacyDaily, err = filter.legacyFrom(batch.LegacyDaily)
	}
	if err == nil {
		batch.Artifacts, err = filter.artifactsFrom(batch.Artifacts)
	}
	return batch, err
}

func (filter *ingestFilter) sessionsFrom(items []usage.Session) ([]usage.Session, error) {
	kept := make([]usage.Session, 0, len(items))
	for _, item := range items {
		removed, err := filter.tombstoned("session", item.ID)
		if err != nil {
			return nil, err
		}
		if !removed {
			kept = append(kept, item)
			filter.sessions[item.ID] = struct{}{}
		} else {
			filter.blockedSessions[item.ID] = struct{}{}
		}
	}
	return kept, nil
}

func (filter *ingestFilter) requestsFrom(items []usage.LogicalRequest) ([]usage.LogicalRequest, error) {
	kept := make([]usage.LogicalRequest, 0, len(items))
	for _, item := range items {
		removed, err := filter.tombstoned("request", item.ID)
		if err == nil && !removed {
			removed, err = filter.referenceBlocked(ingestReference{
				"session", item.SessionID, filter.sessions, filter.blockedSessions})
		}
		if err != nil {
			return nil, err
		}
		if !removed {
			kept = append(kept, item)
			filter.requests[item.ID] = struct{}{}
		} else {
			filter.blockedRequests[item.ID] = struct{}{}
		}
	}
	return kept, nil
}

func (filter *ingestFilter) attemptsFrom(items []usage.NetworkAttempt) ([]usage.NetworkAttempt, error) {
	kept := make([]usage.NetworkAttempt, 0, len(items))
	for _, item := range items {
		blocked, err := filter.referenceBlocked(ingestReference{
			"request", item.RequestID, filter.requests, filter.blockedRequests})
		if err != nil {
			return nil, err
		}
		if !blocked {
			kept = append(kept, item)
			filter.attempts[item.ID] = struct{}{}
		} else {
			filter.blockedAttempts[item.ID] = struct{}{}
		}
	}
	return kept, nil
}

func (filter *ingestFilter) eventsFrom(items []usage.Event) ([]usage.Event, error) {
	kept := make([]usage.Event, 0, len(items))
	for _, item := range items {
		available, err := filter.eventReferencesAvailable(item)
		if err != nil {
			return nil, err
		}
		if !available {
			filter.blockedEvents[item.ID] = struct{}{}
			filter.removeArtifact(item.ArtifactID)
			continue
		}
		item.ArtifactID, err = filter.detachTombstonedArtifact(item.ArtifactID)
		if err != nil {
			return nil, err
		}
		kept = append(kept, item)
		filter.events[item.ID] = struct{}{}
		filter.keepArtifact(item.ArtifactID)
	}
	return kept, nil
}

func (filter *ingestFilter) eventReferencesAvailable(item usage.Event) (bool, error) {
	references := []ingestReference{{"session", item.SessionID, filter.sessions, filter.blockedSessions},
		{"request", item.RequestID, filter.requests, filter.blockedRequests},
		{"attempt", item.AttemptID, filter.attempts, filter.blockedAttempts}}
	for _, reference := range references {
		blocked, err := filter.referenceBlocked(reference)
		if err != nil || blocked {
			return !blocked, err
		}
	}
	return true, nil
}

func (filter *ingestFilter) observationsFrom(items []usage.Observation) ([]usage.Observation, error) {
	kept := make([]usage.Observation, 0, len(items))
	for _, item := range items {
		available, err := filter.observationSubjectAvailable(item)
		if err != nil {
			return nil, err
		}
		if !available {
			filter.removeArtifact(item.ArtifactID)
			continue
		}
		item.ArtifactID, err = filter.detachTombstonedArtifact(item.ArtifactID)
		if err != nil {
			return nil, err
		}
		kept = append(kept, item)
		filter.keepArtifact(item.ArtifactID)
	}
	return kept, nil
}

func (filter *ingestFilter) observationSubjectAvailable(item usage.Observation) (bool, error) {
	references := map[string]struct {
		kept, blocked map[string]struct{}
	}{"session": {filter.sessions, filter.blockedSessions}, "request": {filter.requests, filter.blockedRequests},
		"attempt": {filter.attempts, filter.blockedAttempts}, "event": {filter.events, filter.blockedEvents}}
	reference, known := references[item.SubjectType]
	if !known || item.SubjectID == "" {
		return true, nil
	}
	blocked, err := filter.referenceBlocked(ingestReference{
		item.SubjectType, item.SubjectID, reference.kept, reference.blocked})
	return !blocked, err
}

func (filter *ingestFilter) referenceBlocked(reference ingestReference) (bool, error) {
	if reference.id == "" {
		return false, nil
	}
	if _, exists := reference.kept[reference.id]; exists {
		return false, nil
	}
	if _, removed := reference.blocked[reference.id]; removed {
		return true, nil
	}
	return filter.tombstoned(reference.kind, reference.id)
}

func (filter *ingestFilter) tombstoned(kind, id string) (bool, error) {
	key := kind + "\x00" + id
	if removed, exists := filter.tombstones[key]; exists {
		return removed, nil
	}
	var removed bool
	err := filter.tx.QueryRowContext(filter.ctx, `SELECT EXISTS(SELECT 1 FROM tombstones
		WHERE entity_type=? AND canonical_id=?)`, kind, id).Scan(&removed)
	if err != nil {
		return false, fmt.Errorf("query usage %s tombstone %s: %w", kind, id, err)
	}
	filter.tombstones[key] = removed
	return removed, nil
}

func (filter *ingestFilter) legacyFrom(items []usage.LegacyDailyUsage) ([]usage.LegacyDailyUsage, error) {
	kept := make([]usage.LegacyDailyUsage, 0, len(items))
	for _, item := range items {
		var err error
		item.ArtifactID, err = filter.detachTombstonedArtifact(item.ArtifactID)
		if err != nil {
			return nil, err
		}
		filter.keepArtifact(item.ArtifactID)
		kept = append(kept, item)
	}
	return kept, nil
}

func (filter *ingestFilter) artifactsFrom(items []usage.Artifact) ([]usage.Artifact, error) {
	kept := make([]usage.Artifact, 0, len(items))
	for _, item := range items {
		shredded, err := filter.tombstoned("artifact", item.ID)
		if err != nil {
			return nil, err
		}
		if shredded {
			filter.removeArtifact(item.ID)
			continue
		}
		_, removed := filter.removedArtifacts[item.ID]
		_, referenced := filter.keptArtifacts[item.ID]
		if !removed || referenced {
			kept = append(kept, item)
		}
	}
	return kept, nil
}

func (filter *ingestFilter) detachTombstonedArtifact(id string) (string, error) {
	if id == "" {
		return "", nil
	}
	shredded, err := filter.tombstoned("artifact", id)
	if err != nil || !shredded {
		return id, err
	}
	filter.removeArtifact(id)
	return "", nil
}

func (filter *ingestFilter) removeArtifact(id string) {
	if id != "" {
		filter.removedArtifacts[id] = struct{}{}
	}
}

func (filter *ingestFilter) keepArtifact(id string) {
	if id != "" {
		filter.keptArtifacts[id] = struct{}{}
	}
}

func idSet() map[string]struct{} { return make(map[string]struct{}) }
