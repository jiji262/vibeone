package realtime

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"sync"
	"syscall"
	"time"

	"cursor/internal/usage"
)

// IngestClient is intentionally independent of the agent transport and store.
type IngestClient interface {
	Ingest(context.Context, usage.IngestBatch) error
}

type irrecoverableCaptureError struct{ error }

func IrrecoverableCapture(err error) error {
	if err == nil {
		return nil
	}
	return irrecoverableCaptureError{err}
}

func (irrecoverableCaptureError) Irrecoverable() bool { return true }

func (capture irrecoverableCaptureError) Unwrap() error { return capture.error }

func isIrrecoverableCapture(err error) bool {
	var marked interface{ Irrecoverable() bool }
	known := errors.Is(err, ErrRecordTooLarge) || errors.Is(err, ErrSegmentTooLarge) ||
		errors.Is(err, ErrSchemaMismatch) || errors.Is(err, ErrChecksum) ||
		errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrInvalid) || errors.Is(err, os.ErrClosed) ||
		errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.ENOTDIR) ||
		errors.Is(err, syscall.EISDIR) || errors.Is(err, syscall.ELOOP)
	return known || (errors.As(err, &marked) && marked.Irrecoverable())
}

type RelayWorkerOptions struct {
	Queue          *RelayQueue
	Sink           DurableSink
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	Health         *RelayWorkerHealth
}

type RelayWorkerHealthSnapshot struct {
	RetryCount uint64
	LastError  string
	Gaps       []SequenceGap
}

type RelayWorkerHealth struct {
	mu        sync.Mutex
	retries   uint64
	lastError string
	gaps      []SequenceGap
}

func NewRelayWorkerHealth() *RelayWorkerHealth { return &RelayWorkerHealth{} }

func (health *RelayWorkerHealth) Snapshot() RelayWorkerHealthSnapshot {
	if health == nil {
		return RelayWorkerHealthSnapshot{}
	}
	health.mu.Lock()
	defer health.mu.Unlock()
	gaps := append([]SequenceGap(nil), health.gaps...)
	return RelayWorkerHealthSnapshot{RetryCount: health.retries, LastError: health.lastError, Gaps: gaps}
}

func (health *RelayWorkerHealth) recordRetry(err error) {
	if health == nil {
		return
	}
	health.mu.Lock()
	health.retries++
	health.lastError = err.Error()
	health.mu.Unlock()
}

func (health *RelayWorkerHealth) recordGap(gap SequenceGap, err error) {
	if health == nil {
		return
	}
	health.mu.Lock()
	health.lastError = err.Error()
	health.gaps = append(health.gaps, gap)
	health.mu.Unlock()
}

func (health *RelayWorkerHealth) recordWarning(err error) {
	if health == nil {
		return
	}
	health.mu.Lock()
	health.lastError = err.Error()
	health.mu.Unlock()
}

func RunRelayWorker(ctx context.Context, queue *RelayQueue, sink DurableSink) error {
	return RunRelayWorkerWithOptions(ctx, RelayWorkerOptions{Queue: queue, Sink: sink})
}

func RunRelayWorkerWithOptions(ctx context.Context, options RelayWorkerOptions) error {
	if options.Queue == nil || !options.Queue.Ready() || options.Sink == nil {
		return errors.New("relay worker requires queue and durable sink")
	}
	for {
		envelope, err := options.Queue.Receive(ctx)
		if errors.Is(err, ErrRelayQueueClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := persistWithRetry(ctx, envelope, options); err == nil {
			options.Queue.Complete(envelope)
			continue
		} else if ctx.Err() != nil {
			return ctx.Err()
		} else {
			gap := permanentWorkerGap(envelope)
			options.Queue.storeGap(gap)
			options.Health.recordGap(gap, err)
			options.Queue.Complete(envelope)
		}
	}
}

func persistWithRetry(ctx context.Context, envelope CaptureEnvelope, options RelayWorkerOptions) error {
	backoff, maximum := workerBackoff(options)
	for {
		err := options.Sink.SubmitDurable(ctx, envelope)
		if err == nil {
			recordWatermarkWarning(options)
			return nil
		}
		if isIrrecoverableCapture(err) {
			return err
		}
		options.Health.recordRetry(err)
		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
			backoff = min(backoff*2, maximum)
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

func recordWatermarkWarning(options RelayWorkerOptions) {
	reporter, ok := options.Sink.(interface{ WatermarkError() error })
	if !ok {
		return
	}
	if err := reporter.WatermarkError(); err != nil {
		options.Health.recordWarning(err)
	}
}

func workerBackoff(options RelayWorkerOptions) (time.Duration, time.Duration) {
	initial, maximum := options.InitialBackoff, options.MaxBackoff
	if initial <= 0 {
		initial = 10 * time.Millisecond
	}
	if maximum < initial {
		maximum = time.Second
	}
	return initial, maximum
}

func permanentWorkerGap(envelope CaptureEnvelope) SequenceGap {
	return SequenceGap{
		ProducerID: envelope.ProducerID, SourceID: envelope.Source,
		SequenceStart: envelope.Sequence, SequenceEnd: envelope.Sequence,
		From: envelope.OccurredAt.UTC(), To: envelope.OccurredAt.UTC(),
		Reason: "capture_irrecoverable", Exact: true,
	}
}
