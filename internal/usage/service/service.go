package service

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	DefaultListLimit         = 50
	MaxListLimit             = 200
	DefaultArtifactReadLimit = int64(1 << 20)
	MaxArtifactReadLimit     = int64(4 << 20)
	DefaultMaxExportBytes    = int64(256 << 20)
	MaxExportBytes           = int64(1 << 30)
	defaultQueryTimeout      = 15 * time.Second
	defaultMutationTimeout   = 30 * time.Second
	defaultConcurrentQueries = 4
	maxConcurrentQueries     = 32
	settingsConflictRetries  = 3
	maxRollbackTimeout       = 2 * time.Second
)

var ErrOTelRollback = errors.New("usage otel rollback failed")

type Service struct {
	// onError 记录被 publicError 脱敏掉的真实原因,可为 nil。
	onError         ErrorObserver
	repository      Repository
	artifacts       ArtifactReader
	settings        SettingsStore
	scans           ScanController
	pricing         PricingUpdater
	agent           AgentControl
	otel            OTelControl
	community       CommunityPriceUpdater
	queryTimeout    time.Duration
	mutationTimeout time.Duration
	artifactLimit   int64
	maxExportBytes  int64
	querySlots      chan struct{}
	exportSlot      chan struct{}
	settingsLock    chan struct{}
	now             func() time.Time
}

// OnError receives the redacted operation name together with the real cause.
// publicError deliberately hides internals from the UI, but without this hook
// the cause was dropped entirely and every failure became undiagnosable.
type ErrorObserver func(operation string, cause error)

func New(config Config) (*Service, error) {
	if config.Repository == nil || config.ArtifactReader == nil || config.SettingsStore == nil ||
		config.ScanController == nil || config.PricingUpdater == nil || config.AgentControl == nil || config.OTelControl == nil {
		return nil, fmt.Errorf("usage service dependencies are required")
	}
	applyConfigDefaults(&config)
	service := &Service{
		repository: config.Repository, artifacts: config.ArtifactReader, settings: config.SettingsStore,
		scans: config.ScanController, pricing: config.PricingUpdater, agent: config.AgentControl,
		otel: config.OTelControl, community: config.CommunityPrices, queryTimeout: config.QueryTimeout, mutationTimeout: config.MutationTimeout,
		artifactLimit: config.ArtifactReadLimit, querySlots: make(chan struct{}, config.MaxConcurrentQueries),
		maxExportBytes: config.MaxExportBytes, exportSlot: make(chan struct{}, 1),
		settingsLock: make(chan struct{}, 1), now: config.Now, onError: config.OnError,
	}
	service.settingsLock <- struct{}{}
	return service, nil
}

func applyConfigDefaults(config *Config) {
	if config.QueryTimeout <= 0 {
		config.QueryTimeout = defaultQueryTimeout
	}
	if config.MutationTimeout <= 0 {
		config.MutationTimeout = defaultMutationTimeout
	}
	if config.MaxConcurrentQueries <= 0 {
		config.MaxConcurrentQueries = defaultConcurrentQueries
	}
	if config.MaxConcurrentQueries > maxConcurrentQueries {
		config.MaxConcurrentQueries = maxConcurrentQueries
	}
	if config.ArtifactReadLimit <= 0 {
		config.ArtifactReadLimit = DefaultArtifactReadLimit
	}
	if config.ArtifactReadLimit > MaxArtifactReadLimit {
		config.ArtifactReadLimit = MaxArtifactReadLimit
	}
	if config.MaxExportBytes <= 0 {
		config.MaxExportBytes = DefaultMaxExportBytes
	}
	if config.MaxExportBytes > MaxExportBytes {
		config.MaxExportBytes = MaxExportBytes
	}
	if config.Now == nil {
		config.Now = time.Now
	}
}

func withQuery[T any](service *Service, parent context.Context, operation string, work func(context.Context) (T, error)) (T, error) {
	ctx, cancel := boundedContext(parent, service.queryTimeout)
	defer cancel()
	var zero T
	select {
	case service.querySlots <- struct{}{}:
		defer func() { <-service.querySlots }()
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	result, err := work(ctx)
	if err != nil {
		return zero, service.publicError(operation, err)
	}
	return result, nil
}

func withMutation[T any](service *Service, parent context.Context, operation string, work func(context.Context) (T, error)) (T, error) {
	ctx, cancel := boundedContext(parent, service.mutationTimeout)
	defer cancel()
	result, err := work(ctx)
	if err != nil {
		var zero T
		return zero, service.publicError(operation, err)
	}
	return result, nil
}

func boundedContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, timeout)
}

func (service *Service) publicError(operation string, err error) error {
	if service != nil && service.onError != nil {
		service.onError(operation, err)
	}
	return publicError(operation, err)
}

func publicError(operation string, err error) error {
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	if errors.Is(err, ErrOTelRollback) {
		return ErrOTelRollback
	}
	if public := communityPricePublicError(err); public != nil {
		return public
	}
	return fmt.Errorf("%s failed", operation)
}

func inputError(subject string) error { return fmt.Errorf("%s is invalid", subject) }

func (service *Service) lockSettings(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-service.settingsLock:
		return nil
	}
}

func (service *Service) unlockSettings() { service.settingsLock <- struct{}{} }
