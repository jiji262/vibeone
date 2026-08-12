package runtime

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"cursor/internal/usage/agent"
	"cursor/internal/usage/store"
)

type EventStore interface {
	ListUsageEvents(context.Context, int64, int) ([]store.JournalEvent, error)
	UsageEventBounds(context.Context) (int64, int64, error)
}

// UsageEventBounds exposes the retained event replay window to the watcher.
func (repository *EventRepository) UsageEventBounds(ctx context.Context) (int64, int64, error) {
	if err := contextError(ctx); err != nil {
		return 0, 0, err
	}
	return repository.store.UsageEventBounds(ctx)
}

type EventRepository struct{ store EventStore }

func NewEventRepository(repository EventStore) (*EventRepository, error) {
	if repository == nil {
		return nil, errors.New("usage event store is required")
	}
	return &EventRepository{store: repository}, nil
}

func (repository *EventRepository) ListUsageEvents(ctx context.Context, after int64, limit int) ([]agent.PersistedEvent, error) {
	if err := contextError(ctx); err != nil {
		return nil, err
	}
	if after < 0 || limit <= 0 {
		return nil, fmt.Errorf("usage event bounds are invalid")
	}
	journal, err := repository.store.ListUsageEvents(ctx, after, limit)
	if err != nil {
		return nil, err
	}
	sort.Slice(journal, func(left, right int) bool { return journal[left].Cursor < journal[right].Cursor })
	result := make([]agent.PersistedEvent, 0, len(journal))
	last := after
	for _, item := range journal {
		if item.Cursor <= last {
			return nil, fmt.Errorf("usage event cursors are not strictly increasing")
		}
		last = item.Cursor
		result = append(result, agent.PersistedEvent{
			Cursor: item.Cursor, Name: item.Name, Payload: append([]byte(nil), item.Payload...),
			CreatedAt: item.CreatedAt.UTC(),
		})
	}
	return result, nil
}

var _ EventStore = (*store.Store)(nil)
var _ agent.EventRepository = (*EventRepository)(nil)
