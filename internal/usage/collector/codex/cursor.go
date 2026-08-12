package codex

import (
	"encoding/json"

	"cursor/internal/usage"
	base "cursor/internal/usage/collector"
)

func restoreCursor(content []byte, cursor base.Cursor, index fileIndex) (scanState, bool) {
	if cursor.Offset <= 0 || cursor.Offset > index.CompleteBytes || cursor.Cursor == "" || cursor.TailHash == "" {
		return scanState{}, false
	}
	actualTail, err := tailHashContent(content, cursor.Offset)
	if err != nil {
		return scanState{}, false
	}
	actualHead, err := hashSnapshotContent(content, cursor.Offset)
	if err != nil {
		return scanState{}, false
	}
	return decodeCursorState(cursor, index, actualHead, actualTail)
}

func restoreUnchangedCursor(path string, cursor base.Cursor, index fileIndex) (scanState, bool) {
	if index.Partial || cursor.Offset <= 0 || cursor.Offset != index.CompleteBytes {
		return scanState{}, false
	}
	stamp, _ := currentFileStamp(path)
	tail, err := tailHash(path, cursor.Offset)
	if err != nil {
		return scanState{}, false
	}
	if stamp != "" && stamp == index.FileStamp {
		after, _ := currentFileStamp(path)
		if after == stamp {
			return decodeCursorState(cursor, index, index.SnapshotSHA256, tail)
		}
	}
	head, err := hashSnapshot(path, cursor.Offset)
	if err != nil {
		return scanState{}, false
	}
	return decodeCursorState(cursor, index, head, tail)
}

func decodeCursorState(cursor base.Cursor, index fileIndex, head, tail string) (scanState, bool) {
	var state scanState
	valid := tail == cursor.TailHash && json.Unmarshal([]byte(cursor.Cursor), &state) == nil &&
		state.Version == cursorVersion && state.NativeID == index.Header.SessionID && state.HeadSHA256 == head
	return state, valid
}

func unchangedBatch(candidate base.Candidate, cursor base.Cursor, state scanState, index fileIndex) (usage.IngestBatch, usage.CollectReport, error) {
	cursor.Path = candidate.Path
	return usage.IngestBatch{Status: usage.CollectStatusComplete, Checkpoint: &cursor},
		usage.CollectReport{Status: usage.CollectStatusComplete, Deduplicated: boolInt(state.ParsedRecords == index.ParsedRecords)}, nil
}

func makeCheckpoint(candidate base.Candidate, state scanState, offset int64, content []byte) (usage.CollectorCheckpoint, error) {
	head, err := hashSnapshotContent(content, offset)
	if err != nil {
		return usage.CollectorCheckpoint{}, err
	}
	state.HeadSHA256 = head
	encoded, err := json.Marshal(state)
	if err != nil {
		return usage.CollectorCheckpoint{}, err
	}
	hash, err := tailHashContent(content, offset)
	if err != nil {
		return usage.CollectorCheckpoint{}, err
	}
	return usage.CollectorCheckpoint{
		CollectorID: usage.SourceCodex, Scope: candidate.Scope, Cursor: string(encoded),
		Path: candidate.Path, Offset: offset, TailHash: hash,
	}, nil
}
