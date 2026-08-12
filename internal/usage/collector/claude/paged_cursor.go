package claude

import (
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/json"
	"hash"
	"os"
	"path/filepath"

	base "cursor/internal/usage/collector"
)

type claudeCursorRestoreInput struct {
	ctx       context.Context
	file      *os.File
	candidate base.Candidate
	cursor    base.Cursor
	meta      fileMeta
}

func (collector *Collector) restoreClaudePagedCursor(input claudeCursorRestoreInput) (checkpointState, hash.Hash, bool) {
	state, valid := loadState(input.cursor.Cursor)
	if !valid || !claudeCursorMatchesCandidate(input, state) || !claudeCursorMatchesState(input, state) {
		return checkpointState{}, nil, false
	}
	if !claudeCursorBoundaryMatches(input, state) || !collector.claudeCursorWinnerMatches(input, state) {
		return checkpointState{}, nil, false
	}
	digest, valid := restoreClaudeCursorDigest(state)
	if !valid {
		return checkpointState{}, nil, false
	}
	return state, digest, true
}

func claudeCursorBoundaryMatches(input claudeCursorRestoreInput, state checkpointState) bool {
	if verifyStreamBoundary(input.file, input.cursor.Offset) != nil {
		return false
	}
	head, tail, err := headTailOpened(input.file, input.cursor.Offset)
	return err == nil && head == state.HeadGuard && tail == input.cursor.TailHash
}

func (collector *Collector) claudeCursorWinnerMatches(input claudeCursorRestoreInput,
	state checkpointState,
) bool {
	winner, err := collector.winnerDigest(input.ctx, input.candidate.Path, input.cursor.Offset)
	return err == nil && winner == state.WinnerDigest
}

func restoreClaudeCursorDigest(state checkpointState) (hash.Hash, bool) {
	digest := sha256.New()
	unmarshaler, ok := digest.(encoding.BinaryUnmarshaler)
	if !ok || unmarshaler.UnmarshalBinary(state.RawHashState) != nil {
		return nil, false
	}
	return digest, true
}

func claudeCursorMatchesCandidate(input claudeCursorRestoreInput, state checkpointState) bool {
	return input.cursor.Offset > 0 && input.cursor.Offset <= input.candidate.Size && input.cursor.TailHash != "" &&
		filepath.Clean(input.cursor.Path) == filepath.Clean(input.candidate.Path) &&
		state.FileID == input.candidate.FileID
}

func claudeCursorMatchesState(input claudeCursorRestoreInput, state checkpointState) bool {
	return state.RawRootID != "" && state.RawGeneration > 0 && len(state.RawHashState) > 0 &&
		input.ctx.Err() == nil
}

func claudeRawLineage(cursor base.Cursor) (uint64, string) {
	var state checkpointState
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

type claudeStateFinalizeInput struct {
	state     *checkpointState
	candidate base.Candidate
	digest    hash.Hash
	winner    string
}

func finalizeClaudePagedState(input claudeStateFinalizeInput) error {
	marshaler, ok := input.digest.(encoding.BinaryMarshaler)
	if !ok {
		return ErrRawAppendRequiresRebuild
	}
	hashState, err := marshaler.MarshalBinary()
	if err != nil {
		return err
	}
	input.state.SnapshotDigest = digestID(input.digest)
	input.state.WinnerDigest = input.winner
	input.state.RawRootID = input.state.SnapshotDigest
	input.state.RawHashState = hashState
	input.state.FileID = input.candidate.FileID
	input.state.HeadGuard = input.candidate.Fingerprint.HeadSHA256
	if input.state.RawGeneration == 0 {
		input.state.RawGeneration = 1
	}
	return nil
}
