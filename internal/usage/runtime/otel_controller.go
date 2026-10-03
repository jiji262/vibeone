package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cursor/internal/usage/agent"
	usageService "cursor/internal/usage/service"
)

const defaultOTelRollbackTimeout = 2 * time.Second

// OTelStartupFailureCode is the sanitized degraded-start health code.
const OTelStartupFailureCode = "otel_startup_failed"

var (
	ErrOTelControllerNotStarted = errors.New("usage OTel controller is not started")
	ErrOTelControllerShutdown   = errors.New("usage OTel controller is shut down")
)

type OTelSettingsLoader interface {
	Load(context.Context) (usageService.SettingsSnapshot, error)
}

// OTelRuntimeChildren groups one restartable OTel generation. Registration
// pins its exporter snapshot; Receiver owns receiver, overlay, and raw-body work.
type OTelRuntimeChildren struct {
	Registration agent.LifecycleHook
	Receiver     agent.LifecycleHook
}

type OTelRuntimeFactory interface {
	NewRuntime(context.Context) (OTelRuntimeChildren, error)
}

type OTelRuntimeFactoryFunc func(context.Context) (OTelRuntimeChildren, error)

func (factory OTelRuntimeFactoryFunc) NewRuntime(ctx context.Context) (OTelRuntimeChildren, error) {
	return factory(ctx)
}

type OTelControllerConfig struct {
	Settings        OTelSettingsLoader
	Factory         OTelRuntimeFactory
	RollbackTimeout time.Duration

	// AllowDegradedStart keeps the controller live after a fully rolled-back initial failure.
	AllowDegradedStart bool

	// Startup callbacks are ordered and isolated from lifecycle operations.
	OnStartupFailure  func(string, error)
	OnStartupRecovery func()
}

type OTelController struct {
	config               OTelControllerConfig
	gate                 chan struct{}
	notifications        otelControllerNotifications
	pendingNotifications []func()
	lifecycleCtx         context.Context
	lifecycleCancel      context.CancelFunc
	generation           *otelRuntimeGeneration
	started              bool
	startupDegraded      bool
	terminal             bool
}

func NewOTelController(config OTelControllerConfig) (*OTelController, error) {
	if config.Settings == nil || config.Factory == nil {
		return nil, errors.New("usage OTel controller requires settings and runtime factory")
	}
	if config.RollbackTimeout <= 0 || config.RollbackTimeout > defaultOTelRollbackTimeout {
		config.RollbackTimeout = defaultOTelRollbackTimeout
	}
	controller := &OTelController{config: config, gate: make(chan struct{}, 1)}
	controller.gate <- struct{}{}
	return controller, nil
}

func (controller *OTelController) Start(ctx context.Context) error {
	if ctx == nil {
		return errors.New("usage OTel controller start context is required")
	}
	if err := controller.acquire(ctx); err != nil {
		return err
	}
	defer controller.finishOperation()
	if err := ctx.Err(); err != nil {
		return err
	}
	if controller.terminal {
		return ErrOTelControllerShutdown
	}
	if controller.started {
		return nil
	}
	if err := controller.clearResidual(ctx); err != nil {
		return err
	}
	snapshot, err := controller.config.Settings.Load(ctx)
	if err != nil {
		return fmt.Errorf("load usage OTel setting: %w", err)
	}
	controller.lifecycleCtx, controller.lifecycleCancel = context.WithCancel(ctx)
	if snapshot.Settings.OTelEnabled {
		return controller.startEnabled(ctx)
	}
	controller.started = true
	return nil
}

func (controller *OTelController) startEnabled(ctx context.Context) error {
	err := controller.enable(ctx)
	if err == nil {
		controller.started = true
		return nil
	}
	if !controller.canDegradeStart(ctx, err) {
		controller.lifecycleCancel()
		return err
	}
	controller.started, controller.startupDegraded = true, true
	if callback := controller.config.OnStartupFailure; callback != nil {
		controller.queueNotification(func() { callback(OTelStartupFailureCode, err) })
	}
	return nil
}

func (controller *OTelController) canDegradeStart(ctx context.Context, cause error) bool {
	return controller.config.AllowDegradedStart && ctx.Err() == nil && controller.lifecycleCtx.Err() == nil &&
		controller.generation == nil && !errors.Is(cause, ErrOTelControllerShutdown) &&
		!errors.Is(cause, ErrOTelControllerNotStarted)
}

