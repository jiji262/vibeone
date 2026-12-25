package app

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"cursor/internal/appdata"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/bridge"
	"cursor/internal/certs"
	"cursor/internal/logger"
	"cursor/internal/mitm"
	"cursor/internal/netproxy"
	"cursor/internal/updater"
	"cursor/internal/usage/agent"

	"github.com/leaanthony/u"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

const (
	appName                  = "VibeOne"
	disableWebViewSandboxEnv = "VIBEONE_DISABLE_WEBVIEW_SANDBOX"
	// The first reconcile registers the LaunchAgent, and launchctl kickstart only
	// returns after launchd execs the agent binary. On a cold, quarantined start
	// that took longer than 10s here (the embedded backend needed 12s just to
	// bind), so exec.CommandContext SIGKILLed kickstart, repair rolled the
	// registration back, and usage stayed dead for the whole session. Later
	// starts hit the already-installed fast path and cost one launchctl print.
	desktopUsageReconcileTimeout = 60 * time.Second
	desktopUsageShutdownTimeout  = 10 * time.Second
)

// EmbeddedResources contains the desktop assets owned by the executable.
type EmbeddedResources struct {
	Assets   fs.FS
	AppIcon  []byte
	TrayIcon []byte
}

func init() {
	application.RegisterEvent[bridge.ProxyState]("proxy:state")
	application.RegisterEvent[bridge.UserConfig]("user-config:changed")
	application.RegisterEvent[bridge.ModelAdapterTestResultsPayload]("model-adapter-test:updated")
	application.RegisterEvent[bridge.UsageUpdatedPayload](agent.EventUsageUpdated)
	application.RegisterEvent[bridge.UsageScanProgressPayload](agent.EventScanProgress)
	application.RegisterEvent[updater.StatePayload](updater.EventState)
	application.RegisterEvent[updater.ProgressPayload](updater.EventProgress)
	application.RegisterEvent[updater.ReadyPayload](updater.EventReady)
	application.RegisterEvent[updater.ErrorPayload](updater.EventError)
}

type desktopApplication struct {
	usage         *DesktopUsage
	proxy         *bridge.ProxyService
	windowService *bridge.WindowService
	updater       *updater.Manager
	window        *application.WebviewWindow
	ctx           context.Context
	cancel        context.CancelFunc
}

// Run starts the Wails desktop process. Headless usage modes are dispatched by main first.
func Run(resources EmbeddedResources) error {
	logger.Init()
	netproxy.InstallDefaultTransport()

	// CA 必须按安装实例生成：随二进制分发的共享私钥等于给任何拿到安装包的人
	// 一把能为任意域名签发、且被本机系统信任的证书。旧的共享 CA 会在这里被
	// 指纹识别并就地轮换，再由 client 层从系统信任库里清掉。
	if err := appdata.EnsureAssistantHome(); err != nil {
		return err
	}
	// 应用内代理设置只在启动与保存时读盘;文件不存在时什么都不做,与之前完全一致。
	netproxy.ApplySettingsFile(appdata.NetworkSettingsFilePath())
	certManager, certPEM, err := certs.LoadOrCreateManager(appdata.CACertFilePath(), appdata.CAKeyFilePath())
	if err != nil {
		return err
	}
	logCAInfo(certPEM)
	backendURL := "http://" + serverconfig.DefaultBackendListenAddr
	proxyServer, err := mitm.NewProxyServer(serverconfig.DefaultProxyListenAddr, backendURL, "", "", certManager)
	if err != nil {
		return err
	}
	usage, proxy, err := prepareDesktopUsageServices(desktopUsageBootstrap{
		newUsage: func() (*DesktopUsage, error) { return NewDesktopUsage(DesktopUsageConfig{}) },
		newProxy: func(option bridge.ProxyServiceOption) *bridge.ProxyService {
			return bridge.NewProxyService(proxyServer, certManager, certPEM, option)
		},
		onPrepareFailure: func(cause error) {
			logger.Errorf("%s: %v", desktopUsagePrepareFailureMessage, cause)
		},
		onReconcileFailure: func(cause error) {
			logger.Errorf("%s: %v", desktopUsageReconcileFailureMessage, cause)
		},
	})
	if err != nil {
		return err
	}
	desktopCtx, cancel := context.WithCancel(context.Background())
	desktop := &desktopApplication{
		usage: usage, proxy: proxy, windowService: bridge.NewWindowService(),
		ctx: desktopCtx, cancel: cancel,
	}
	app := newWailsApplication(resources, desktop)

	if err := bindDesktopUsageService(desktopCtx, app, usage); err != nil {
		logger.Error(desktopUsageBindFailureMessage)
	}
	desktop.updater = updater.NewManagerWithUsageLifecycle(app, desktopUsageLifecycle(usage))
	configureDesktopWindow(app, desktop, resources)
	return app.Run()
}

type desktopUsageBootstrap struct {
	newUsage           func() (*DesktopUsage, error)
	newProxy           func(bridge.ProxyServiceOption) *bridge.ProxyService
	onPrepareFailure   func(error)
	onReconcileFailure func(error)
}

func prepareDesktopUsageServices(config desktopUsageBootstrap) (*DesktopUsage, *bridge.ProxyService, error) {
	if config.newUsage == nil || config.newProxy == nil {
		return nil, nil, fmt.Errorf("desktop usage bootstrap is not configured")
	}
	usage, err := config.newUsage()
	if err != nil {
		if config.onPrepareFailure != nil {
			config.onPrepareFailure(err)
		}
		if usage == nil {
			return nil, config.newProxy(nil), nil
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), desktopUsageReconcileTimeout)
	err = usage.ReconcileAgent(ctx)
	cancel()
	if err != nil && config.onReconcileFailure != nil {
		config.onReconcileFailure(err)
	}
	return usage, config.newProxy(usage.ProxyOption()), nil
}

