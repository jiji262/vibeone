package client

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	backend "cursor/internal/backend"
	serverconfig "cursor/internal/backend/server/config"
)

// newRestoreTestService 建一个挂着真实 backend host 的 ProxyService,保存走与界面相同的 SaveUserConfig。
func newRestoreTestService(t *testing.T) (*ProxyService, string) {
	t.Helper()
	configPath, dir, store := newTestClientStore(t)
	host, err := backend.NewHost(store, nil)
	if err != nil {
		t.Fatalf("new backend host: %v", err)
	}
	return &ProxyService{
		configPath:          configPath,
		logsRoot:            dir,
		store:               store,
		backendHost:         host,
		clientTakeoverLocks: newClientTakeoverLocks(),
	}, configPath
}

func restoreTestProviders(t *testing.T, names ...string) []serverconfig.ProviderConfig {
	t.Helper()
	providers := make([]serverconfig.ProviderConfig, 0, len(names))
	for _, name := range names {
		providers = append(providers, serverconfig.ProviderConfig{
			DisplayName: name,
			Type:        "anthropic",
			BaseURL:     "https://api.example.com",
			APIKey:      "sk-" + name,
			Models:      []serverconfig.ProviderModelConfig{{ModelID: "claude-" + name, Enabled: true}},
		})
	}
	normalized, err := serverconfig.NormalizeProviderConfigs(providers)
	if err != nil {
		t.Fatalf("normalize providers: %v", err)
	}
	return normalized
}

func saveUserConfigOrFail(t *testing.T, service *ProxyService, mutate func(*UserConfig)) {
	t.Helper()
	cfg, err := service.LoadUserConfig()
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	mutate(&cfg)
	if err := service.SaveUserConfig(cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
}

func readFileOrFail(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func listRestorePointsOrFail(t *testing.T, service *ProxyService) []ConfigRestorePoint {
	t.Helper()
	points, err := service.ListConfigRestorePoints()
	if err != nil {
		t.Fatalf("list restore points: %v", err)
	}
	return points
}

func dirEntryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// TestRestoreConfigRestorePointRoundTripIsByteIdentical 钉住:界面保存删掉渠道后,从恢复点恢复,
// config.yaml 与删除前逐字节一致;恢复前当前配置也留了一个恢复点。
func TestRestoreConfigRestorePointRoundTripIsByteIdentical(t *testing.T) {
	service, configPath := newRestoreTestService(t)
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) { cfg.Providers = restoreTestProviders(t, "alpha", "beta") })
	original := readFileOrFail(t, configPath)
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) { cfg.Providers = cfg.Providers[:1] })
	reduced := readFileOrFail(t, configPath)

	points := listRestorePointsOrFail(t, service)
	if len(points) != 1 || !points[0].Loadable || points[0].ProviderCount != 2 || points[0].CreatedAtUnixMs <= 0 {
		t.Fatalf("删除渠道后应列出 1 个含 2 个渠道的恢复点: %+v", points)
	}
	if err := service.RestoreConfigRestorePoint(points[0].ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got := readFileOrFail(t, configPath); got != original {
		t.Fatalf("恢复后 config.yaml 应与删除前逐字节一致\n got: %s\nwant: %s", got, original)
	}
	if current, _ := service.LoadUserConfig(); len(current.Providers) != 2 {
		t.Fatalf("恢复后内存配置应立即生效: providers=%d", len(current.Providers))
	}
	points = listRestorePointsOrFail(t, service)
	if len(points) != 2 || points[0].ProviderCount != 1 {
		t.Fatalf("恢复前应给当前配置留恢复点: %+v", points)
	}
	if got := readFileOrFail(t, configPath+".bak-"+points[0].ID); got != reduced {
		t.Fatalf("新恢复点应是恢复前的配置")
	}
}

// TestRestoreConfigRestorePointOnlyReplacesProviders 钉住:恢复只换渠道与模型,路由等其他设置保持当前值。
func TestRestoreConfigRestorePointOnlyReplacesProviders(t *testing.T) {
	service, _ := newRestoreTestService(t)
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) { cfg.Providers = restoreTestProviders(t, "alpha", "beta") })
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) {
		cfg.Providers = cfg.Providers[:1]
		cfg.Routing.Mode = "upstream"
	})
	points := listRestorePointsOrFail(t, service)
	if err := service.RestoreConfigRestorePoint(points[0].ID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	current, _ := service.LoadUserConfig()
	if len(current.Providers) != 2 || current.Routing.Mode != "upstream" {
		t.Fatalf("应只恢复渠道: providers=%d routing=%q", len(current.Providers), current.Routing.Mode)
	}
}

