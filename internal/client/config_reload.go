package client

import backend "cursor/internal/backend"

// attachBackendHost 挂上 backend host:记下无法加载的配置,并订阅配置热重载。
// 运行中用户在应用外改了 config.yaml,热重载成功只更新后端内存;不广播的话前端仍拿着旧镜像,
// 下一次界面保存或启动服务会用它覆盖手改内容。显式保存由 SaveUserConfig 自己广播,不经这里。
func (s *ProxyService) attachBackendHost(host *backend.Host) {
	s.backendHost = host
	logUnloadableConfig(host.ConfigHealth())
	host.ConfigManager().SubscribeReload(s.emitUserConfigChanged)
}
