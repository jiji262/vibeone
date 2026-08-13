package runtime

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/agent"
	"cursor/internal/usage/realtime"
)

const defaultRuntimeRetryInterval = time.Second

type CaptureReplaySpool interface {
	Replay(context.Context, func(context.Context, realtime.CaptureEnvelope) error) error
	AckEnvelope(realtime.CaptureEnvelope) error
	Close() error
}

type pendingCaptureSpool interface{ PendingCount() (int64, error) }

// CaptureAckGate makes capture acknowledgement conditional on downstream durability.
type CaptureAckGate interface {
	EnsureBeforeAck(context.Context, realtime.CaptureEnvelope) (bool, error)
}

type captureAckGateCloser interface {
	Close(context.Context) error
}

type RuntimeHealth struct {
	mu                  sync.Mutex
	producerID          string
	sequenceStart       int64
	sequenceEnd         int64
	persistedSequence   int64
	captureBacklog      int64
	fanoutBacklog       int64
	receiverReady       bool
	fanoutDuplicateRisk bool
	overlayCursor       string
	rawCursor           string
	lastSuccessAt       time.Time
	lastError           string
}

func NewRuntimeHealth() *RuntimeHealth          { return &RuntimeHealth{} }
func (health *RuntimeHealth) RecordRawBodyGap() { health.setFailure("raw_body_gap") }
func (health *RuntimeHealth) SetOverlayCursor(cursor string) {
	health.update(func(state *RuntimeHealth) { state.overlayCursor = cursor })
}
func (health *RuntimeHealth) SetRawCursor(cursor string) {
	health.update(func(state *RuntimeHealth) { state.rawCursor = cursor })
}
func (health *RuntimeHealth) Project(base usage.AgentHealth) usage.AgentHealth {
	if health == nil {
		return base
	}
	health.mu.Lock()
	defer health.mu.Unlock()
	base.ProducerID = health.producerID
	base.SequenceStart, base.SequenceEnd = health.sequenceStart, health.sequenceEnd
	base.PersistedSequence = health.persistedSequence
	base.CaptureBacklog, base.FanoutBacklog = health.captureBacklog, health.fanoutBacklog
	base.ReceiverReady, base.FanoutDuplicateRisk = health.receiverReady, health.fanoutDuplicateRisk
	base.OverlayCursor, base.RawCursor = health.overlayCursor, health.rawCursor
	base.LastSuccessAt, base.LastError = health.lastSuccessAt, health.lastError
	if base.LastError != "" {
		base.Recoverable = true
		base.Action = "retry local usage runtime"
	}
	return base
}
func (health *RuntimeHealth) recordCapture(envelope realtime.CaptureEnvelope) {
	sequence, err := usage.CheckedSequence(envelope.Sequence)
	if err != nil {
		return
	}
	health.update(func(state *RuntimeHealth) {
		state.producerID = envelope.ProducerID
		if state.sequenceStart == 0 || sequence < state.sequenceStart {
			state.sequenceStart = sequence
		}
		state.sequenceEnd = max(state.sequenceEnd, sequence)
		state.persistedSequence = max(state.persistedSequence, sequence)
		state.lastSuccessAt = time.Now().UTC()
		if state.lastError == "capture_replay_failed" {
			state.lastError = ""
		}
	})
}

type RealtimeHookConfig struct {
	Ingest         realtime.IngestClient
	Evidence       realtime.EvidenceStore
	DiagnosticGaps realtime.DiagnosticGapRecorder
	OpenSpool      func() (CaptureReplaySpool, error)
	Outbox         CaptureAckGate
	Health         *RuntimeHealth
	RetryInterval  time.Duration
}
type RealtimeHook struct {
	config  RealtimeHookConfig
	adapter *realtime.Adapter
	worker  backgroundWorker
}