func newWailsApplication(resources EmbeddedResources, desktop *desktopApplication) *application.App {
	transport := newEventTransport()
	app := application.New(desktopOptions(resources, desktop, transport))
	// 和默认的传输一样用框架的日志,只是要等应用建好才拿得到。
	application.HTTPTransportWithLogger(app.Logger)(transport.HTTPTransport)
	return app
}

func desktopOptions(resources EmbeddedResources, desktop *desktopApplication, transport application.Transport) application.Options {
	metrics := bridge.NewMetricsService()
	return application.Options{
		Name: appName, Description: appName,
		Services: []application.Service{
			application.NewService(desktop.proxy), application.NewService(metrics),
			application.NewService(desktop.windowService),
		},
		Assets:  application.AssetOptions{Handler: application.AssetFileServerFS(resources.Assets)},
		Windows: application.WindowsOptions{AdditionalBrowserArgs: windowsAdditionalBrowserArgs()},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyRegular,
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		OnShutdown: desktop.shutdown,
		Transport:  transport,
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: "com.vibeone.single-instance",
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				logger.Infof("检测到重复启动请求，已激活主窗口")
				if desktop.window != nil {
					desktop.window.Show().Focus()
				}
			},
		},
	}
}

func configureDesktopWindow(app *application.App, desktop *desktopApplication, resources EmbeddedResources) {
	desktop.windowService.SetApp(app)
	desktop.windowService.SetUpdater(desktop.updater)
	desktop.window = newMainWindow(app)
	configureDesktopTray(desktopTrayConfig{
		app: app, window: desktop.window, proxy: desktop.proxy,
		updater: desktop.updater, resources: resources,
		startProxy: desktop.startProxy,
	})
}

func (desktop *desktopApplication) startProxy() {
	config := desktopProxyStartConfig{
		startProxy:        func() error { _, err := desktop.proxy.StartProxy(); return err },
		logCaptureFailure: func(message string) { logger.Error(message) },
		logCaptureCause: func(cause error) {
			logger.Errorf("%s: %v", desktopUsageCaptureFailureMessage, cause)
		},
	}
	if desktop.usage != nil {
		config.startCapture = desktop.usage.Start
	}
	if err := startDesktopModelProxy(desktop.ctx, config); err != nil {
		logger.Errorf("启动服务失败: %v", err)
	}
}

func (desktop *desktopApplication) shutdown() {
	if desktop.updater != nil {
		desktop.updater.Shutdown()
	}
	desktop.proxy.ShutdownForQuit()
	ctx, cancel := context.WithTimeout(context.Background(), desktopUsageShutdownTimeout)
	defer cancel()
	if desktop.usage != nil {
		if err := desktop.usage.Shutdown(ctx); err != nil {
			logger.Error(desktopUsageShutdownFailureMessage)
		}
	}
	desktop.cancel()
}

func newMainWindow(app *application.App) *application.WebviewWindow {
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		// 1360 宽是中继页信号路径横排的门槛（内容区需 ≥1128），窄于此界面会自动竖排。
		Title: appName, Width: 1360, Height: 840, MinWidth: 800, MinHeight: 600,
		// 与前端日光主题的 canvas 同色，避免加载瞬间闪一下旧的暖纸底。
		Frameless: runtime.GOOS == "windows", URL: "/", BackgroundColour: application.RGBA{
			Red: 244, Green: 248, Blue: 244, Alpha: 255,
		},
		MinimiseButtonState: application.ButtonEnabled, MaximiseButtonState: application.ButtonEnabled,
		CloseButtonState: application.ButtonEnabled,
		Mac: application.MacWindow{
			Backdrop: application.MacBackdropLiquidGlass, DisableShadow: false,
			TitleBar: application.MacTitleBar{
				AppearsTransparent: true, HideTitle: true, FullSizeContent: true,
				UseToolbar: false, HideToolbarSeparator: true,
			},
			WebviewPreferences: application.MacWebviewPreferences{
				FullscreenEnabled: u.True, TextInteractionEnabled: u.True,
				AllowsBackForwardNavigationGestures: u.False,
			},
		},
		Windows: application.WindowsWindow{HiddenOnTaskbar: false},
	})
	window.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		window.Hide()
		event.Cancel()
	})
	return window
}

func logCAInfo(certPEM []byte) {
	if len(certPEM) == 0 {
		logger.Errorf("installation CA is empty")
		return
	}
	cert, err := parseCert(certPEM)
	if err != nil {
		logger.Errorf("parse installation CA failed: %v", err)
		return
	}
	sum := sha256.Sum256(cert.Raw)
	logger.Infof("installation CA loaded: sha256=%s subject=%s valid=%s~%s",
		strings.ToUpper(hex.EncodeToString(sum[:])), cert.Subject.String(),
		cert.NotBefore.Format(time.RFC3339), cert.NotAfter.Format(time.RFC3339))
}

func parseCert(data []byte) (*x509.Certificate, error) {
	if block, _ := pem.Decode(data); block != nil {
		return x509.ParseCertificate(block.Bytes)
	}
	return x509.ParseCertificate(data)
}

func windowsAdditionalBrowserArgs() []string {
	value := strings.TrimSpace(os.Getenv(disableWebViewSandboxEnv))
	disableSandbox, err := strconv.ParseBool(value)
	if err != nil || !disableSandbox {
		return nil
	}
	return []string{"--no-sandbox"}
}
