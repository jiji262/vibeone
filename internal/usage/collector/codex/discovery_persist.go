package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	base "cursor/internal/usage/collector"
)

type persistedIndex struct {
	Index fileIndex `json:"index"`
}

func (collector *Collector) loadIndex(ctx context.Context, candidate base.Candidate) (fileIndex, error) {
	signature := metadataSignature(candidate)
	collector.mu.RLock()
	cached, found := collector.indexes[candidate.Path]
	collector.mu.RUnlock()
	if found && cached.signature == signature {
		return cached.index, nil
	}
	if index, found, err := collector.loadPersistentIndex(ctx, candidate); err != nil {
		return fileIndex{}, err
	} else if found {
		collector.cacheIndex(candidate.Path, signature, index)
		return index, nil
	}
	index, err := inspectCandidatePrefix(ctx, candidate)
	if err != nil {
		return fileIndex{}, err
	}
	if err := collector.persistIndex(ctx, candidate, index); err != nil {
		return fileIndex{}, err
	}
	collector.cacheIndex(candidate.Path, signature, index)
	return index, nil
}

func (collector *Collector) loadPersistentIndex(ctx context.Context, candidate base.Candidate) (fileIndex, bool, error) {
	if collector.repository == nil {
		return fileIndex{}, false, nil
	}
	entry, found, err := collector.repository.Load(ctx, discoveryMetadata(candidate))
	if err != nil || !found {
		return fileIndex{}, false, err
	}
	var payload persistedIndex
	if json.Unmarshal(entry.Payload, &payload) != nil || payload.Index.Path != candidate.Path {
		_ = collector.repository.Invalidate(ctx, []base.DiscoveryIndexKey{entry.Metadata.Key()})
		return fileIndex{}, false, nil
	}
	return payload.Index, true, nil
}

func (collector *Collector) persistIndex(ctx context.Context, candidate base.Candidate, index fileIndex) error {
	if collector.repository == nil {
		return nil
	}
	compact := index
	compact.TokenTimes, compact.TokenFingerprints = nil, nil
	compact.PendingTokenTimes, compact.TaskBoundaries = nil, nil
	payload, err := json.Marshal(persistedIndex{Index: compact})
	if err != nil {
		return err
	}
	entry := base.DiscoveryIndexEntry{Metadata: discoveryMetadata(candidate), Payload: payload}
	if err := collector.repository.Upsert(ctx, []base.DiscoveryIndexEntry{entry}); err != nil {
		return fmt.Errorf("persist Codex discovery index: %w", err)
	}
	return nil
}

func inspectCandidatePrefix(ctx context.Context, candidate base.Candidate) (fileIndex, error) {
	before, ok, err := metadataCandidate(ctx, candidate.Path)
	if err != nil || !ok {
		return fileIndex{}, errors.Join(err, errors.New("Codex rollout metadata unavailable before inspection"))
	}
	if !candidatePrefixStillValid(before, candidate) {
		return fileIndex{}, errors.New("Codex rollout changed before inspection")
	}
	index, err := indexSessionFile(candidate.Path, candidate.Size)
	if err != nil {
		return fileIndex{}, err
	}
	if err := ctx.Err(); err != nil {
		return fileIndex{}, err
	}
	index.SnapshotSHA256, err = hashSnapshot(candidate.Path, candidate.Size)
	if err != nil {
		return fileIndex{}, err
	}
	index.HeadSHA256, err = headHash(candidate.Path, candidate.Size)
	if err != nil {
		return fileIndex{}, err
	}
	index.TailSHA256, err = fingerprintTailHash(candidate.Path, candidate.Size)
	if err != nil {
		return fileIndex{}, err
	}
	after, ok, metadataErr := metadataCandidate(ctx, candidate.Path)
	if metadataErr != nil || !ok || !candidatePrefixStillValid(after, candidate) {
		return fileIndex{}, errors.Join(metadataErr, errors.New("Codex rollout changed during inspection"))
	}
	index.FileStamp, err = currentFileStamp(candidate.Path)
	return index, err
}

func (collector *Collector) cacheIndex(path, signature string, index fileIndex) {
	collector.mu.Lock()
	collector.indexes[path] = cachedIndex{signature: signature, index: index}
	collector.mu.Unlock()
}