// futureRestorePoint 模拟更新版本写出的恢复点:凭据来源是本版本不认识的取值。
const futureRestorePoint = `providers:
  - displayName: Future
    type: openai
    baseURL: https://api.example.com/v1
    apiKey: sk-future
    credentialSource: future-source
    models:
      - modelID: gpt-future
        displayName: gpt-future
        enabled: true
`

// TestRestoreRejectsUnloadableRestorePointWithoutWriting 钉住:来自更新版本的恢复点列为不可恢复,恢复被拒且零写入。
func TestRestoreRejectsUnloadableRestorePointWithoutWriting(t *testing.T) {
	service, configPath := newRestoreTestService(t)
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) { cfg.Providers = restoreTestProviders(t, "alpha") })
	const id = "1000000000000000000"
	if err := os.WriteFile(configPath+".bak-"+id, []byte(futureRestorePoint), 0o600); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before := readFileOrFail(t, configPath)
	namesBefore := dirEntryNames(t, filepath.Dir(configPath))

	if points := listRestorePointsOrFail(t, service); len(points) != 1 || points[0].Loadable {
		t.Fatalf("更新版本的恢复点应标成不可恢复: %+v", points)
	}
	if err := service.RestoreConfigRestorePoint(id); err == nil {
		t.Fatalf("更新版本的恢复点应被拒绝")
	}
	if readFileOrFail(t, configPath) != before || !slices.Equal(dirEntryNames(t, filepath.Dir(configPath)), namesBefore) {
		t.Fatalf("拒绝时不应有任何写入")
	}
}

// TestRestoreRejectsConflictWithEnabledClientWithoutWriting 钉住:恢复后启用中的客户端会指向不存在的渠道时,
// 拒绝恢复且零写入,不改客户端接管设置。
func TestRestoreRejectsConflictWithEnabledClientWithoutWriting(t *testing.T) {
	service, configPath := newRestoreTestService(t)
	providers := restoreTestProviders(t, "alpha", "beta")
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) { cfg.Providers = providers[:1] })
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) {
		cfg.Providers = providers[1:]
		cfg.Clients = map[string]serverconfig.ClientBindingConfig{
			serverconfig.ClientClaudeCode: {Enabled: true, PrimaryProviderID: providers[1].ID},
		}
	})
	points := listRestorePointsOrFail(t, service)
	if len(points) != 1 {
		t.Fatalf("夹具前提:删除 alpha 应留 1 个恢复点: %+v", points)
	}
	before := readFileOrFail(t, configPath)
	namesBefore := dirEntryNames(t, filepath.Dir(configPath))
	if err := service.RestoreConfigRestorePoint(points[0].ID); err == nil {
		t.Fatalf("恢复后客户端绑定悬空,应被拒绝")
	}
	if readFileOrFail(t, configPath) != before || !slices.Equal(dirEntryNames(t, filepath.Dir(configPath)), namesBefore) {
		t.Fatalf("拒绝时不应有任何写入")
	}
}

// TestListConfigRestorePointsWithoutStore 钉住:没有配置存储时返回空列表而不是 nil(前端按数组渲染)。
func TestListConfigRestorePointsWithoutStore(t *testing.T) {
	points, err := (&ProxyService{}).ListConfigRestorePoints()
	if err != nil || points == nil || len(points) != 0 {
		t.Fatalf("应返回空列表: %#v %v", points, err)
	}
}

// TestSaveUserConfigWithoutBackendHostLeavesRestorePoint 钉住:backend host 建不出来时的兜底保存同样是显式保存,
// 删除渠道前留恢复点。
func TestSaveUserConfigWithoutBackendHostLeavesRestorePoint(t *testing.T) {
	configPath, dir, store := newTestClientStore(t)
	service := &ProxyService{configPath: configPath, logsRoot: dir, store: store, clientTakeoverLocks: newClientTakeoverLocks()}
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) { cfg.Providers = restoreTestProviders(t, "alpha", "beta") })
	saveUserConfigOrFail(t, service, func(cfg *UserConfig) { cfg.Providers = cfg.Providers[:1] })
	if points := listRestorePointsOrFail(t, service); len(points) != 1 {
		t.Fatalf("兜底保存删除渠道应留恢复点: %+v", points)
	}
}