func NewRealtimeHook(config RealtimeHookConfig) (*RealtimeHook, error) {
	if config.Ingest == nil || config.Evidence == nil {
		return nil, errors.New("realtime hook requires ingest and evidence stores")
	}
	if config.OpenSpool == nil {
		config.OpenSpool = func() (CaptureReplaySpool, error) { return realtime.OpenCaptureSpool() }
	}
	if config.Health == nil {
		config.Health = NewRuntimeHealth()
	}
	if config.Outbox == nil {
		config.Outbox = NewOutboxRegistry(OutboxRegistryConfig{Health: config.Health})
	}
	if config.RetryInterval <= 0 {
		config.RetryInterval = defaultRuntimeRetryInterval
	}
	adapter := realtime.NewAdapterWithConfig(realtime.AdapterConfig{
		Ingest: config.Ingest, Evidence: config.Evidence, DiagnosticGaps: config.DiagnosticGaps,
	})
	return &RealtimeHook{config: config, adapter: adapter}, nil
}
func (hook *RealtimeHook) Start(ctx context.Context) error {
	if ctx == nil {
		return errors.New("realtime hook context is required")
	}
	spool, err := hook.config.OpenSpool()
	if err != nil {
		hook.config.Health.setFailure("capture_spool_open_failed")
		return safeHookError("open capture spool", err)
	}
	if err := hook.worker.start(ctx, func(runCtx context.Context) error { return hook.run(runCtx, spool) }); err != nil {
		_ = spool.Close()
		return err
	}
	return nil
}
func (hook *RealtimeHook) run(ctx context.Context, spool CaptureReplaySpool) (result error) {
	defer func() {
		hook.recordDrainHealth(spool, nil)
		if err := spool.Close(); err != nil {
			hook.config.Health.setFailure("capture_spool_close_failed")
			result = errors.Join(result, err)
		}
	}()
	for {
		err := hook.drain(ctx, spool)
		if ctx.Err() != nil {
			return nil
		}
		hook.recordDrainHealth(spool, err)
		if !waitInterval(ctx, hook.config.RetryInterval) {
			return nil
		}
	}
}
func (hook *RealtimeHook) drain(ctx context.Context, spool CaptureReplaySpool) error {
	return spool.Replay(ctx, func(replayCtx context.Context, envelope realtime.CaptureEnvelope) error {
		if err := hook.adapter.Ingest(replayCtx, envelope); err != nil {
			return err
		}
		ready, err := hook.config.Outbox.EnsureBeforeAck(replayCtx, envelope)
		if err != nil || !ready {
			hook.recordOutboxPending(err)
			return nil
		}
		if err := spool.AckEnvelope(envelope); err != nil && !errors.Is(err, realtime.ErrRecordNotFound) {
			return err
		}
		hook.config.Health.recordCapture(envelope)
		return nil
	})
}

func (hook *RealtimeHook) recordOutboxPending(err error) {
	code := OutboxRetryableCode
	if errors.Is(err, ErrOutboxRegistryClosed) {
		code = OutboxRegistryClosedCode
	} else if errors.Is(err, ErrOutboxSnapshotUnavailable) {
		code = OutboxSnapshotUnavailableCode
	} else if errors.Is(err, ErrOutboxPlannerUnavailable) {
		code = OutboxPlannerUnavailableCode
	} else if errors.Is(err, ErrOutboxDiagnosticPersist) {
		code = OutboxDiagnosticPersistCode
	}
	hook.config.Health.setFailure(code)
}

func (hook *RealtimeHook) recordDrainHealth(spool CaptureReplaySpool, drainErr error) {
	backlog := int64(0)
	if counter, ok := spool.(pendingCaptureSpool); ok {
		if count, err := counter.PendingCount(); err == nil {
			backlog = count
		} else if drainErr == nil {
			drainErr = err
		}
	} else if drainErr != nil {
		backlog = 1
	}
	hook.config.Health.setCaptureBacklog(backlog)
	if drainErr != nil {
		hook.config.Health.setFailure("capture_replay_failed")
		return
	}
	hook.config.Health.clearFailure("capture_replay_failed")
}
func (hook *RealtimeHook) Shutdown(ctx context.Context) error {
	workerErr := hook.worker.shutdown(ctx)
	if ctx == nil || ctx.Err() != nil {
		return workerErr
	}
	closer, ok := hook.config.Outbox.(captureAckGateCloser)
	if !ok {
		return workerErr
	}
	return errors.Join(workerErr, closer.Close(ctx))
}

// 保留 cause：此前直接丢弃,导致 "usage runtime persist relay restart gap failed"
// 这类故障在应用日志里没有任何可定位信息。
func safeHookError(label string, cause error) error {
	if cause == nil {
		return errors.New("usage runtime " + label + " failed")
	}
	return fmt.Errorf("usage runtime %s failed: %w", label, cause)
}

var _ agent.LifecycleHook = (*RealtimeHook)(nil)
var _ agent.LifecycleHook = (*relayRealtimeHook)(nil)
