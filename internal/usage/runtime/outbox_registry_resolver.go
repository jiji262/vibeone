package runtime

import (
	"context"
	"errors"
	"sync"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

const OutboxSnapshotCacheLimit = 16

type snapshotCacheEntry struct {
	planner     SnapshotPlanner
	release     SnapshotRelease
	releaseOnce sync.Once
	inflight    int
	stamp       uint64
	cached      bool
}

type snapshotResolution struct {
	done chan struct{}
	err  error
}

func (registry *OutboxRegistry) plannerFor(
	ctx context.Context,
	envelope realtime.CaptureEnvelope,
) (SnapshotPlanner, func(), error) {
	if !registry.beginUse() {
		return nil, nil, ErrOutboxRegistryClosed
	}
	snapshotID := envelope.Attributes[otel.FanoutSnapshotAttribute]
	if active := registry.acquire(snapshotID); active != nil {
		return active.planner, func() {
			registry.release(active)
			registry.endUse()
		}, nil
	}
	if snapshotID == "" {
		registry.endUse()
		return nil, nil, ErrOutboxPlannerUnavailable
	}
	entry, err := registry.resolveSnapshot(ctx, snapshotID)
	if err != nil {
		registry.endUse()
		return nil, nil, ErrOutboxSnapshotUnavailable
	}
	return entry.planner, func() {
		registry.releaseSnapshot(entry)
		registry.endUse()
	}, nil
}

func (registry *OutboxRegistry) beginUse() bool {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.closing {
		return false
	}
	registry.useCount++
	return true
}

func (registry *OutboxRegistry) endUse() {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registry.useCount--
	if registry.closing && registry.useCount == 0 {
		close(registry.useDrained)
	}
}

func (registry *OutboxRegistry) resolveSnapshot(
	ctx context.Context,
	snapshotID string,
) (*snapshotCacheEntry, error) {
	for {
		entry, flight, leader := registry.snapshotLookup(snapshotID)
		if entry != nil {
			return entry, nil
		}
		if leader {
			return registry.resolveSnapshotLeader(ctx, snapshotID, flight)
		}
		select {
		case <-flight.done:
			if flight.err != nil {
				return nil, flight.err
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (registry *OutboxRegistry) snapshotLookup(
	snapshotID string,
) (*snapshotCacheEntry, *snapshotResolution, bool) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if entry := registry.snapshots[snapshotID]; entry != nil {
		registry.stamp++
		entry.stamp, entry.inflight = registry.stamp, entry.inflight+1
		return entry, nil, false
	}
	if flight := registry.resolving[snapshotID]; flight != nil {
		return nil, flight, false
	}
	flight := &snapshotResolution{done: make(chan struct{})}
	registry.resolving[snapshotID] = flight
	return nil, flight, true
}

func (registry *OutboxRegistry) resolveSnapshotLeader(
	ctx context.Context,
	snapshotID string,
	flight *snapshotResolution,
) (*snapshotCacheEntry, error) {
	if registry.resolver == nil {
		registry.finishResolution(snapshotID, flight, nil, nil, ErrOutboxSnapshotUnavailable)
		return nil, ErrOutboxSnapshotUnavailable
	}
	planner, release, err := registry.resolver.Resolve(ctx, snapshotID)
	if err == nil && (planner == nil || planner.SnapshotID() != snapshotID) {
		err = ErrOutboxSnapshotUnavailable
	}
	entry := registry.finishResolution(snapshotID, flight, planner, release, err)
	if err != nil {
		return nil, err
	}
	return entry, nil
}

func (registry *OutboxRegistry) finishResolution(
	snapshotID string,
	flight *snapshotResolution,
	planner SnapshotPlanner,
	release SnapshotRelease,
	err error,
) *snapshotCacheEntry {
	registry.mu.Lock()
	delete(registry.resolving, snapshotID)
	flight.err = err
	var evicted *snapshotCacheEntry
	var entry *snapshotCacheEntry
	if err == nil {
		evicted = registry.evictSnapshotLocked()
		registry.stamp++
		entry = &snapshotCacheEntry{planner: planner, release: release,
			inflight: 1, stamp: registry.stamp, cached: true}
		registry.snapshots[snapshotID] = entry
	}
	close(flight.done)
	registry.mu.Unlock()
	registry.releaseSnapshotIfIdle(evicted)
	if err != nil && release != nil {
		release()
	}
	return entry
}

func (registry *OutboxRegistry) evictSnapshotLocked() *snapshotCacheEntry {
	if len(registry.snapshots) < OutboxSnapshotCacheLimit {
		return nil
	}
	var oldestID string
	var oldest *snapshotCacheEntry
	for id, entry := range registry.snapshots {
		if oldest == nil || entry.stamp < oldest.stamp {
			oldestID, oldest = id, entry
		}
	}
	delete(registry.snapshots, oldestID)
	oldest.cached = false
	return oldest
}

func (registry *OutboxRegistry) releaseSnapshot(entry *snapshotCacheEntry) {
	registry.mu.Lock()
	entry.inflight--
	idle := !entry.cached && entry.inflight == 0
	registry.mu.Unlock()
	if idle {
		entry.releaseOnce.Do(entry.releaseValue)
	}
}

func (registry *OutboxRegistry) releaseSnapshotIfIdle(entry *snapshotCacheEntry) {
	if entry == nil {
		return
	}
	registry.mu.Lock()
	idle := entry.inflight == 0
	registry.mu.Unlock()
	if idle {
		entry.releaseOnce.Do(entry.releaseValue)
	}
}

func (entry *snapshotCacheEntry) releaseValue() {
	if entry.release != nil {
		entry.release()
	}
}

func (registry *OutboxRegistry) Close(ctx context.Context) error {
	if ctx == nil {
		return errors.New("outbox registry close context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	drained := registry.beginRegistryClose()
	select {
	case <-drained:
		return registry.waitForRegistryRelease(ctx)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (registry *OutboxRegistry) waitForRegistryRelease(ctx context.Context) error {
	registry.closeOnce.Do(func() { go registry.releaseAll() })
	select {
	case <-registry.closeDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (registry *OutboxRegistry) releaseAll() {
	registry.releaseAllSnapshots()
	close(registry.closeDone)
}

func (registry *OutboxRegistry) beginRegistryClose() <-chan struct{} {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if !registry.closing {
		registry.closing = true
		if registry.useCount == 0 {
			close(registry.useDrained)
		}
	}
	return registry.useDrained
}

func (registry *OutboxRegistry) releaseAllSnapshots() {
	registry.mu.Lock()
	entries := make([]*snapshotCacheEntry, 0, len(registry.snapshots))
	for id, entry := range registry.snapshots {
		delete(registry.snapshots, id)
		entry.cached = false
		entries = append(entries, entry)
	}
	active := registry.active
	registry.mu.Unlock()
	for _, entry := range entries {
		entry.releaseOnce.Do(entry.releaseValue)
	}
	if active != nil {
		<-registry.startRelease(active)
	}
}

func (registry *OutboxRegistry) cachedSnapshotCount() int {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	return len(registry.snapshots)
}
