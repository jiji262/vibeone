package app

import (
	"context"
	"errors"
	"sync"

	"cursor/internal/usage"
	"cursor/internal/usage/collector"
	"cursor/internal/usage/overlay"
	"cursor/internal/usage/runtime"
	"cursor/internal/usage/store"
)

var errUsageAgentSelfDisable = errors.New("usage agent cannot disable its own process")

type usageAgentCompositionInput struct {
	ctx          context.Context
	database     *store.Store
	blobs        store.BlobStore
	catalog      *runtime.ExporterSnapshotCatalog
	owner        *usageAgentResourceHook
	dependencies usageAgentDependencies
}
type usageCollectionInput struct {
	ctx      context.Context
	database *store.Store
	blobs    store.BlobStore
	pricing  *runtime.Pricing
	ingest   collector.IngestStore
}
type usageAgentServiceInput struct {
	database       *store.Store
	adapters       usageAgentAdapters
	settings       *runtime.SettingsAdapter
	scans          *runtime.ScanController
	dependencies   usageAgentDependencies
	sourceTokens   map[overlay.Source]string
	catalog        *runtime.ExporterSnapshotCatalog
	fanoutAppender *runtime.CurrentFanoutAppender
	maintenance    *pricingMaintenanceHook
}

type usageAgentSelfControl struct{}

func (usageAgentSelfControl) SetEnabled(_ context.Context, enabled bool) error {
	if enabled {
		return nil
	}
	return errUsageAgentSelfDisable
}

type usageAgentOwnedProcess struct {
	process  usageAgentProcess
	resource *usageAgentResourceHook
}

func (process *usageAgentOwnedProcess) Run(ctx context.Context) error {
	if process == nil || process.process == nil || process.resource == nil {
		return errors.New("usage agent process is not configured")
	}
	runErr := process.process.Run(ctx)
	return errors.Join(runErr, process.resource.closeIfNeeded())
}

type usageAgentResourceHook struct {
	mu        sync.Mutex
	prepare   func()
	close     func() error
	attempted bool
	result    error
}

func newUsageAgentResourceHook(prepare func(), close func() error) *usageAgentResourceHook {
	return &usageAgentResourceHook{prepare: prepare, close: close}
}

// PrepareShutdown 在关停一开始叫停数据库的后台工作,但不关库(关库仍在 Shutdown)。
func (resource *usageAgentResourceHook) PrepareShutdown() {
	if resource.prepare != nil {
		resource.prepare()
	}
}

func (*usageAgentResourceHook) Start(context.Context) error { return nil }

func (resource *usageAgentResourceHook) Shutdown(context.Context) error {
	return resource.closeResource()
}

func (resource *usageAgentResourceHook) closeIfNeeded() error {
	resource.mu.Lock()
	alreadyAttempted := resource.attempted
	resource.mu.Unlock()
	if alreadyAttempted {
		return nil
	}
	return resource.closeResource()
}

func (resource *usageAgentResourceHook) closeResource() error {
	resource.mu.Lock()
	defer resource.mu.Unlock()
	if resource.attempted {
		return resource.result
	}
	resource.attempted = true
	if resource.close == nil {
		resource.result = errors.New("usage agent resource closer is required")
	} else {
		resource.result = resource.close()
	}
	return resource.result
}

type usageScheduleObserver struct {
	mu       sync.RWMutex
	observer runtime.SettingsPostCommitObserver
}

func (observer *usageScheduleObserver) bind(target runtime.SettingsPostCommitObserver) error {
	if target == nil {
		return errors.New("usage schedule observer is required")
	}
	observer.mu.Lock()
	defer observer.mu.Unlock()
	if observer.observer != nil {
		return errors.New("usage schedule observer is already bound")
	}
	observer.observer = target
	return nil
}

func (observer *usageScheduleObserver) ValidateCommittedSettings(settings usage.Settings) error {
	target := observer.target()
	if target == nil {
		return errors.New("usage schedule observer is not bound")
	}
	return target.ValidateCommittedSettings(settings)
}

func (observer *usageScheduleObserver) SettingsCommitted(settings usage.Settings) {
	if target := observer.target(); target != nil {
		target.SettingsCommitted(settings)
	}
}

func (observer *usageScheduleObserver) target() runtime.SettingsPostCommitObserver {
	observer.mu.RLock()
	defer observer.mu.RUnlock()
	return observer.observer
}
