package client

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"cursor/internal/appdata"
	backend "cursor/internal/backend"
	"cursor/internal/backend/relay"
	serverconfig "cursor/internal/backend/server/config"
	"cursor/internal/buildinfo"
	"cursor/internal/certs"
	"cursor/internal/cursoraccount"
	"cursor/internal/license"
	"cursor/internal/logger"
	"cursor/internal/mitm"
	"cursor/internal/netproxy"
)

const (
	// publicAPITimeout 表示当前模块中的 publicAPITimeout 状态值。
	publicAPITimeout = 15 * time.Second
	// backendReadyTimeout 表示等待嵌入式 backend 就绪的最长时间。
	backendReadyTimeout = 15 * time.Second
	// backendHealthCheckInterval 表示轮询 backend 健康检查的间隔。
	backendHealthCheckInterval = 1 * time.Second
	// backendHealthCheckAttemptTimeout 限制单次健康检查耗时，避免一次阻塞吃掉全部启动预算。
	backendHealthCheckAttemptTimeout = 1 * time.Second
)

// ProxyService 定义了当前模块中的 ProxyService 类型。
type ProxyService struct {
	// proxy 表示当前声明中的 proxy。
	proxy *mitm.ProxyServer
	// certManager 用于在代理监听地址变化时重建 MITM 服务。
	certManager *certs.Manager
	// backendHost 表示当前嵌入式 backend 服务。
	backendHost *backend.Host
	// relayHost 表示 CLI 客户端中继服务(Claude Code / Codex 入口)。
	relayHost *relay.Host
	// usageObserver 是 Relay 创建时注入的非阻塞 usage capture 边界。
	usageObserver *relay.UsageObserver
	// cursorAccount 持有仅供插件、Skills 和 MCP 控制面使用的真实 Cursor 身份。
	cursorAccount *cursoraccount.Manager
	// license 持有本机激活凭据，决定本地代理服务是否允许启动。
	license *license.Manager

	// lifecycleMu 串行化 StartProxy / StopProxy / ShutdownForQuit。
	// 自启动、托盘、界面三个入口互相独立，自动启动耗时可达十几秒，
	// 期间用户手动点启动会并发进入同一套流程：两边都要注入宿主 Cursor 配置、
	// 装 CA、写环境变量，且启动失败分支会回滚停服——不串行化就会出现
	// 后失败的一方把先成功的一方停掉。退出 teardown 同样必须串行:
	// 曾出现退出钩子插进启动中途执行,关掉刚绑定的 listener,启动侧
	// 健康检查报出误导性的「进程内成功但 loopback 拒连」。
	lifecycleMu sync.Mutex
	// quitting 置位后拒绝新的 StartProxy;ShutdownForQuit 先置位再等锁,
	// 保证排队中的启动请求醒来后自行放弃。
	quitting atomic.Bool
	// startCancelMu 保护 startCancel:在途 StartProxy 注册的取消回调,
	// 退出时先取消(让长阶段——端口等待/健康轮询——立即放弃),再等 lifecycleMu。
	startCancelMu sync.Mutex
	startCancel   context.CancelFunc

	// certMu 只串行化证书的探测 / 安装 / 移除。
	//
	// 刻意不复用 lifecycleMu：ShutdownForQuit 持 lifecycleMu 且无超时，
	// 被 Wails OnShutdown 同步调用。证书操作会阻塞在系统授权框上（用户不作为可无限久），
	// 一旦共用同一把锁，用户点了安装再点退出就会让应用永久挂死。
	// 与 docs/spec/common-mistakes.md「退出钩子不与启动流程串行」同族但解法相反：
	// 那条要求串行，这条要求隔离。
	certMu sync.Mutex
	// caStatusMu 只保护 caStatusCache / caStatusAt 两个字段本身的读写。
	//
	// 刻意不复用 certMu：GetCursorCAStatus 用 certMu.TryLock() 探测是否有
	// 安装/移除正在跑，如果缓存也挂在 certMu 下，读缓存这个动作本身就会被
	// 阻塞在系统授权框上——那正是要修的 bug。caStatusMu 只服务两次内存赋值，
	// 持锁时间是纳秒级，绝不会长时间占用。
	caStatusMu    sync.Mutex
	caStatusCache *CursorCAStatus
	caStatusAt    time.Time

	// mu 表示当前声明中的 mu。
	mu sync.RWMutex
	// lastError 表示当前声明中的 lastError。
	lastError string
	// lastErrorClientRestore 表示 lastError 是停服时的客户端配置恢复失败(全部还原成功后可清掉)。
	lastErrorClientRestore bool

	// configMu 表示当前声明中的 configMu。
	configMu sync.Mutex
	// configPath 表示当前声明中的 configPath。
	configPath string
	// configChangedSink 非 nil 时代替 Wails 广播 user-config:changed,仅供测试注入。
	configChangedSink func(UserConfig)
	// store 表示统一的配置存储。
	store *serverconfig.Store
	// caCertPEM 表示当前声明中的 caCertPEM。
	caCertPEM []byte

	// caFileMu 表示当前声明中的 caFileMu。
	caFileMu sync.Mutex
	// caFilePath 表示当前声明中的 caFilePath。
	caFilePath string

	// publicClient 表示当前声明中的 publicClient。
	publicClient *http.Client
	// logsRoot 表示当前声明中的 logsRoot。
	logsRoot string
	// modelTestMu 保护模型测速缓存。
	modelTestMu sync.RWMutex
	// modelTestResults 保存当前进程内的模型测速结果。
	modelTestResults map[string]ModelAdapterTestResult
	// modelTestStorePath 是测速结果落盘文件;空串表示不落盘(零值 ProxyService 与测试默认如此)。
	modelTestStorePath string
	// modelTestStoreOnce 保证落盘结果只在首次查询或测速时读一次。
	modelTestStoreOnce sync.Once
	// modelTestPersist 是测速结果落盘器,未配置路径时为 nil。
	modelTestPersist *modelTestStore

	// clientTakeoverLocks 按 clientID 串行化客户端接管的 Apply/Restore/Sync 调用。
	clientTakeoverLocks *clientTakeoverLocks
	// clientOverlayState 缓存唯一 usage composer，与 agent 进程共享文件锁。
	clientOverlayState clientOverlayState
	// launchResidue 缓存启动时(自启之前)拍下的上次退出遗留。
	launchResidue launchResidueState
	diagnostics   diagnosticsState // 诊断信息的用量 health 来源与最近一次预览
}

