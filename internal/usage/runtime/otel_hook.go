package runtime

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"cursor/internal/usage/otel"
)

const defaultOTelStartupTimeout = 2 * time.Second

type OTelReceiver interface {
	Serve(net.Listener) error
	Shutdown(context.Context) error
	ListenerCount() int
}
type OTelOverlay interface {
	ApplyOTel(context.Context) error
	RestoreOTel(context.Context) error
}
type RawBodyPoller interface{ Poll(context.Context) error }
type OTelHookConfig struct {
	Receiver       OTelReceiver
	Listen         func() (net.Listener, error)
	Overlay        OTelOverlay
	RawBody        RawBodyPoller
	Preflight      func() error
	Health         *RuntimeHealth
	PollInterval   time.Duration
	StartupTimeout time.Duration
}
type OTelHook struct {
	config                            OTelHookConfig
	mu                                sync.Mutex
	started, stopping, overlayApplied bool
	cancel                            context.CancelFunc
	listener                          net.Listener
	serveResult                       chan error
	rawWorker                         backgroundWorker
}

func NewOTelHook(config OTelHookConfig) (*OTelHook, error) {
	if config.Receiver == nil || config.Overlay == nil {
		return nil, errors.New("OTLP hook requires receiver and overlay")
	}
	if config.Listen == nil {
		config.Listen = func() (net.Listener, error) { return net.Listen("tcp", otel.DefaultAddress) }
	}
	if config.Health == nil {
		config.Health = NewRuntimeHealth()
	}
	if config.PollInterval <= 0 {
		config.PollInterval = defaultRuntimeRetryInterval
	}
	if config.StartupTimeout <= 0 {
		config.StartupTimeout = defaultOTelStartupTimeout
	}
	return &OTelHook{config: config}, nil
}
func (hook *OTelHook) Start(parent context.Context) error {
	if parent == nil {
		return errors.New("OTLP hook context is required")
	}
	hook.mu.Lock()
	if hook.started {
		hook.mu.Unlock()
		return errors.New("OTLP hook already started")
	}
	hook.started = true
	hook.mu.Unlock()
	if hook.config.Preflight != nil {
		if err := hook.config.Preflight(); err != nil {
			return hook.startFailed("preflight", err)
		}
	}
	listener, err := hook.config.Listen()
	if err != nil {
		return hook.startFailed("bind", err)
	}
	hook.listener = listener
	runCtx, cancel := context.WithCancel(parent)
	hook.cancel = cancel
	hook.serveResult = make(chan error, 1)
	go func() { hook.serveResult <- hook.config.Receiver.Serve(listener) }()
	startupCtx, stopStartup := context.WithTimeout(parent, hook.config.StartupTimeout)
	defer stopStartup()
	if err := hook.awaitReceiver(startupCtx); err != nil {
		return hook.cleanupFailedStart("start receiver", err)
	}
	if err := hook.config.Overlay.ApplyOTel(startupCtx); err != nil {
		return hook.cleanupFailedStart("apply overlay", err)
	}
	hook.mu.Lock()
	hook.overlayApplied = true
	hook.mu.Unlock()
	hook.config.Health.setReceiverReady(true)
	go hook.monitorReceiver()
	return hook.rawWorker.start(runCtx, func(ctx context.Context) error { hook.pollRawBody(ctx); return nil })
}
func (hook *OTelHook) awaitReceiver(ctx context.Context) error {
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for hook.config.Receiver.ListenerCount() != 1 {
		select {
		case err := <-hook.serveResult:
			return err
		case <-ticker.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case err := <-hook.serveResult:
		return err
	case <-ticker.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (hook *OTelHook) startFailed(stage string, cause error) error {
	hook.config.Health.setFailure("otel_" + stage + "_failed")
	return safeHookError("OTLP "+stage, cause)
}
func (hook *OTelHook) cleanupFailedStart(stage string, cause error) error {
	if hook.cancel != nil {
		hook.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), hook.config.StartupTimeout)
	defer cancel()
	_ = hook.config.Receiver.Shutdown(ctx)
	if hook.listener != nil {
		_ = hook.listener.Close()
	}
	return hook.startFailed(stage, cause)
}
func (hook *OTelHook) pollRawBody(ctx context.Context) {
	if hook.config.RawBody == nil {
		<-ctx.Done()
		return
	}
	for {
		if err := hook.config.RawBody.Poll(ctx); err != nil && ctx.Err() == nil {
			hook.config.Health.setFailure("raw_body_poll_failed")
		} else if err == nil {
			hook.config.Health.clearFailure("raw_body_poll_failed")
			hook.config.Health.recordSuccess()
		}
		if !waitInterval(ctx, hook.config.PollInterval) {
			return
		}
	}
}
func (hook *OTelHook) monitorReceiver() {
	<-hook.serveResult
	hook.mu.Lock()
	stopping := hook.stopping
	hook.mu.Unlock()
	if !stopping {
		hook.config.Health.setReceiverReady(false)
		hook.config.Health.setFailure("otel_receiver_stopped")
		if hook.cancel != nil {
			hook.cancel()
		}
		ctx, cancel := context.WithTimeout(context.Background(), hook.config.StartupTimeout)
		_ = hook.restoreOverlay(ctx)
		cancel()
	}
}
func (hook *OTelHook) Shutdown(ctx context.Context) error {
	if ctx == nil {
		return errors.New("OTLP shutdown context is required")
	}
	hook.mu.Lock()
	if !hook.started {
		hook.mu.Unlock()
		return nil
	}
	hook.stopping = true
	cancel, listener := hook.cancel, hook.listener
	hook.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	restoreErr := hook.restoreOverlay(ctx)
	shutdownErr := hook.config.Receiver.Shutdown(ctx)
	if listener != nil {
		_ = listener.Close()
	}
	waitErr := hook.rawWorker.shutdown(ctx)
	hook.config.Health.setReceiverReady(false)
	return errors.Join(restoreErr, shutdownErr, waitErr)
}
func (hook *OTelHook) restoreOverlay(ctx context.Context) error {
	hook.mu.Lock()
	if !hook.overlayApplied {
		hook.mu.Unlock()
		return nil
	}
	hook.overlayApplied = false
	hook.mu.Unlock()
	if err := hook.config.Overlay.RestoreOTel(ctx); err != nil {
		hook.mu.Lock()
		hook.overlayApplied = true
		hook.mu.Unlock()
		hook.config.Health.setFailure("otel_overlay_restore_failed")
		return safeHookError("restore OTLP overlay", err)
	}
	return nil
}

func (health *RuntimeHealth) setReceiverReady(value bool) {
	health.update(func(state *RuntimeHealth) { state.receiverReady = value })
}
func (health *RuntimeHealth) recordSuccess() {
	health.update(func(state *RuntimeHealth) { state.lastSuccessAt = time.Now().UTC() })
}
func (health *RuntimeHealth) RecordFanout(event otel.FanoutHealthEvent) {
	health.mu.Lock()
	defer health.mu.Unlock()
	if event.DuplicateRisk || event.State == otel.FanoutDuplicateRisk {
		health.fanoutDuplicateRisk = true
	}
	if event.State == otel.FanoutDelivered {
		health.lastSuccessAt = time.Now().UTC()
	}
	if event.State == otel.FanoutRetry || event.State == otel.FanoutWorkerError || event.State == otel.FanoutDuplicateRisk {
		health.lastError = "fanout_" + string(event.State)
	}
}
func (health *RuntimeHealth) setFanoutBacklog(value int64) {
	health.update(func(state *RuntimeHealth) { state.fanoutBacklog = value })
}
func (health *RuntimeHealth) setCaptureBacklog(value int64) {
	health.update(func(state *RuntimeHealth) { state.captureBacklog = value })
}
func (health *RuntimeHealth) setFailure(code string) {
	health.update(func(state *RuntimeHealth) { state.lastError = code })
}
func (health *RuntimeHealth) clearFailure(code string) {
	health.update(func(state *RuntimeHealth) {
		if state.lastError == code {
			state.lastError = ""
		}
	})
}

// RecordRelayCaptureStartFailure 记录 relay 捕获启动失败,供桌面侧投影到 UI。
func (health *RuntimeHealth) RecordRelayCaptureStartFailure() {
	if health != nil {
		health.setFailure(RelayCaptureStartFailureCode)
	}
}

// RecordCaptureQuarantine 记录隔离区现状(组数与字节数)。
func (health *RuntimeHealth) RecordCaptureQuarantine(groups, bytes int64) {
	if health != nil {
		health.setCaptureQuarantine(groups, bytes)
	}
}

func (health *RuntimeHealth) setCaptureQuarantine(groups, bytes int64) {
	health.update(func(state *RuntimeHealth) {
		state.captureQuarantinedGroups, state.captureQuarantinedBytes = groups, bytes
	})
}
func (health *RuntimeHealth) setCaptureSpoolUnavailable(at time.Time) {
	health.update(func(state *RuntimeHealth) {
		if at.IsZero() {
			state.captureUnavailableSince = 0
			return
		}
		state.captureUnavailableSince = at.UnixMilli()
	})
}
func (health *RuntimeHealth) clearCaptureSpoolUnavailable() {
	health.update(func(state *RuntimeHealth) { state.captureUnavailableSince = 0 })
}
func (health *RuntimeHealth) update(change func(*RuntimeHealth)) {
	health.mu.Lock()
	change(health)
	health.mu.Unlock()
}
