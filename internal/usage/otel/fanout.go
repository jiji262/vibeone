package otel

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"cursor/internal/usage/realtime"
)

const (
	// FanoutHopHeader 是环路标记头。gRPC 侧走小写 metadata key,所以一律 EqualFold 比。
	FanoutHopHeader             = "X-VibeOne-Fanout-Hop"
	FanoutDefaultTokenHeader    = "X-VibeOne-Usage-Token"
	fanoutPollInterval          = time.Second
	fanoutDefaultAttemptTimeout = 30 * time.Second
	fanoutMaxRetryDelay         = 5 * time.Minute
)

// defaultFanoutTokenHeaders 是默认剥离列表:少剥就等于把本机 token 转发给上游 exporter。
func defaultFanoutTokenHeaders(current string) []string {
	return []string{current}
}

// FanoutState is an observable transition in the at-least-once delivery loop.
type FanoutState string

const (
	FanoutAttempt       FanoutState = "attempt"
	FanoutDelivered     FanoutState = "delivered"
	FanoutRetry         FanoutState = "retry_scheduled"
	FanoutSuppressed    FanoutState = "cycle_suppressed"
	FanoutDuplicateRisk FanoutState = "duplicate_risk"
	FanoutWorkerError   FanoutState = "worker_error"
)

// FanoutHealthEvent never contains a request or response body.
type FanoutHealthEvent struct {
	FanoutID      string
	DestinationID string
	Signal        string
	State         FanoutState
	Attempt       uint32
	NextAttempt   time.Time
	DuplicateRisk bool
	Error         string
}

// FanoutHealthSink receives best-effort delivery diagnostics.
type FanoutHealthSink interface {
	RecordFanout(FanoutHealthEvent)
}

// FanoutSpool is the durable Task 1 WAL boundary consumed by Fanout.
type FanoutSpool interface {
	Replay(context.Context, func(context.Context, realtime.FanoutRecord) error) error
	Reschedule(context.Context, realtime.FanoutRecord) error
	Ack(string) error
}

// FanoutOptions supplies local loop identities and observable health.
type FanoutOptions struct {
	LocalEndpoints    []string
	LocalTokenHeaders []string
	Health            FanoutHealthSink
	Now               func() time.Time
	AttemptTimeout    time.Duration
}

// Fanout asynchronously drains a durable WAL with at-least-once semantics.
// A crash after upstream success and before Ack can resend the same record.
type Fanout struct {
	localEndpoints map[string]struct{}
	tokenHeaders   []string
	health         FanoutHealthSink
	now            func() time.Time
	attemptTimeout time.Duration
	drainMu        sync.Mutex
}

// NewFanout creates an immutable delivery worker.
func NewFanout(options FanoutOptions) *Fanout {
	worker := &Fanout{
		localEndpoints: make(map[string]struct{}),
		tokenHeaders:   append([]string(nil), options.LocalTokenHeaders...),
		health:         options.Health,
		now:            options.Now,
		attemptTimeout: options.AttemptTimeout,
	}
	if len(worker.tokenHeaders) == 0 {
		worker.tokenHeaders = defaultFanoutTokenHeaders(FanoutDefaultTokenHeader)
	}
	if worker.now == nil {
		worker.now = time.Now
	}
	if worker.attemptTimeout <= 0 {
		worker.attemptTimeout = fanoutDefaultAttemptTimeout
	}
	for _, endpoint := range options.LocalEndpoints {
		if canonical := canonicalFanoutEndpoint(endpoint); canonical != "" {
			worker.localEndpoints[canonical] = struct{}{}
		}
	}
	return worker
}

