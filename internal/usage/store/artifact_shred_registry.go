package store

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"

	"cursor/internal/appdata"
)

var shreddedArtifactRegistry = struct {
	sync.RWMutex
	ids map[string]struct{}
}{ids: make(map[string]struct{})}

func markShreddedArtifacts(ids []string) {
	shreddedArtifactRegistry.Lock()
	defer shreddedArtifactRegistry.Unlock()
	for _, id := range uniqueStrings(ids) {
		shreddedArtifactRegistry.ids[shreddedArtifactKey(id)] = struct{}{}
	}
}

func isShreddedArtifact(id string) bool {
	shreddedArtifactRegistry.RLock()
	defer shreddedArtifactRegistry.RUnlock()
	_, exists := shreddedArtifactRegistry.ids[shreddedArtifactKey(id)]
	return exists
}

func shreddedArtifactKey(id string) string {
	return filepath.Clean(appdata.UsageDataRootPath()) + "\x00" + id
}

func (store *Store) loadShreddedArtifactRegistry(ctx context.Context) error {
	if err := usageMutationMu.LockContext(ctx); err != nil {
		return err
	}
	defer usageMutationMu.Unlock()
	rows, err := store.db.QueryContext(ctx, `SELECT canonical_id FROM tombstones WHERE entity_type='artifact'`)
	if err != nil {
		return fmt.Errorf("load usage artifact privacy tombstones: %w", err)
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("scan usage artifact privacy tombstone: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate usage artifact privacy tombstones: %w", err)
	}
	markShreddedArtifacts(ids)
	return nil
}
