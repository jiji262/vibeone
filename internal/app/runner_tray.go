package app

import (
	"runtime"

	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/bridge"
	"cursor/internal/buildinfo"
	"cursor/internal/logger"
	"cursor/internal/updater"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

type desktopTrayConfig struct {
	app        *application.App
	window     *application.WebviewWindow
	proxy      *bridge.ProxyService
	updater    *updater.Manager
	resources  EmbeddedResources
	startProxy func()
}

type desktopTrayItems struct {
	status, start, stop, update *application.MenuItem
	show, hide, quit            *application.MenuItem
	clients                     map[string]*application.Menu
}

type desktopTray struct {
	config desktopTrayConfig
	tray   *application.SystemTray
	menu   *application.Menu
	items  desktopTrayItems
	locale string
}

func configureDesktopTray(config desktopTrayConfig) {
	controller := newDesktopTray(config)
	controller.bindEvents()
	controller.applyIcon()
	controller.tray.SetTooltip(appName)
	controller.tray.OnClick(controller.toggleWindow).SetMenu(controller.menu)
	controller.refresh()
	controller.rebuildClients()
}

func newDesktopTray(config desktopTrayConfig) *desktopTray {
	controller := &desktopTray{config: config, locale: "zh-CN"}
	controller.tray = config.app.SystemTray.New()
	controller.menu = config.app.Menu.New()
	controller.buildMenu()
	return controller
}

func (controller *desktopTray) buildMenu() {
	menu := controller.menu
	items := &controller.items
	items.status = menu.Add("状态：未启动").SetEnabled(false)
	menu.AddSeparator()
	items.start = menu.Add("启动服务")
	items.stop = menu.Add("停止服务")
	items.update = menu.Add("检查更新").OnClick(func(*application.Context) {
		controller.config.updater.CheckNow(true)
	})
	menu.AddSeparator()
	items.clients = map[string]*application.Menu{
		serverconfig.ClientClaudeCode: menu.AddSubmenu("Claude Code"),
		serverconfig.ClientCodex:      menu.AddSubmenu("Codex"),
	}
	menu.AddSeparator()
	items.show = menu.Add("显示窗口").OnClick(func(*application.Context) { controller.showWindow() })
	items.hide = menu.Add("隐藏窗口").OnClick(func(*application.Context) { controller.config.window.Hide() })
	menu.AddSeparator()
	items.quit = menu.Add("退出").OnClick(func(*application.Context) { controller.config.app.Quit() })
	items.start.OnClick(func(*application.Context) { controller.config.startProxy(); controller.refresh() })
	items.stop.OnClick(func(*application.Context) {
		if _, err := controller.config.proxy.StopProxy(); err != nil {
			logger.Errorf("停止服务失败: %v", err)
		}
		controller.refresh()
	})
}

func (controller *desktopTray) bindEvents() {
	eventBus := controller.config.app.Event
	eventBus.On("locale:changed", func(event *application.CustomEvent) {
		if locale, ok := event.Data.(string); ok {
			controller.locale = locale
			controller.updateLabels()
			controller.rebuildClients()
		}
	})
	eventBus.On("proxy:state", func(*application.CustomEvent) { controller.refresh() })
	eventBus.On("user-config:changed", func(*application.CustomEvent) { controller.rebuildClients() })
	eventBus.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		logger.Infof("应用版本：v%s", buildinfo.CurrentVersion())
		controller.config.updater.Start()
		captureResidueThenAutostart(func() { bridge.CaptureLaunchResidue(controller.config.proxy) }, controller.startProxyOnLaunch)
	})
}

// spawnAutostart 是测试缝,生产即起一个 goroutine。
var spawnAutostart = func(autostart func()) { go autostart() }

// captureResidueThenAutostart 先同步拍下上次退出留下的改动,再在后台自启。顺序不能反:
// 自启成功会按开关重新接管,之后就分不清哪些是上次留下的。
func captureResidueThenAutostart(capture func(), autostart func()) {
	capture()
	spawnAutostart(autostart)
}

func (controller *desktopTray) startProxyOnLaunch() {
	logger.Infof("application started, begin auto start service in background")
	controller.config.startProxy()
	state := controller.config.proxy.GetState()
	if state.Running {
		logger.Infof("代理已自动启动: %s", state.ProxyListenAddr)
	}
}

func (controller *desktopTray) rebuildClients() {
	rebuildTrayClientSubmenus(controller.config.proxy, controller.items.clients, controller.locale)
	controller.tray.SetMenu(controller.menu)
}

func (controller *desktopTray) refresh() {
	state := controller.config.proxy.GetState()
	controller.items.start.SetEnabled(!state.Running)
	controller.items.stop.SetEnabled(state.Running)
	controller.updateLabels()
}

func (controller *desktopTray) updateLabels() {
	running := controller.config.proxy.GetState().Running
	labels := labelsForLocale(controller.locale, running)
	items := controller.items
	items.status.SetLabel(labels.status)
	items.start.SetLabel(labels.start)
	items.stop.SetLabel(labels.stop)
	items.update.SetLabel(labels.update)
	items.show.SetLabel(labels.show)
	items.hide.SetLabel(labels.hide)
	items.quit.SetLabel(labels.quit)
}

type trayLabels struct {
	status, start, stop, update, show, hide, quit string
}

func labelsForLocale(locale string, running bool) trayLabels {
	switch locale {
	case "en-US":
		return englishTrayLabels(running)
	case "ja-JP":
		return japaneseTrayLabels(running)
	case "ru-RU":
		return russianTrayLabels(running)
	default:
		return chineseTrayLabels(running)
	}
}

func chineseTrayLabels(running bool) trayLabels {
	status := "状态：未启动"
	if running {
		status = "状态：运行中"
	}
	return trayLabels{status, "启动服务", "停止服务", "检查更新", "显示窗口", "隐藏窗口", "退出"}
}

func englishTrayLabels(running bool) trayLabels {
	status := "Status: Not Started"
	if running {
		status = "Status: Running"
	}
	return trayLabels{status, "Start Service", "Stop Service", "Check for Updates", "Show Window", "Hide Window", "Exit"}
}

func japaneseTrayLabels(running bool) trayLabels {
	status := "状態：未起動"
	if running {
		status = "状態：実行中"
	}
	return trayLabels{status, "サービス起動", "サービス停止", "アップデートを確認", "ウィンドウを表示", "ウィンドウを非表示", "終了"}
}

func russianTrayLabels(running bool) trayLabels {
	status := "Статус: не запущено"
	if running {
		status = "Статус: запущено"
	}
	return trayLabels{status, "Запустить сервис", "Остановить сервис", "Проверить обновления", "Показать окно", "Скрыть окно", "Выход"}
}

func (controller *desktopTray) showWindow() {
	controller.config.window.Show().Focus()
}

func (controller *desktopTray) toggleWindow() {
	if controller.config.window.IsVisible() {
		controller.config.window.Hide()
		return
	}
	controller.showWindow()
}

func (controller *desktopTray) applyIcon() {
	resources := controller.config.resources
	if len(resources.AppIcon) == 0 {
		return
	}
	switch runtime.GOOS {
	case "darwin":
		controller.tray.SetTemplateIcon(resources.TrayIcon)
	case "windows":
		controller.tray.SetIcon(resources.AppIcon)
	default:
		controller.tray.SetIcon(resources.TrayIcon)
	}
}
