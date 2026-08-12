package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"cursor/internal/usage"
	usagecollector "cursor/internal/usage/collector"
)

const persistedInspectionVersion = 1

type persistedInspection struct {
	Version    int               `json:"v"`
	Snapshot   string            `json:"s"`
	FileStamp  string            `json:"t,omitempty"`
	Head       string            `json:"h"`
	Tail       string            `json:"l"`
	Partial    bool              `json:"p,omitempty"`
	WinnerRefs []persistedRef    `json:"r,omitempty"`
	Winners    []persistedWinner `json:"w,omitempty"`
}

type persistedRef struct {
	End  int64  `json:"e"`
	UUID string `json:"u"`
}

type persistedWinner struct {
	UUID  string `json:"u"`
	Line  int64  `json:"l"`
	Score int64  `json:"s"`
}

type inspectionVerificationInput struct {
	candidate  usagecollector.Candidate
	source     sourceFile
	inspection fileInspection
}

func (collector *Collector) loadInspection(ctx context.Context, candidate usagecollector.Candidate, source sourceFile) (fileInspection, error) {
	if cached, found := collector.cachedInspection(candidate.Path); found && inspectionMatches(cached, candidate, source) {
		input := inspectionVerificationInput{candidate: candidate, source: source, inspection: cached}
		if verifyInspection(ctx, input) == nil {
			return cached, nil
		}
	}
	persisted, found, err := collector.loadPersistentInspection(ctx, candidate)
	if err != nil {
		return fileInspection{}, err
	}
	input := inspectionVerificationInput{candidate: candidate, source: source, inspection: persisted}
	if found && inspectionMatches(persisted, candidate, source) && verifyInspection(ctx, input) == nil {
		return persisted, nil
	}
	inspection, err := collector.inspectCandidate(ctx, candidate, source)
	if err != nil {
		return fileInspection{}, err
	}
	if err := collector.persistInspection(ctx, candidate, inspection); err != nil {
		return fileInspection{}, err
	}
	return inspection, nil
}

func (collector *Collector) cachedInspection(path string) (fileInspection, bool) {
	collector.mu.RLock()
	defer collector.mu.RUnlock()
	inspection, found := collector.cache[path]
	return inspection, found
}

func inspectionMatches(inspection fileInspection, candidate usagecollector.Candidate, source sourceFile) bool {
	fingerprint := inspection.fingerprint
	if fingerprint.Path != candidate.Path || fingerprint.Size != candidate.Size ||
		!fingerprint.ModifiedAt.Equal(candidate.ModifiedAt) || fingerprint.ParserVersion != parserVersion {
		return false
	}
	if inspection.fileID != candidate.FileID || inspection.snapshotID == "" ||
		fingerprint.HeadSHA256 == "" || fingerprint.TailSHA256 == "" {
		return false
	}
	return inspection.fileStamp == source.fileStamp
}

