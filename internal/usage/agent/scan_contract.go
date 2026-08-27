package agent

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"cursor/internal/usage"
)

const (
	defaultCompletedRetention = 256
	defaultResultTTL          = 24 * time.Hour
)

var (
	ErrScanQueueClosed   = errors.New("usage scan queue is closed")
	ErrScanResultExpired = errors.New("usage scan result expired")
	ErrUnknownScanToken  = errors.New("unknown usage scan token")
)

type ScanResultExpiredError struct{ QueueToken string }

func (err *ScanResultExpiredError) Error() string {
	return fmt.Sprintf("%s: %q", ErrScanResultExpired, err.QueueToken)
}

func (err *ScanResultExpiredError) Is(target error) bool { return target == ErrScanResultExpired }

type ScanState string

const (
	ScanStateRunning   ScanState = "running"
	ScanStateQueued    ScanState = "queued"
	ScanStateCompleted ScanState = "completed"
)

type ScanTrigger string

const (
	TriggerScheduled ScanTrigger = "scheduled"
	TriggerManual    ScanTrigger = "manual"
)

type HistoryPhase string

const (
	HistoryRecent   HistoryPhase = "recent"
	HistoryBackfill HistoryPhase = "backfill"
)

type ScanMetadata struct {
	Trigger      ScanTrigger  `json:"trigger"`
	History      HistoryPhase `json:"history,omitempty"`
	BackfillDays int          `json:"backfillDays,omitempty"`
}

// IncludesModifiedAt is the stable Scanner boundary for recent/backfill files.
func (metadata ScanMetadata) IncludesModifiedAt(modifiedAt, now time.Time) bool {
	cutoff := now.AddDate(0, 0, -metadata.BackfillDays)
	switch metadata.History {
	case HistoryRecent:
		return !modifiedAt.Before(cutoff)
	case HistoryBackfill:
		return modifiedAt.Before(cutoff)
	default:
		return true
	}
}

type ScanJob struct {
	Request  usage.ScanRequest `json:"request"`
	Metadata ScanMetadata      `json:"metadata"`
}

type Scanner interface {
	Scan(context.Context, ScanJob) ([]usage.CollectReport, error)
}

type ScanSubmission struct {
	State      ScanState `json:"state"`
	QueueToken string    `json:"queueToken"`
	RunToken   string    `json:"runToken,omitempty"`
	Failed     bool      `json:"failed,omitempty"`
	Job        ScanJob   `json:"job"`
}

type ScanResult struct {
	ScanSubmission
	Reports    []usage.CollectReport `json:"reports,omitempty"`
	StartedAt  time.Time             `json:"startedAt,omitempty"`
	FinishedAt time.Time             `json:"finishedAt,omitempty"`
	Error      string                `json:"error,omitempty"`
}

type ScanQueueConfig struct {
	Context            context.Context
	Scanner            Scanner
	Now                func() time.Time
	CompletedRetention int
	ResultTTL          time.Duration
}