type ProxyServiceOption func(*ProxyService)

// AttachUsageObserver injects usage capture without adding a Wails method.
func AttachUsageObserver(observer *relay.UsageObserver) ProxyServiceOption {
	return func(service *ProxyService) {
		service.usageObserver = observer
		if service.relayHost != nil {
			service.relayHost.SetUsageObserver(observer)
		}
	}
}

// NewProxyService 用于处理与 NewProxyService 相关的逻辑。
func NewProxyService(proxy *mitm.ProxyServer, certManager *certs.Manager, caCertPEM []byte, options ...ProxyServiceOption) *ProxyService {
	if err := appdata.EnsureAssistantHome(); err != nil {
		logger.Errorf("ensure assistant home failed: %v", err)
	}
	copiedCert := make([]byte, len(caCertPEM))
	copy(copiedCert, caCertPEM)

	service := &ProxyService{
		proxy:               proxy,
		certManager:         certManager,
		configPath:          resolveUserConfigPath(),
		logsRoot:            resolveLogsRootPath(),
		caCertPEM:           copiedCert,
		publicClient:        netproxy.NewHTTPClient(publicAPITimeout),
		modelTestResults:    make(map[string]ModelAdapterTestResult),
		modelTestStorePath:  appdata.ModelTestResultsFilePath(),
		clientTakeoverLocks: newClientTakeoverLocks(),
	}
	for _, option := range options {
		if option != nil {
			option(service)
		}
	}
	service.cursorAccount = cursoraccount.NewManager(
		filepath.Join(appdata.DataRootPath(), "cursor-account.json"),
		netproxy.NewHTTPClient(publicAPITimeout),
	)
	service.license = license.NewManager(
		appdata.LicenseFilePath(),
		netproxy.NewHTTPClient(publicAPITimeout),
		buildinfo.CurrentVersion(),
	)
	// 授权在运行期失效（撤销 / 封禁 / 到期）时立刻停掉本地代理，
	// 否则常驻托盘的应用会一直保持已启动状态直到用户重启。
	service.license.SetRevokeHook(func() {
		logger.Infof("license revoked at runtime, stopping proxy")
		if _, err := service.StopProxy(); err != nil {
			logger.Errorf("stop proxy after license revoke failed: %v", err)
		}
	})
	service.license.StartHeartbeat()
	service.store = serverconfig.NewStore(service.configPath, service.logsRoot)
	host, err := backend.NewHost(service.store, service.cursorAccount)
	if err != nil {
		logger.Errorf("init backend host failed: %v", err)
	} else {
		service.attachBackendHost(host)
	}
	return service
}

