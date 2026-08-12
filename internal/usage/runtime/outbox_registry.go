package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"sync"
	"time"

	"cursor/internal/usage/otel"
	"cursor/internal/usage/realtime"
)

const (
	OutboxPlannerUnavailableCode  = "otel_outbox_planner_unavailable"
	OutboxSnapshotUnavailableCode = "otel_outbox_snapshot_unavailable"
	OutboxRegistryClosedCode      = "otel_outbox_registry_closed"
	OutboxRetryableCode           = "otel_outbox_retryable"
	OutboxDiagnosticPersistCode   = "otel_outbox_diagnostic_persist_failed"
)

var (
	ErrOutboxPlannerUnavailable  = errors.New("OTel outbox planner unavailable")
	ErrOutboxPlannerActive       = errors.New("OTel outbox planner already active")
	ErrOutboxRetryable           = errors.New("OTel outbox ensure retryable")
	ErrOutboxRegistryClosed      = errors.Join(ErrOutboxRetryable, errors.New("OTel outbox registry closed"))
	ErrOutboxSnapshotUnavailable = errors.Join(ErrOutboxRetryable,
		errors.New("OTel capture-time exporter snapshot unavailable"))
	ErrOutboxDiagnosticPersist = errors.New("OTel outbox diagnostic persist failed")
)

// EnvelopeOutboxPlanner is the frozen capture-to-outbox recovery boundary.
type EnvelopeOutboxPlanner interface {
	EnsureEnvelope(context.Context, realtime.CaptureEnvelope) (realtime.FanoutRecord, error)
}

type SnapshotPlanner interface {
	EnvelopeOutboxPlanner
	SnapshotID() string
}

type SnapshotRelease func()

type SnapshotResolver interface {
	Resolve(context.Context, string) (SnapshotPlanner, SnapshotRelease, error)
}

// OutboxRegistryConfig supplies the durable terminal diagnostic and safe health sinks.
type OutboxRegistryConfig struct {
	Diagnostics otel.FanoutDiagnosticSink
	Resolver    SnapshotResolver
	Health      *RuntimeHealth
}

// OutboxRegistry exposes at most one active OTel planner to capture replay.
type OutboxRegistry struct {
	mu          sync.Mutex
	active      *outboxRegistration
	resolver    SnapshotResolver
	snapshots   map[string]*snapshotCacheEntry
	resolving   map[string]*snapshotResolution
	diagnostics otel.FanoutDiagnosticSink
	health      *RuntimeHealth
	useDrained  chan struct{}
	useCount    int
	stamp       uint64
	closing     bool
	closeOnce   sync.Once
}

var _ CaptureAckGate = (*OutboxRegistry)(nil)

type outboxRegistration struct {
	planner     SnapshotPlanner
	release     SnapshotRelease
	inflight    int
	closing     bool
	drained     chan struct{}
	releaseOnce sync.Once
}

// OutboxRegistration owns one planner generation and drains it before teardown.
type OutboxRegistration struct {
	registry     *OutboxRegistry
	registration *outboxRegistration
}

func NewOutboxRegistry(config OutboxRegistryConfig) *OutboxRegistry {
	if config.Health == nil {
		config.Health = NewRuntimeHealth()
	}
	return &OutboxRegistry{diagnostics: config.Diagnostics, resolver: config.Resolver,
		health: config.Health, snapshots: make(map[string]*snapshotCacheEntry),
		resolving: make(map[string]*snapshotResolution), useDrained: make(chan struct{})}
}

// Register installs one planner. Close must drain it before another can register.
func (registry *OutboxRegistry) Register(
	planner SnapshotPlanner,
	releases ...SnapshotRelease,
) (*OutboxRegistration, error) {
	if planner == nil || planner.SnapshotID() == "" {
		return nil, ErrOutboxPlannerUnavailable
	}
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if registry.closing {
		return nil, ErrOutboxRegistryClosed
	}
	if registry.active != nil {
		return nil, ErrOutboxPlannerActive
	}
	var release SnapshotRelease
	if len(releases) != 0 {
		release = releases[0]
	}
	active := &outboxRegistration{planner: planner, release: release, drained: make(chan struct{})}
	registry.active = active
	return &OutboxRegistration{registry: registry, registration: active}, nil
}

