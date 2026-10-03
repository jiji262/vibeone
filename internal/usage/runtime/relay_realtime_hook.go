package runtime

import (
	"context"
	"errors"
	"time"

	"cursor/internal/usage/agent"
	"cursor/internal/usage/realtime"
)

// RelayCaptureStartFailureCode 报告 relay 捕获 worker 未能启动,桌面侧失败码可原样到达 UI。
const RelayCaptureStartFailureCode = "relay_capture_start_failed"

type RelaySequencer interface {
	RelayLease() (realtime.RelaySequenceLease, error)
}
type RelayDurableSpool interface {
	realtime.DurableSink
	Close() error
}
type RelayGapSink interface {
	RecordSequenceGap(context.Context, realtime.SequenceGap) error
}
type relayRestartGapSource interface{ RestartPotentialLoss() *realtime.SequenceGap }
type RelayRealtimeConfig struct {
	ProducerName   string
	QueueCapacity  int
	OpenSequencer  func(string) (RelaySequencer, error)
	OpenSpool      func() (RelayDurableSpool, error)
	WorkerHealth   *realtime.RelayWorkerHealth
	Health         *RuntimeHealth
	InitialBackoff time.Duration
	MaxBackoff     time.Duration
	GapSink        RelayGapSink
}
type RelayRealtimeComponents struct {
	Queue         *realtime.RelayQueue
	Lease         realtime.RelaySequenceLease
	Hook          agent.LifecycleHook
	Health        *realtime.RelayWorkerHealth
	RuntimeHealth *RuntimeHealth
}

func PrepareRelayRealtime(config RelayRealtimeConfig) (RelayRealtimeComponents, error) {
	applyRelayDefaults(&config)
	sequencer, err := config.OpenSequencer(config.ProducerName)
	if err != nil {
		return RelayRealtimeComponents{}, safeHookError("open relay producer", err)
	}
	lease, err := sequencer.RelayLease()
	if err != nil {
		return RelayRealtimeComponents{}, safeHookError("reserve relay sequence lease", err)
	}
	queue := realtime.NewRelayQueue(config.QueueCapacity)
	fallback, _ := NewCaptureGapSinkWithHealth(config.OpenSpool, config.Health)
	hook := &relayRealtimeHook{config: config, queue: queue, fallback: fallback}
	if source, ok := sequencer.(relayRestartGapSource); ok {
		if err := hook.recordSequenceGap(context.Background(), source.RestartPotentialLoss()); err != nil {
			return RelayRealtimeComponents{}, safeHookError("persist relay restart gap", err)
		}
	}
	return RelayRealtimeComponents{Queue: queue, Lease: lease, Hook: hook, Health: config.WorkerHealth,
		RuntimeHealth: config.Health}, nil
}
func applyRelayDefaults(config *RelayRealtimeConfig) {
	if config.ProducerName == "" {
		config.ProducerName = "vibeone-relay"
	}
	if config.OpenSequencer == nil {
		config.OpenSequencer = func(name string) (RelaySequencer, error) { return realtime.OpenProducerSequencer(name) }
	}
	if config.OpenSpool == nil {
		config.OpenSpool = func() (RelayDurableSpool, error) { return realtime.OpenCaptureSpool() }
	}
	if config.Health == nil {
		config.Health = NewRuntimeHealth()
	}
	if config.GapSink == nil {
		config.GapSink, _ = NewCaptureGapSinkWithHealth(config.OpenSpool, config.Health)
	}
	if config.WorkerHealth == nil {
		config.WorkerHealth = realtime.NewRelayWorkerHealth()
	}
}

type relayRealtimeHook struct {
	config   RelayRealtimeConfig
	queue    *realtime.RelayQueue
	fallback RelayGapSink
	worker   backgroundWorker
}

func (hook *relayRealtimeHook) Start(ctx context.Context) error {
	spool, err := hook.config.OpenSpool()
	if err != nil {
		hook.config.Health.RecordRelayCaptureStartFailure()
		return safeHookError("open relay capture spool", err)
	}
	options := realtime.RelayWorkerOptions{Queue: hook.queue, Sink: spool, Health: hook.config.WorkerHealth,
		InitialBackoff: hook.config.InitialBackoff, MaxBackoff: hook.config.MaxBackoff}
	if err := hook.worker.start(ctx, func(runCtx context.Context) error {
		err := realtime.RunRelayWorkerWithOptions(runCtx, options)
		if runCtx.Err() != nil {
			hook.queue.RecordPendingGaps("relay_worker_canceled")
		}
		if errors.Is(err, context.Canceled) {
			err = nil
		}
		gapErr := hook.recordQueueGaps(context.WithoutCancel(runCtx))
		return errors.Join(err, gapErr, spool.Close())
	}); err != nil {
		_ = spool.Close()
		hook.config.Health.RecordRelayCaptureStartFailure()
		return err
	}
	hook.config.Health.clearFailure(RelayCaptureStartFailureCode)
	return nil
}
func (hook *relayRealtimeHook) Shutdown(ctx context.Context) error {
	if ctx == nil {
		return errors.New("usage runtime shutdown context is required")
	}
	hook.queue.Close()
	if err := hook.worker.wait(ctx); err != nil {
		hook.worker.cancelRun()
		return err
	}
	return nil
}
func (hook *relayRealtimeHook) recordQueueGaps(ctx context.Context) error {
	var result error
	for _, gap := range hook.queue.IrrecoverableGaps() {
		result = errors.Join(result, hook.recordSequenceGap(ctx, &gap))
	}
	return result
}
func (hook *relayRealtimeHook) recordSequenceGap(ctx context.Context, gap *realtime.SequenceGap) error {
	if gap == nil || hook.config.GapSink == nil {
		return nil
	}
	if err := hook.config.GapSink.RecordSequenceGap(ctx, *gap); err == nil || hook.fallback == nil {
		return err
	}
	return hook.fallback.RecordSequenceGap(ctx, *gap)
}