func (s *ProxyService) ensureBackendHost() error {
	if s == nil {
		return nil
	}
	if s.backendHost != nil {
		return nil
	}
	host, err := backend.NewHost(s.store, s.cursorAccount)
	if err != nil {
		return err
	}
	s.attachBackendHost(host)
	return nil
}

func (s *ProxyService) ensureProxy(cfg serverconfig.Config) error {
	if s == nil {
		return nil
	}
	baseURL := ""
	if s.backendHost != nil {
		baseURL = s.backendHost.BaseURL()
	}
	if baseURL == "" {
		baseURL = "http://" + cfg.BackendListenAddr
	}
	listenAddr := cfg.ProxyListenAddr

	if s.proxy != nil {
		snapshot := s.proxy.Snapshot()
		if snapshot.ListenAddr == listenAddr {
			return s.proxy.UpdateBaseURL(baseURL)
		}
		if snapshot.Running {
			return fmt.Errorf("代理正在运行，不能从 %s 切换到 %s，请先停止服务", snapshot.ListenAddr, listenAddr)
		}
	}

	proxyServer, err := mitm.NewProxyServer(listenAddr, baseURL, "", "", s.certManager)
	if err != nil {
		return err
	}
	s.proxy = proxyServer
	return nil
}

// registerStartCancel 记录在途 StartProxy 的取消回调,供退出时打断长阶段。
func (s *ProxyService) registerStartCancel(cancel context.CancelFunc) {
	s.startCancelMu.Lock()
	defer s.startCancelMu.Unlock()
	s.startCancel = cancel
}

func (s *ProxyService) clearStartCancel() {
	s.startCancelMu.Lock()
	defer s.startCancelMu.Unlock()
	s.startCancel = nil
}

func (s *ProxyService) cancelInflightStart() {
	s.startCancelMu.Lock()
	cancel := s.startCancel
	s.startCancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *ProxyService) waitForBackend(ctx context.Context) error {
	if s == nil || s.backendHost == nil {
		return nil
	}
	ticker := time.NewTicker(backendHealthCheckInterval)
	defer ticker.Stop()
	var lastErr error
	for {
		healthCtx, healthCancel := context.WithTimeout(ctx, backendHealthCheckAttemptTimeout)
		err := s.backendHost.HealthCheck(healthCtx)
		healthCancel()
		if err == nil {
			return nil
		}
		lastErr = err
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return fmt.Errorf("等待内置后端就绪失败: %w", lastErr)
			}
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (s *ProxyService) ensureRelayHost() error {
	if s == nil || s.relayHost != nil {
		return nil
	}
	if err := s.ensureBackendHost(); err != nil {
		return err
	}
	host, err := relay.NewHost(s.backendHost.ConfigManager())
	if err != nil {
		return err
	}
	host.SetUsageObserver(s.usageObserver)
	s.relayHost = host
	return nil
}