func (controller *OTelController) SetEnabled(ctx context.Context, enabled bool) error {
	if ctx == nil {
		return errors.New("usage OTel control context is required")
	}
	if err := controller.acquire(ctx); err != nil {
		return err
	}
	defer controller.finishOperation()
	if err := ctx.Err(); err != nil {
		return err
	}
	if controller.terminal {
		return ErrOTelControllerShutdown
	}
	if !controller.started {
		return ErrOTelControllerNotStarted
	}
	if enabled {
		if controller.generation != nil && controller.generation.allActive() {
			return nil
		}
		if err := controller.clearResidual(ctx); err != nil {
			return err
		}
		if err := controller.enable(ctx); err != nil {
			return err
		}
		controller.recordStartupRecovery()
		return nil
	}
	if controller.generation == nil {
		return nil
	}
	return controller.disable(ctx)
}

func (controller *OTelController) recordStartupRecovery() {
	if !controller.startupDegraded {
		return
	}
	controller.startupDegraded = false
	controller.queueNotification(controller.config.OnStartupRecovery)
}

func (controller *OTelController) Shutdown(ctx context.Context) error {
	if ctx == nil {
		return errors.New("usage OTel shutdown context is required")
	}
	if err := controller.acquire(ctx); err != nil {
		return err
	}
	defer controller.finishOperation()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !controller.terminal {
		controller.terminal = true
		if controller.lifecycleCancel != nil {
			controller.lifecycleCancel()
		}
	}
	if controller.generation == nil {
		return nil
	}
	controller.generation.cancel()
	err := stopOTelGeneration(ctx, controller.generation)
	if !controller.generation.anyActive() {
		controller.generation = nil
	}
	return err
}

func (controller *OTelController) enable(operationCtx context.Context) error {
	if err := controller.lifecycleCtx.Err(); err != nil {
		return err
	}
	children, err := controller.config.Factory.NewRuntime(operationCtx)
	if err != nil {
		return fmt.Errorf("create usage OTel runtime: %w", err)
	}
	if children.Registration == nil || children.Receiver == nil {
		return errors.New("usage OTel runtime requires registration and receiver hooks")
	}
	runCtx, cancel := context.WithCancel(controller.lifecycleCtx)
	generation := &otelRuntimeGeneration{ctx: runCtx, cancel: cancel, children: []otelRuntimeChild{
		{hook: children.Registration}, {hook: children.Receiver},
	}}
	controller.generation = generation
	for index := range generation.children {
		if err := generation.startChild(operationCtx, &generation.children[index]); err != nil {
			return controller.rollbackStart(operationCtx, err)
		}
	}
	return nil
}

func (controller *OTelController) rollbackStart(parent context.Context, cause error) error {
	generation := controller.generation
	generation.cancel()
	ctx, cancel := controller.rollbackContext(parent)
	defer cancel()
	rollbackErr := stopOTelGeneration(ctx, generation)
	if !generation.anyActive() {
		controller.generation = nil
	}
	return errors.Join(cause, rollbackErr)
}

func (controller *OTelController) disable(operationCtx context.Context) error {
	generation := controller.generation
	generation.cancel()
	stopErr := stopOTelGeneration(operationCtx, generation)
	if stopErr == nil && !generation.anyActive() {
		controller.generation = nil
		return nil
	}
	rollbackCtx, cancel := controller.rollbackContext(operationCtx)
	cleanupErr := stopOTelGeneration(rollbackCtx, generation)
	cancel()
	if generation.anyActive() {
		return errors.Join(stopErr, cleanupErr)
	}
	controller.generation = nil
	restartCtx, stopRestart := controller.rollbackContext(operationCtx)
	defer stopRestart()
	restartErr := controller.enable(restartCtx)
	return errors.Join(stopErr, cleanupErr, restartErr)
}

func (controller *OTelController) clearResidual(ctx context.Context) error {
	if controller.generation == nil {
		return nil
	}
	controller.generation.cancel()
	err := stopOTelGeneration(ctx, controller.generation)
	if err != nil || controller.generation.anyActive() {
		return errors.Join(errors.New("stop residual usage OTel runtime"), err)
	}
	controller.generation = nil
	return nil
}

func (controller *OTelController) rollbackContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(parent), controller.config.RollbackTimeout)
}

func (controller *OTelController) acquire(ctx context.Context) error {
	select {
	case <-controller.gate:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (controller *OTelController) release() { controller.gate <- struct{}{} }

var _ agent.LifecycleHook = (*OTelController)(nil)
var _ usageService.OTelControl = (*OTelController)(nil)
