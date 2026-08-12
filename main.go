package main

import (
	"context"
	"cursor/internal/app"
	"cursor/internal/logger"
	"embed"
	"os"
	"os/signal"
	"syscall"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var appIcon []byte

//go:embed build/tray.png
var trayIcon []byte

func main() {
	logger.Init()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	handled, err := app.RunUsageMode(ctx, os.Args[1:])
	if handled {
		exitOnError("usage process mode failed", err)
		return
	}
	err = app.Run(app.EmbeddedResources{
		Assets:   assets,
		AppIcon:  appIcon,
		TrayIcon: trayIcon,
	})
	exitOnError("app run failed", err)
}

func exitOnError(message string, err error) {
	if err == nil {
		return
	}
	logger.Errorf("%s: %v", message, err)
	os.Exit(1)
}