// Close removes this planner after every in-flight EnsureEnvelope call exits.
// A deadline leaves the closing registration intact so Close can be retried.
func (registration *OutboxRegistration) Close(ctx context.Context) error {
	if ctx == nil {
		return errors.New("outbox registry close context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if registration == nil || registration.registry == nil || registration.registration == nil {
		return nil
	}
	active := registration.registry.beginClose(registration.registration)
	select {
	case <-active.drained:
		registration.registry.finishClose(active)
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// EnsureBeforeAck returns ready only after the OTel outbox or terminal gap is durable.
func (registry *OutboxRegistry) EnsureBeforeAck(
	ctx context.Context,
	envelope realtime.CaptureEnvelope,
) (bool, error) {
	if envelope.Source != "otel" {
		return true, nil
	}
	planner, release, err := registry.plannerFor(ctx, envelope)
	if err != nil {
		registry.recordPlannerFailure(err)
		return false, err
	}
	defer release()
	_, err = planner.EnsureEnvelope(ctx, envelope)
	switch otel.ClassifyFanoutEnsureError(err) {
	case otel.FanoutEnsureSucceeded:
		registry.clearFailures()
		return true, nil
	case otel.FanoutEnsureTerminal:
		return registry.persistTerminal(ctx, envelope, err)
	default:
		if errors.Is(err, otel.ErrFanoutSnapshotUnavailable) {
			registry.recordFailure(OutboxSnapshotUnavailableCode)
			return false, ErrOutboxSnapshotUnavailable
		}
		registry.recordFailure(OutboxRetryableCode)
		return false, ErrOutboxRetryable
	}
}

func (registry *OutboxRegistry) acquire(snapshotID string) *outboxRegistration {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registration := registry.active
	if registration == nil || registration.closing {
		return nil
	}
	if snapshotID != "" && registration.planner.SnapshotID() != snapshotID {
		return nil
	}
	registration.inflight++
	return registration
}

func (registry *OutboxRegistry) release(registration *outboxRegistration) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registration.inflight--
	if registration.closing && registration.inflight == 0 {
		close(registration.drained)
	}
}

func (registry *OutboxRegistry) beginClose(target *outboxRegistration) *outboxRegistration {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	registration := target
	if !registration.closing {
		registration.closing = true
		if registration.inflight == 0 {
			close(registration.drained)
		}
	}
	return registration
}

func (registry *OutboxRegistry) finishClose(registration *outboxRegistration) {
	registration.releaseOnce.Do(func() {
		if registration.release != nil {
			registration.release()
		}
	})
	registry.mu.Lock()
	if registry.active == registration {
		registry.active = nil
	}
	registry.mu.Unlock()
}

func (registry *OutboxRegistry) persistTerminal(
	ctx context.Context,
	envelope realtime.CaptureEnvelope,
	cause error,
) (bool, error) {
	if registry.diagnostics == nil {
		registry.recordFailure(OutboxDiagnosticPersistCode)
		return false, ErrOutboxDiagnosticPersist
	}
	event := terminalOutboxDiagnostic(envelope, cause)
	if err := registry.diagnostics.RecordFanoutDiagnostic(ctx, event); err != nil {
		registry.recordFailure(OutboxDiagnosticPersistCode)
		return false, ErrOutboxDiagnosticPersist
	}
	registry.clearFailures()
	return true, nil
}

func terminalOutboxDiagnostic(envelope realtime.CaptureEnvelope, cause error) otel.FanoutDiagnostic {
	code := otel.FanoutEnqueueFailedAfterCapture
	if errors.Is(cause, otel.ErrFanoutSourceUnknown) {
		code = otel.FanoutSourceUnknownAfterCapture
	} else if errors.Is(cause, otel.ErrFanoutSourceAmbiguous) {
		code = otel.FanoutSourceAmbiguousAfterCapture
	}
	at := envelope.OccurredAt.UTC()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	return otel.FanoutDiagnostic{Code: code, FanoutID: safeCaptureDiagnosticID(envelope), OccurredAt: at}
}

func safeCaptureDiagnosticID(envelope realtime.CaptureEnvelope) string {
	identity := "capture-v1\x00" + envelope.ProducerID + "\x00" +
		strconv.FormatUint(envelope.Sequence, 10) + "\x00" + envelope.EnvelopeID
	digest := sha256.Sum256([]byte(identity))
	return "capture-v1-" + hex.EncodeToString(digest[:16])
}

func (registry *OutboxRegistry) recordFailure(code string) {
	registry.health.setFailure(code)
}

func (registry *OutboxRegistry) recordPlannerFailure(err error) {
	code := OutboxPlannerUnavailableCode
	if errors.Is(err, ErrOutboxSnapshotUnavailable) {
		code = OutboxSnapshotUnavailableCode
	} else if errors.Is(err, ErrOutboxRegistryClosed) {
		code = OutboxRegistryClosedCode
	}
	registry.recordFailure(code)
}

func (registry *OutboxRegistry) clearFailures() {
	for _, code := range []string{OutboxPlannerUnavailableCode, OutboxSnapshotUnavailableCode,
		OutboxRegistryClosedCode, OutboxRetryableCode, OutboxDiagnosticPersistCode} {
		registry.health.clearFailure(code)
	}
}
