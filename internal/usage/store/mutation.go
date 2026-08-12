package store

import (
	"context"
	"errors"
	"sync"

	"cursor/internal/usage"
)

type mutationLock struct{ token chan struct{} }

func newMutationLock() *mutationLock {
	lock := &mutationLock{token: make(chan struct{}, 1)}
	lock.token <- struct{}{}
	return lock
}

func (lock *mutationLock) Lock() { <-lock.token }

func (lock *mutationLock) LockContext(ctx context.Context) error {
	if ctx == nil {
		return errors.New("usage mutation context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-lock.token:
		if err := ctx.Err(); err != nil {
			lock.Unlock()
			return err
		}
		return nil
	}
}

func (lock *mutationLock) Unlock() {
	select {
	case lock.token <- struct{}{}:
	default:
		panic("unlock of unlocked usage mutation lock")
	}
}

var usageMutationMu = newMutationLock()

var pendingArtifacts = struct {
	sync.Mutex
	counts map[string]int
}{counts: make(map[string]int)}

func markPendingArtifact(id string) {
	if id == "" {
		return
	}
	pendingArtifacts.Lock()
	defer pendingArtifacts.Unlock()
	pendingArtifacts.counts[id]++
}

func isPendingArtifact(id string) bool {
	pendingArtifacts.Lock()
	defer pendingArtifacts.Unlock()
	return pendingArtifacts.counts[id] > 0
}

func clearPendingArtifacts(items []usage.Artifact) {
	pendingArtifacts.Lock()
	defer pendingArtifacts.Unlock()
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if _, exists := seen[item.ID]; exists {
			continue
		}
		seen[item.ID] = struct{}{}
		clearPendingArtifactLocked(item.ID)
	}
}

func clearPendingArtifactLeases(items []usage.Artifact) {
	pendingArtifacts.Lock()
	defer pendingArtifacts.Unlock()
	for _, item := range items {
		clearPendingArtifactLocked(item.ID)
	}
}

func clearPendingArtifactLocked(id string) {
	count := pendingArtifacts.counts[id]
	if count <= 1 {
		delete(pendingArtifacts.counts, id)
		return
	}
	pendingArtifacts.counts[id] = count - 1
}

func pendingArtifactsWithoutContent(items []usage.Artifact) []usage.Artifact {
	pending := make([]usage.Artifact, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if _, exists := seen[item.ID]; item.Content == nil && !exists {
			pending = append(pending, item)
			seen[item.ID] = struct{}{}
		}
	}
	return pending
}
