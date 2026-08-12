package runtime

import (
	"context"
	"errors"
	"fmt"

	"cursor/internal/usage/agent"
)

type otelRuntimeGeneration struct {
	ctx      context.Context
	cancel   context.CancelFunc
	children []otelRuntimeChild
}

type otelRuntimeChild struct {
	hook          agent.LifecycleHook
	started       bool
	needsShutdown bool
}

func (generation *otelRuntimeGeneration) startChild(operationCtx context.Context, child *otelRuntimeChild) error {
	stopForward := context.AfterFunc(operationCtx, generation.cancel)
	child.needsShutdown = true
	err := child.hook.Start(generation.ctx)
	forwardStopped := stopForward()
	if err == nil && !forwardStopped {
		err = operationCtx.Err()
	}
	if err == nil {
		err = generation.ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("start usage OTel runtime child: %w", err)
	}
	child.started = true
	return nil
}

func stopOTelGeneration(ctx context.Context, generation *otelRuntimeGeneration) error {
	var result error
	for index := len(generation.children) - 1; index >= 0; index-- {
		child := &generation.children[index]
		if !child.needsShutdown {
			continue
		}
		if err := child.hook.Shutdown(ctx); err != nil {
			result = errors.Join(result, err)
			continue
		}
		child.started, child.needsShutdown = false, false
	}
	return result
}

func (generation *otelRuntimeGeneration) allActive() bool {
	if len(generation.children) == 0 || generation.ctx.Err() != nil {
		return false
	}
	for _, child := range generation.children {
		if !child.started {
			return false
		}
	}
	return true
}

func (generation *otelRuntimeGeneration) anyActive() bool {
	for _, child := range generation.children {
		if child.needsShutdown {
			return true
		}
	}
	return false
}
