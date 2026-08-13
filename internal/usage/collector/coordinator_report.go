package collector

import (
	"time"

	"cursor/internal/usage"
)

func (coordinator *Coordinator) newReport(sourceID string, startedAt time.Time) usage.CollectReport {
	return usage.CollectReport{
		ID: stableRecordID("scan", sourceID, startedAt, ""), SourceID: sourceID,
		ProducerID: coordinator.producerID, Status: usage.CollectStatusSkipped, StartedAt: startedAt,
	}
}

func (coordinator *Coordinator) failedItem(err error) usage.CollectReport {
	return usage.CollectReport{Status: usage.CollectStatusFailed, Warnings: []string{err.Error()}}
}

func (coordinator *Coordinator) gap(sourceID string, candidate Candidate, reason string, err error) *usage.DataGap {
	gap := coordinator.makeGap(sourceID, candidate, reason, err)
	return &gap
}

func (coordinator *Coordinator) makeGap(sourceID string, candidate Candidate, defaultReason string, err error) usage.DataGap {
	now := coordinator.now().UTC()
	reason, from, to, sequenceStart, sequenceEnd, recoverable, action := classifyGap(candidate, defaultReason, err, now)
	return usage.DataGap{
		ID:       stableRecordID("gap", sourceID, now, candidateScope(candidate)),
		SourceID: sourceID, ProducerID: coordinator.producerID, Recoverable: recoverable,
		SequenceStart: sequenceStart, SequenceEnd: sequenceEnd,
		Action: action, From: from.UTC(), To: to.UTC(), Reason: reason, RecordedAt: now,
	}
}

func mergeReport(total *usage.CollectReport, item usage.CollectReport) {
	if statusRank(item.Status) > statusRank(total.Status) {
		total.Status = item.Status
	}
	if item.SequenceStart != 0 || item.SequenceEnd != 0 {
		sequenceUnset := total.SequenceStart == 0 && total.SequenceEnd == 0
		if sequenceUnset || item.SequenceStart < total.SequenceStart {
			total.SequenceStart = item.SequenceStart
		}
		if item.SequenceEnd > total.SequenceEnd {
			total.SequenceEnd = item.SequenceEnd
		}
	}
	// CompletedCandidates 不在这里累加:分页 emit 每页并入一次,累加会重复计数。
	// 它由 runOneCandidate 在每个候选真正扫完后 +1。
	total.Imported += item.Imported
	total.Deduplicated += item.Deduplicated
	total.Skipped += item.Skipped
	total.Recoverable = total.Recoverable || item.Recoverable
	if total.Action == "" {
		total.Action = item.Action
	}
	total.Warnings = append(total.Warnings, item.Warnings...)
}