// Run drains immediately and then polls until the context is canceled.
func (worker *Fanout) Run(ctx context.Context, spool FanoutSpool) {
	ticker := time.NewTicker(fanoutPollInterval)
	defer ticker.Stop()
	for {
		if err := worker.Drain(ctx, spool); err != nil && ctx.Err() == nil {
			worker.emit(FanoutHealthEvent{State: FanoutWorkerError, Error: "fanout_worker_failed"})
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Drain processes every currently due durable record once.
func (worker *Fanout) Drain(ctx context.Context, spool FanoutSpool) error {
	worker.drainMu.Lock()
	defer worker.drainMu.Unlock()
	return spool.Replay(ctx, func(ctx context.Context, record realtime.FanoutRecord) error {
		if worker.shouldSuppress(record) {
			worker.emit(worker.event(record, FanoutSuppressed, ""))
			return spool.Ack(record.FanoutID)
		}
		if record.NextAttempt.After(worker.now()) {
			return nil
		}
		return worker.attempt(ctx, spool, record)
	})
}

func (worker *Fanout) attempt(ctx context.Context, spool FanoutSpool, record realtime.FanoutRecord) error {
	possibleDuplicate := record.Attempt > 0 && record.NextAttempt.IsZero()
	record.Attempt++
	record.NextAttempt = time.Time{}
	if err := spool.Reschedule(ctx, record); err != nil {
		return fmt.Errorf("persist fanout attempt %s: %w", record.FanoutID, err)
	}
	event := worker.event(record, FanoutAttempt, "")
	event.DuplicateRisk = possibleDuplicate
	worker.emit(event)
	deliveryCtx, cancel := context.WithTimeout(ctx, worker.attemptTimeout)
	defer cancel()
	if err := worker.deliver(deliveryCtx, record); err != nil {
		return worker.scheduleRetry(ctx, spool, record)
	}
	worker.emit(worker.event(record, FanoutDelivered, ""))
	if err := spool.Ack(record.FanoutID); err != nil {
		event := worker.event(record, FanoutDuplicateRisk, "ack_failed_after_upstream_success")
		event.DuplicateRisk = true
		worker.emit(event)
		return fmt.Errorf("ack successful fanout %s: %w", record.FanoutID, err)
	}
	return nil
}

func (worker *Fanout) scheduleRetry(ctx context.Context, spool FanoutSpool, record realtime.FanoutRecord) error {
	record.NextAttempt = worker.now().Add(fanoutRetryDelay(record.Attempt))
	if err := spool.Reschedule(ctx, record); err != nil {
		return fmt.Errorf("persist fanout retry %s: %w", record.FanoutID, err)
	}
	event := worker.event(record, FanoutRetry, "upstream_delivery_failed")
	event.NextAttempt = record.NextAttempt
	worker.emit(event)
	return nil
}

func (worker *Fanout) deliver(ctx context.Context, record realtime.FanoutRecord) error {
	switch strings.ToLower(strings.TrimSpace(record.Protocol)) {
	case "grpc", "otlp/grpc":
		return worker.deliverGRPC(ctx, record)
	case "http", "http/json", "http/protobuf", "otlp/http":
		return worker.deliverHTTP(ctx, record)
	default:
		return fmt.Errorf("unsupported fanout protocol %q", record.Protocol)
	}
}

func (worker *Fanout) shouldSuppress(record realtime.FanoutRecord) bool {
	_, local := worker.localEndpoints[canonicalFanoutEndpoint(record.Endpoint)]
	return local
}

func (worker *Fanout) event(record realtime.FanoutRecord, state FanoutState, message string) FanoutHealthEvent {
	return FanoutHealthEvent{
		FanoutID: record.FanoutID, DestinationID: record.DestinationID,
		Signal: record.Signal, State: state, Attempt: record.Attempt, Error: message,
	}
}

func (worker *Fanout) emit(event FanoutHealthEvent) {
	if worker.health != nil {
		worker.health.RecordFanout(event)
	}
}

func fanoutRetryDelay(attempt uint32) time.Duration {
	delay := time.Second
	for current := uint32(1); current < attempt && delay < fanoutMaxRetryDelay; current++ {
		delay *= 2
		if delay >= fanoutMaxRetryDelay {
			return fanoutMaxRetryDelay
		}
	}
	return delay
}

func hasFanoutHop(values []string) bool {
	for _, value := range values {
		value = strings.TrimSpace(value)
		hop, err := strconv.Atoi(value)
		if value != "" && (err != nil || hop >= 1) {
			return true
		}
	}
	return false
}

func canonicalFanoutEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		parsed, err = url.Parse("//" + raw)
	}
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if host == "localhost" || isLoopbackIP(host) {
		host = "loopback"
	}
	if parsed.Port() == "" {
		return host
	}
	return net.JoinHostPort(host, parsed.Port())
}

func isLoopbackIP(host string) bool {
	address := net.ParseIP(host)
	return address != nil && address.IsLoopback()
}
