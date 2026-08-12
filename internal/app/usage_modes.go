package app

import (
	"context"
	"fmt"

	"cursor/internal/usage/agent"
	usageRuntime "cursor/internal/usage/runtime"
)

type usageModeHandlers struct {
	runAgent  func(context.Context) error
	install   func(context.Context) error
	uninstall func(context.Context) error
}

type usageModeDependencies struct {
	runAgent     func(context.Context) error
	installAgent func(context.Context) error
	setEnabled   func(context.Context, bool) error
}

// RunUsageMode dispatches the headless usage process modes before Wails is
// initialized. A false return means the caller should start the desktop app.
func RunUsageMode(ctx context.Context, args []string) (bool, error) {
	return dispatchUsageMode(ctx, args, productionUsageModeHandlers())
}

func productionUsageModeHandlers() usageModeHandlers {
	return newUsageModeHandlers(usageModeDependencies{
		runAgent:     RunUsageAgent,
		installAgent: agent.InstallUsageAgent,
		setEnabled:   setProductionUsageAgentEnabled,
	})
}

func newUsageModeHandlers(deps usageModeDependencies) usageModeHandlers {
	return usageModeHandlers{
		runAgent: deps.runAgent,
		install:  deps.installAgent,
		uninstall: func(ctx context.Context) error {
			if deps.setEnabled == nil {
				return fmt.Errorf("usage agent enable control is not configured")
			}
			return deps.setEnabled(ctx, false)
		},
	}
}

func setProductionUsageAgentEnabled(ctx context.Context, enabled bool) error {
	tokens, err := loadProductionSourceTokens()
	if err != nil {
		return fmt.Errorf("load usage source credentials: %w", err)
	}
	control, err := usageRuntime.NewProductionOverlayControl(tokens)
	if err != nil {
		return fmt.Errorf("create usage overlay cleanup: %w", err)
	}
	cleanup, err := agent.NewCleanup(control)
	if err != nil {
		return fmt.Errorf("create usage agent cleanup: %w", err)
	}
	return cleanup.SetEnabled(ctx, enabled)
}

func dispatchUsageMode(ctx context.Context, args []string, handlers usageModeHandlers) (bool, error) {
	handler, recognized := usageModeHandler(args, handlers)
	if !recognized {
		return false, nil
	}
	if len(args) != 1 {
		return true, fmt.Errorf("usage process mode accepts exactly one argument")
	}
	if ctx == nil || handler == nil {
		return true, fmt.Errorf("usage process mode is not configured")
	}
	return true, handler(ctx)
}

func usageModeHandler(args []string, handlers usageModeHandlers) (func(context.Context) error, bool) {
	for _, argument := range args {
		switch argument {
		case agent.UsageAgentRunArgument:
			return handlers.runAgent, true
		case agent.UsageAgentInstallArgument:
			return handlers.install, true
		case agent.UsageAgentUninstallArgument:
			return handlers.uninstall, true
		}
	}
	return nil, false
}
