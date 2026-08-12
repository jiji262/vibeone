package codex

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
)

type replayBoundary struct {
	RawTokenCount int
	RecordIndex   int
}

func computeReplayBoundary(meta fileIndex, sessionByID map[string]fileIndex) replayBoundary {
	parentID := meta.Header.ForkedFromID
	if parentID == "" && meta.Header.IsSubagent {
		parentID = meta.Header.ParentThreadID
	}
	parent, found := sessionByID[parentID]
	if !found || meta.Header.StartedAt.IsZero() {
		return directBoundary(meta, 0, 0)
	}
	limit := upperBound(parent.TokenTimes, meta.Header.StartedAt.UnixMilli())
	parentSnapshot := parent.TokenFingerprints[:limit]
	replayCount := longestReplayPrefix(meta.TokenFingerprints, parentSnapshot)
	partialCount := 0
	if meta.Header.IsSubagent {
		partialCount = longestPartialReplayPrefix(meta.TokenFingerprints, parentSnapshot)
	}
	return directBoundary(meta, replayCount, partialCount)
}

func directBoundary(meta fileIndex, replayCount, partialCount int) replayBoundary {
	if !meta.Header.IsSubagent {
		if meta.Header.ForkedFromID != "" {
			direct := meta.OwnTask
			if direct == nil {
				direct = meta.FirstTask
			}
			if direct != nil {
				return replayBoundary{RawTokenCount: maxInt(replayCount, direct.RawTokenSeen),
					RecordIndex: direct.RecordIndex}
			}
			return replayBoundary{RawTokenCount: replayCount}
		}
		return replayBoundary{}
	}
	direct := matchedTaskBoundary(meta, replayCount)
	if direct == nil {
		direct = meta.OwnTask
	}
	if direct == nil && meta.SessionMetaCount == 1 && meta.Header.ForkedFromID == "" {
		direct = meta.FirstTask
	}
	count := maxInt(replayCount, partialCount)
	if direct == nil {
		return replayBoundary{RawTokenCount: count}
	}
	return replayBoundary{RawTokenCount: maxInt(count, direct.RawTokenSeen), RecordIndex: direct.RecordIndex}
}

func matchedTaskBoundary(meta fileIndex, replayCount int) *taskBoundary {
	if replayCount <= 0 || meta.Header.StartedAt.IsZero() {
		return nil
	}
	minimum := meta.Header.StartedAt.UnixMilli() / 1000 * 1000
	var matched *taskBoundary
	for _, boundary := range meta.TaskBoundaries {
		if boundary.RawTokenSeen == replayCount && boundary.StartedAtMS >= minimum {
			copy := boundary
			matched = &copy
		}
	}
	return matched
}

func longestReplayPrefix(child, parent []string) int {
	if len(child) == 0 || len(parent) == 0 {
		return 0
	}
	prefix := prefixTable(child)
	matched := 0
	for index, fingerprint := range parent {
		matched = advanceMatch(child, prefix, matched, fingerprint)
		if matched == len(child) && index < len(parent)-1 {
			matched = prefix[matched-1]
		}
	}
	return matched
}

func longestPartialReplayPrefix(child, parent []string) int {
	if len(child) == 0 || len(parent) == 0 {
		return 0
	}
	prefix := prefixTable(child)
	matched, longest := 0, 0
	for _, fingerprint := range parent {
		matched = advanceMatch(child, prefix, matched, fingerprint)
		if matched > longest {
			longest = matched
		}
		if matched == len(child) {
			matched = prefix[matched-1]
		}
	}
	return longest
}

func prefixTable(pattern []string) []int {
	table := make([]int, len(pattern))
	for index, matched := 1, 0; index < len(pattern); index++ {
		for matched > 0 && pattern[index] != pattern[matched] {
			matched = table[matched-1]
		}
		if pattern[index] == pattern[matched] {
			matched++
		}
		table[index] = matched
	}
	return table
}

func advanceMatch(pattern []string, prefix []int, matched int, value string) int {
	for matched > 0 && (matched == len(pattern) || value != pattern[matched]) {
		matched = prefix[matched-1]
	}
	if matched < len(pattern) && value == pattern[matched] {
		matched++
	}
	return matched
}

func upperBound(sortedValues []int64, target int64) int {
	return sort.Search(len(sortedValues), func(index int) bool { return sortedValues[index] > target })
}

func maxInt(values ...int) int {
	result := 0
	for _, value := range values {
		if value > result {
			result = value
		}
	}
	return result
}

func fingerprintPayload(raw json.RawMessage) string {
	var compact bytes.Buffer
	if json.Compact(&compact, raw) != nil {
		compact.Write(raw)
	}
	sum := sha256.Sum256(compact.Bytes())
	return hex.EncodeToString(sum[:8])
}
