package codex

import (
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"encoding/json"
	"hash"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

func restorePagedCursor(candidate base.Candidate, cursor base.Cursor, index fileIndex) (scanState, hash.Hash, bool) {
	if cursor.Offset <= 0 || cursor.Offset > index.CompleteBytes || cursor.Cursor == "" || cursor.TailHash == "" {
		return scanState{}, nil, false
	}
	var state scanState
	if json.Unmarshal([]byte(cursor.Cursor), &state) != nil || state.Version != cursorVersion ||
		state.NativeID != index.Header.SessionID || state.FileID != candidate.FileID ||
		state.RawRootID == "" || state.RawGeneration == 0 || len(state.RawHashState) == 0 {
		return scanState{}, nil, false
	}
	if candidate.Size == cursor.Offset && state.ChangeToken != candidate.ChangeToken {
		return scanState{}, nil, false
	}
	tail, err := tailHash(candidate.Path, cursor.Offset)
	if err != nil || tail != cursor.TailHash {
		return scanState{}, nil, false
	}
	head, err := headHash(candidate.Path, cursor.Offset)
	if err != nil || state.HeadGuard == "" || head != state.HeadGuard {
		return scanState{}, nil, false
	}
	digest := sha256.New()
	unmarshaler, ok := digest.(encoding.BinaryUnmarshaler)
	if !ok || unmarshaler.UnmarshalBinary(state.RawHashState) != nil {
		return scanState{}, nil, false
	}
	return state, digest, true
}

func rawLineage(cursor base.Cursor) (uint64, string) {
	var state scanState
	if json.Unmarshal([]byte(cursor.Cursor), &state) != nil {
		return 1, ""
	}
	if state.RawGeneration == 0 {
		return 1, state.RawRootID
	}
	if state.RawRootID == "" {
		return state.RawGeneration, ""
	}
	return state.RawGeneration + 1, state.RawRootID
}

func finalizePagedCheckpoint(candidate base.Candidate, state scanState, digest hash.Hash, offset int64) (usage.CollectorCheckpoint, error) {
	marshaler := digest.(encoding.BinaryMarshaler)
	hashState, err := marshaler.MarshalBinary()
	if err != nil {
		return usage.CollectorCheckpoint{}, err
	}
	state.Version, state.FileID, state.ChangeToken = cursorVersion, candidate.FileID, candidate.ChangeToken
	state.RawHashState = hashState
	state.RawRootID = "sha256:" + hex.EncodeToString(digest.Sum(nil))
	state.HeadGuard, err = headHash(candidate.Path, offset)
	if err != nil {
		return usage.CollectorCheckpoint{}, err
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return usage.CollectorCheckpoint{}, err
	}
	tail, err := tailHash(candidate.Path, offset)
	if err != nil {
		return usage.CollectorCheckpoint{}, err
	}
	return usage.CollectorCheckpoint{CollectorID: usage.SourceCodex, Scope: candidate.Scope,
		Cursor: string(encoded), Path: candidate.Path, Offset: offset, TailHash: tail}, nil
}