func verifyInspection(ctx context.Context, input inspectionVerificationInput) error {
	file, err := openVerified(input.candidate.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	expected := prefixExpectation{
		path: input.candidate.Path,
		opened: openedExpectation{
			identity: input.candidate.FileID, size: input.candidate.Size,
			modifiedAt: input.candidate.ModifiedAt, fileStamp: input.source.fileStamp,
		},
		digest: input.inspection.snapshotID,
	}
	return verifyOpenedPrefix(ctx, file, expected)
}

func (collector *Collector) loadPersistentInspection(ctx context.Context, candidate usagecollector.Candidate) (fileInspection, bool, error) {
	repository := collector.options.DiscoveryIndex
	if repository == nil {
		return fileInspection{}, false, nil
	}
	entry, found, err := repository.Load(ctx, discoveryMetadata(candidate))
	if err != nil || !found {
		return fileInspection{}, false, err
	}
	inspection, err := decodeInspection(candidate, entry.Payload)
	if err == nil {
		return inspection, true, nil
	}
	_ = repository.Invalidate(ctx, []usagecollector.DiscoveryIndexKey{entry.Metadata.Key()})
	return fileInspection{}, false, nil
}

func (collector *Collector) persistInspection(ctx context.Context, candidate usagecollector.Candidate, inspection fileInspection) error {
	repository := collector.options.DiscoveryIndex
	if repository == nil {
		return nil
	}
	payload, err := encodeInspection(inspection)
	if err != nil {
		return err
	}
	if len(payload) > usagecollector.MaxDiscoveryIndexPayloadBytes {
		return nil
	}
	entry := usagecollector.DiscoveryIndexEntry{Metadata: discoveryMetadata(candidate), Payload: payload}
	if err := repository.Upsert(ctx, []usagecollector.DiscoveryIndexEntry{entry}); err != nil {
		return fmt.Errorf("persist Claude discovery index: %w", err)
	}
	return nil
}

func discoveryMetadata(candidate usagecollector.Candidate) usagecollector.DiscoveryIndexMetadata {
	return usagecollector.DiscoveryIndexMetadata{
		SourceID: usage.SourceClaude, IndexVersion: discoveryIndexVersion, ParserVersion: parserVersion,
		Path: candidate.Path, FileID: candidate.FileID, Size: candidate.Size,
		ModifiedAt: candidate.ModifiedAt, ChangeToken: candidate.ChangeToken,
	}
}

func encodeInspection(inspection fileInspection) ([]byte, error) {
	persisted := persistedInspection{
		Version: persistedInspectionVersion, Snapshot: inspection.snapshotID,
		FileStamp: inspection.fileStamp, Head: inspection.fingerprint.HeadSHA256,
		Tail: inspection.fingerprint.TailSHA256, Partial: inspection.partial,
		WinnerRefs: encodeWinnerRefs(inspection.winnerRefs), Winners: encodeWinners(inspection.winners),
	}
	return json.Marshal(persisted)
}

func encodeWinnerRefs(refs []winnerReference) []persistedRef {
	result := make([]persistedRef, 0, len(refs))
	for _, ref := range refs {
		result = append(result, persistedRef{End: ref.end, UUID: ref.uuid})
	}
	return result
}

func encodeWinners(winners map[string]usageWinner) []persistedWinner {
	keys := make([]string, 0, len(winners))
	for uuid := range winners {
		keys = append(keys, uuid)
	}
	sort.Strings(keys)
	result := make([]persistedWinner, 0, len(keys))
	for _, uuid := range keys {
		winner := winners[uuid]
		result = append(result, persistedWinner{UUID: uuid, Line: winner.line, Score: winner.score})
	}
	return result
}

func decodeInspection(candidate usagecollector.Candidate, payload []byte) (fileInspection, error) {
	var persisted persistedInspection
	if json.Unmarshal(payload, &persisted) != nil || persisted.Version != persistedInspectionVersion {
		return fileInspection{}, errors.New("invalid Claude discovery payload")
	}
	if persisted.Snapshot == "" || persisted.Head == "" || persisted.Tail == "" {
		return fileInspection{}, errors.New("incomplete Claude discovery payload")
	}
	refs, err := decodeWinnerRefs(persisted.WinnerRefs)
	if err != nil {
		return fileInspection{}, err
	}
	winners, err := decodeWinners(candidate.Path, persisted.Winners)
	if err != nil {
		return fileInspection{}, err
	}
	fingerprint := usagecollector.FileFingerprint{
		Path: candidate.Path, Size: candidate.Size, ModifiedAt: candidate.ModifiedAt,
		HeadSHA256: persisted.Head, TailSHA256: persisted.Tail, ParserVersion: parserVersion,
	}
	return fileInspection{
		fingerprint: fingerprint, snapshotID: persisted.Snapshot, fileID: candidate.FileID,
		fileStamp: persisted.FileStamp, partial: persisted.Partial, winners: winners, winnerRefs: refs,
	}, nil
}

func decodeWinnerRefs(items []persistedRef) ([]winnerReference, error) {
	result := make([]winnerReference, 0, len(items))
	var previous int64
	for index, item := range items {
		if strings.TrimSpace(item.UUID) == "" || item.End < 0 || (index > 0 && item.End < previous) {
			return nil, errors.New("invalid Claude discovery winner reference")
		}
		result = append(result, winnerReference{end: item.End, uuid: item.UUID})
		previous = item.End
	}
	return result, nil
}

func decodeWinners(path string, items []persistedWinner) (map[string]usageWinner, error) {
	result := make(map[string]usageWinner, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.UUID) == "" || item.Line <= 0 || item.Score <= 0 {
			return nil, errors.New("invalid Claude discovery winner")
		}
		if _, found := result[item.UUID]; found {
			return nil, errors.New("duplicate Claude discovery winner")
		}
		result[item.UUID] = usageWinner{path: path, line: item.Line, score: item.Score}
	}
	return result, nil
}
