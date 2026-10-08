package client

// ProxyState 定义了当前模块中的 ProxyState 类型。
type ProxyState struct {
	// ListenAddr 保留旧字段兼容前端缓存，实际值等于 proxyListenAddr。
	ListenAddr string `json:"listenAddr"`
	// Running 保留旧字段兼容前端缓存，实际值等于 proxyRunning。
	Running bool `json:"running"`
	// BackendListenAddr 表示嵌入式 backend 监听地址。
	BackendListenAddr string `json:"backendListenAddr"`
	// BackendRunning 表示嵌入式 backend 是否已启动。
	BackendRunning bool `json:"backendRunning"`
	// ProxyListenAddr 表示 MITM 代理监听地址。
	ProxyListenAddr string `json:"proxyListenAddr"`
	// ProxyRunning 表示 MITM 代理是否已启动。
	ProxyRunning bool `json:"proxyRunning"`
	// NetProxySource 表示当前出站网络代理来源：system/env/manual/direct。
	NetProxySource string `json:"netProxySource"`
	// NetProxyActive 表示当前出站网络代理是否启用。
	NetProxyActive bool `json:"netProxyActive"`
	// NetProxyUsingSystem 表示当前出站网络代理是否来自操作系统代理。
	NetProxyUsingSystem bool `json:"netProxyUsingSystem"`
	// NetProxyUsingEnv 表示当前出站网络代理是否来自环境变量。
	NetProxyUsingEnv bool `json:"netProxyUsingEnv"`
	// RelayListenAddr 表示 CLI 客户端中继监听地址。
	RelayListenAddr string `json:"relayListenAddr"`
	// RelayRunning 表示 CLI 客户端中继是否已启动。
	RelayRunning bool `json:"relayRunning"`
	// NetProxyHTTP 表示当前 HTTP 代理地址，已移除凭据。
	NetProxyHTTP string `json:"netProxyHttp"`
	// NetProxyHTTPS 表示当前 HTTPS 代理地址，已移除凭据。
	NetProxyHTTPS string `json:"netProxyHttps"`
	// NetProxyPACIgnored 表示检测到 PAC/自动代理但本轮按直连处理。
	NetProxyPACIgnored bool `json:"netProxyPacIgnored"`
	// NetProxyDescription 表示当前出站网络代理摘要，已移除凭据。
	NetProxyDescription string `json:"netProxyDescription"`
	// LastError 表示当前声明中的 LastError。
	LastError string `json:"lastError"`
	// ConfigDegraded 表示 config.yaml 当前无法加载,内存中沿用上次有效配置(启动期为默认配置)。
	ConfigDegraded bool `json:"configDegraded,omitempty"`
	// ConfigError 是 config.yaml 的加载失败原因。
	ConfigError string `json:"configError,omitempty"`
	// ConfigBackupPath 是无法加载时另存的副本路径。
	ConfigBackupPath string `json:"configBackupPath,omitempty"`
	// ConfigArchivedPath 是显式保存覆盖无法加载的原文前留下的副本路径,保留到进程重启。
	ConfigArchivedPath string `json:"configArchivedPath,omitempty"`
}
