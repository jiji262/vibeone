package realtime

import (
	"runtime"
	"sort"
)

// IrrecoverableGaps returns a stable copy of all exact dropped ranges.
func (queue *RelayQueue) IrrecoverableGaps() []SequenceGap {
	if !queue.Ready() {
		return nil
	}
	ranges := make([]SequenceGap, 0)
	for node := queue.gaps.Swap(nil); node != nil; node = node.next.Load() {
		for !node.linked.Load() {
			runtime.Gosched()
		}
		ranges = append(ranges, node.gap)
	}
	queue.gapMu.Lock()
	defer queue.gapMu.Unlock()
	queue.gapBase = mergeGaps(append(queue.gapBase, ranges...))
	return append([]SequenceGap(nil), queue.gapBase...)
}

// RecordGap atomically merges one explicit health range.
func (queue *RelayQueue) RecordGap(gap SequenceGap) {
	if !queue.Ready() {
		return
	}
	unknownLease := gap.Reason == "producer_sequence_lease_exhausted" && gap.SequenceStart == 0 && gap.SequenceEnd == 0
	if gap.ProducerID == "" || (!unknownLease && (gap.SequenceStart == 0 || gap.SequenceEnd < gap.SequenceStart)) {
		return
	}
	queue.storeGap(gap)
}

func (queue *RelayQueue) recordGap(envelope CaptureEnvelope, reason string) {
	queue.recordGapWithExact(envelope, reason, true)
}

func (queue *RelayQueue) recordGapWithExact(envelope CaptureEnvelope, reason string, exact bool) {
	if !queue.Ready() || envelope.ProducerID == "" || envelope.Sequence == 0 {
		return
	}
	gap := SequenceGap{ProducerID: envelope.ProducerID, SourceID: envelope.Source,
		SequenceStart: envelope.Sequence, SequenceEnd: envelope.Sequence,
		From: envelope.OccurredAt.UTC(), To: envelope.OccurredAt.UTC(), Reason: reason, Exact: exact}
	queue.storeGap(gap)
}

func (queue *RelayQueue) releaseSlot() { queue.slots <- struct{}{} }

func validCaptureMetadata(envelope CaptureEnvelope) bool {
	return envelope.EnvelopeID != "" && envelope.ProducerID != "" && envelope.Sequence != 0 &&
		envelope.Source != "" && envelope.Kind != "" && !envelope.OccurredAt.IsZero()
}

func sameCaptureIdentity(metadata, envelope CaptureEnvelope) bool {
	return metadata.EnvelopeID == envelope.EnvelopeID && metadata.ProducerID == envelope.ProducerID &&
		metadata.Sequence == envelope.Sequence && metadata.Source == envelope.Source && metadata.Kind == envelope.Kind &&
		metadata.OccurredAt.Equal(envelope.OccurredAt)
}

func (queue *RelayQueue) storeGap(gap SequenceGap) {
	for range maxGapMergeAttempts {
		head := queue.gaps.Load()
		if head == nil || !head.linked.Load() || !adjacentGap(head.gap, gap) {
			break
		}
		node := &gapNode{gap: combineGap(head.gap, gap)}
		node.next.Store(head.next.Load())
		node.linked.Store(true)
		if queue.gaps.CompareAndSwap(head, node) {
			return
		}
	}
	node := &gapNode{gap: gap}
	node.next.Store(queue.gaps.Swap(node))
	node.linked.Store(true)
}

func mergeGaps(ranges []SequenceGap) []SequenceGap {
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].ProducerID != ranges[j].ProducerID {
			return ranges[i].ProducerID < ranges[j].ProducerID
		}
		if ranges[i].SourceID != ranges[j].SourceID {
			return ranges[i].SourceID < ranges[j].SourceID
		}
		if ranges[i].Reason != ranges[j].Reason {
			return ranges[i].Reason < ranges[j].Reason
		}
		if ranges[i].Recoverable != ranges[j].Recoverable {
			return !ranges[i].Recoverable
		}
		if ranges[i].Exact != ranges[j].Exact {
			return !ranges[i].Exact
		}
		return ranges[i].SequenceStart < ranges[j].SequenceStart
	})
	merged := make([]SequenceGap, 0, len(ranges))
	for _, current := range ranges {
		last := len(merged) - 1
		if last < 0 || !adjacentGap(merged[last], current) {
			merged = append(merged, current)
			continue
		}
		merged[last] = combineGap(merged[last], current)
	}
	return merged
}

func adjacentGap(left, right SequenceGap) bool {
	return left.ProducerID == right.ProducerID && left.SourceID == right.SourceID && left.Reason == right.Reason &&
		left.Recoverable == right.Recoverable && left.Exact == right.Exact &&
		(right.SequenceStart <= left.SequenceEnd || right.SequenceStart-left.SequenceEnd == 1)
}

func combineGap(left, right SequenceGap) SequenceGap {
	if right.SequenceStart < left.SequenceStart {
		left.SequenceStart = right.SequenceStart
	}
	if right.SequenceEnd > left.SequenceEnd {
		left.SequenceEnd = right.SequenceEnd
	}
	if left.From.IsZero() || (!right.From.IsZero() && right.From.Before(left.From)) {
		left.From = right.From
	}
	if right.To.After(left.To) {
		left.To = right.To
	}
	return left
}
