package app

import (
	"context"
	"fmt"

	"cursor/internal/updater"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	desktopUsagePrepareFailureMessage   = "用量采集初始化失败，模型代理将继续启动"
	desktopUsageReconcileFailureMessage = "用量采集器注册修复失败，模型代理将继续启动"
	desktopUsageBindFailureMessage      = "用量服务绑定失败，模型代理将继续启动"
	desktopUsageCaptureFailureMessage   = "用量捕获启动失败，模型代理将继续启动"
	desktopUsageShutdownFailureMessage  = "用量捕获停止失败"
)

type desktopProxyStartConfig struct {
	startCapture      func(context.Context) error
	startProxy        func() error
	logCaptureFailure func(string)
}

func startDesktopModelProxy(ctx context.Context, config desktopProxyStartConfig) error {
	if config.startProxy == nil {
		return fmt.Errorf("desktop model proxy start is not configured")
	}
	if config.startCapture != nil {
		if err := config.startCapture(ctx); err != nil && config.logCaptureFailure != nil {
			config.logCaptureFailure(desktopUsageCaptureFailureMessage)
		}
	}
	return config.startProxy()
}

func bindDesktopUsageService(ctx context.Context, app *application.App, usage *DesktopUsage) error {
	if usage == nil {
		return nil
	}
	service, err := usage.BindUsageService(ctx, app.Event)
	if err != nil {
		return err
	}
	app.RegisterService(application.NewService(service))
	return nil
}

func desktopUsageLifecycle(usage *DesktopUsage) updater.UsageUpdateLifecycle {
	if usage == nil {
		return nil
	}
	return usage.UpdaterLifecycle()
}