func validateQueueConfig(config *ScanQueueConfig) error {
	if config.Context == nil || config.Scanner == nil {
		return errors.New("usage scan queue requires context and scanner")
	}
	if config.CompletedRetention < 0 || config.ResultTTL < 0 {
		return errors.New("usage scan result retention cannot be negative")
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.CompletedRetention == 0 {
		config.CompletedRetention = defaultCompletedRetention
	}
	if config.ResultTTL == 0 {
		config.ResultTTL = defaultResultTTL
	}
	return nil
}

func normalizeScanJob(job ScanJob) ScanJob {
	job = cloneScanJob(job)
	if len(job.Request.SourceIDs) == 0 {
		job.Request.SourceIDs = nil
		return job
	}
	sort.Strings(job.Request.SourceIDs)
	result := job.Request.SourceIDs[:0]
	for _, sourceID := range job.Request.SourceIDs {
		if len(result) == 0 || result[len(result)-1] != sourceID {
			result = append(result, sourceID)
		}
	}
	job.Request.SourceIDs = result
	return job
}

func validateScanJob(job ScanJob) error {
	if err := usage.ValidateScanRequest(job.Request); err != nil {
		return err
	}
	if job.Metadata.Trigger != TriggerScheduled && job.Metadata.Trigger != TriggerManual {
		return fmt.Errorf("invalid scan trigger %q", job.Metadata.Trigger)
	}
	if job.Metadata.BackfillDays < 0 {
		return errors.New("scan backfill days cannot be negative")
	}
	validHistory := job.Metadata.History == "" || job.Metadata.History == HistoryRecent || job.Metadata.History == HistoryBackfill
	if !validHistory {
		return fmt.Errorf("invalid scan history phase %q", job.Metadata.History)
	}
	if job.Metadata.Trigger == TriggerScheduled && (job.Request.Mode != usage.ScanModeScan || job.Metadata.History == "") {
		return errors.New("scheduled scan requires scan mode and history phase")
	}
	return nil
}

func scanJobCovers(existing, incoming ScanJob) bool {
	return compatibleScanJobs(existing, incoming) && historyCovers(existing.Metadata, incoming.Metadata) && sourcesCover(existing.Request.SourceIDs, incoming.Request.SourceIDs)
}

func compatibleScanJobs(left, right ScanJob) bool {
	return left.Request.Mode == right.Request.Mode && left.Metadata.History == right.Metadata.History
}

func historyCovers(existing, incoming ScanMetadata) bool {
	switch existing.History {
	case HistoryRecent:
		return existing.BackfillDays >= incoming.BackfillDays
	case HistoryBackfill:
		return existing.BackfillDays <= incoming.BackfillDays
	default:
		return true
	}
}

func sourcesCover(existing, incoming []string) bool {
	if len(existing) == 0 {
		return true
	}
	if len(incoming) == 0 {
		return false
	}
	available := make(map[string]struct{}, len(existing))
	for _, sourceID := range existing {
		available[sourceID] = struct{}{}
	}
	for _, sourceID := range incoming {
		if _, found := available[sourceID]; !found {
			return false
		}
	}
	return true
}

func mergeScanJobs(existing, incoming ScanJob) ScanJob {
	existing.Request.SourceIDs = unionSources(existing.Request.SourceIDs, incoming.Request.SourceIDs)
	if incoming.Metadata.Trigger == TriggerManual {
		existing.Metadata.Trigger = TriggerManual
	}
	switch existing.Metadata.History {
	case HistoryRecent:
		if incoming.Metadata.BackfillDays > existing.Metadata.BackfillDays {
			existing.Metadata.BackfillDays = incoming.Metadata.BackfillDays
		}
	case HistoryBackfill:
		if incoming.Metadata.BackfillDays < existing.Metadata.BackfillDays {
			existing.Metadata.BackfillDays = incoming.Metadata.BackfillDays
		}
	}
	return existing
}

func unionSources(left, right []string) []string {
	if len(left) == 0 || len(right) == 0 {
		return nil
	}
	combined := append(append([]string(nil), left...), right...)
	return normalizeScanJob(ScanJob{Request: usage.ScanRequest{SourceIDs: combined}}).Request.SourceIDs
}

func cloneScanJob(job ScanJob) ScanJob {
	job.Request.SourceIDs = append([]string(nil), job.Request.SourceIDs...)
	return job
}

func cloneSubmission(submission ScanSubmission) ScanSubmission {
	submission.Job = cloneScanJob(submission.Job)
	return submission
}

func cloneScanResult(result ScanResult) ScanResult {
	result.ScanSubmission = cloneSubmission(result.ScanSubmission)
	result.Reports = cloneReports(result.Reports)
	return result
}

func cloneReports(reports []usage.CollectReport) []usage.CollectReport {
	cloned := append([]usage.CollectReport(nil), reports...)
	for index := range cloned {
		cloned[index].Warnings = append([]string(nil), cloned[index].Warnings...)
	}
	return cloned
}
