package config

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// restoreTestProvider 是能通过 NormalizeConfig 的最小 Provider;name 决定显示名与模型 ID。
func restoreTestProvider(name, apiKey string) ProviderConfig {
	return ProviderConfig{
		DisplayName: name,
		Type:        "openai",
		BaseURL:     "https://api.example.com/v1",
		APIKey:      apiKey,
		Models:      []ProviderModelConfig{{ModelID: "gpt-" + name, DisplayName: "gpt-" + name, Enabled: true}},
	}
}

// newRestoreTestManager 用 Store.Save 落一份含两个 Provider 的配置,再建 Manager。
func newRestoreTestManager(t *testing.T) (*Manager, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{restoreTestProvider("alpha", "sk-alpha"), restoreTestProvider("beta", "sk-beta")}
	if _, err := NewStore(path, "").Save(context.Background(), cfg); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	manager, err := NewManager(context.Background(), NewStore(path, ""))
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	return manager, path
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// restorePointPaths 返回 config.yaml 旁边形如 .bak-<19 位数字> 的恢复点,按文件名升序。
func restorePointPaths(t *testing.T, path string) []string {
	t.Helper()
	matches, err := filepath.Glob(path + ".bak-" + "[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	slices.Sort(matches)
	return matches
}

func dirNames(t *testing.T, dir string) []string {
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

func saveExplicit(t *testing.T, manager *Manager, cfg Config) {
	t.Helper()
	if _, err := manager.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
}

// TestExplicitSaveDeletingProviderLeavesRestorePoint 钉住:显式保存删掉渠道前,旧文件逐字节留成 0600 的恢复点。
func TestExplicitSaveDeletingProviderLeavesRestorePoint(t *testing.T) {
	manager, path := newRestoreTestManager(t)
	before := readBytes(t, path)
	cfg := manager.Current()
	cfg.Providers = cfg.Providers[:1]
	saveExplicit(t, manager, cfg)

	points := restorePointPaths(t, path)
	if len(points) != 1 {
		t.Fatalf("删除渠道应留 1 个恢复点,实际 %v", points)
	}
	if got := readBytes(t, points[0]); string(got) != string(before) {
		t.Fatalf("恢复点应与覆盖前的 config.yaml 逐字节一致")
	}
	assertOwnerOnly(t, points[0])
}

// TestExplicitSaveChangingCredentialsLeavesRestorePoint 钉住:改 apiKey、baseURL、凭据来源、自定义请求头都算破坏性改动。
func TestExplicitSaveChangingCredentialsLeavesRestorePoint(t *testing.T) {
	cases := map[string]func(*ProviderConfig){
		"apiKey":           func(provider *ProviderConfig) { provider.APIKey = "sk-rotated" },
		"baseURL":          func(provider *ProviderConfig) { provider.BaseURL = "https://other.example.com/v1" },
		"credentialSource": func(provider *ProviderConfig) { provider.CredentialSource = CredentialSourceLocalCodex },
		"customHeaders": func(provider *ProviderConfig) {
			provider.CustomHeadersEnabled = true
			provider.CustomHeadersJSON = `{"X-Token":"tok-new"}`
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			manager, path := newRestoreTestManager(t)
			cfg := manager.Current()
			mutate(&cfg.Providers[0])
			saveExplicit(t, manager, cfg)
			if points := restorePointPaths(t, path); len(points) != 1 {
				t.Fatalf("改动 %s 应留 1 个恢复点,实际 %v", name, points)
			}
		})
	}
}

// TestNonDestructiveSaveKeepsOldBehavior 是旧行为钉子:新增渠道、改名、改模型、改路由都不留恢复点,
// 目录里只有 config.yaml,且写出的字节与 Store.Save 完全相同。
func TestNonDestructiveSaveKeepsOldBehavior(t *testing.T) {
	cases := map[string]func(*Config){
		"addProvider": func(cfg *Config) {
			cfg.Providers = append(cfg.Providers, restoreTestProvider("gamma", "sk-gamma"))
		},
		"rename":    func(cfg *Config) { cfg.Providers[0].DisplayName = "alpha-renamed" },
		"editModel": func(cfg *Config) { cfg.Providers[1].Models[0].DisplayName = "beta-model" },
		"routing":   func(cfg *Config) { cfg.Routing.Mode = "upstream" },
		"unchanged": func(*Config) {},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			manager, path := newRestoreTestManager(t)
			cfg := manager.Current()
			mutate(&cfg)
			saveExplicit(t, manager, cfg)
			if names := dirNames(t, filepath.Dir(path)); !slices.Equal(names, []string{"config.yaml"}) {
				t.Fatalf("非破坏性保存不应留任何旁路文件: %v", names)
			}
			referencePath := filepath.Join(t.TempDir(), "config.yaml")
			if _, err := NewStore(referencePath, "").Save(context.Background(), cfg); err != nil {
				t.Fatalf("reference save: %v", err)
			}
			if string(readBytes(t, path)) != string(readBytes(t, referencePath)) {
				t.Fatalf("显式保存写出的 config.yaml 与 Store.Save 不一致")
			}
		})
	}
}

// TestSaveLastAgentModelHashNeverLeavesRestorePoint 钉住:后台写入不留恢复点。夹具里磁盘上多了一个
// 热重载还没发现的渠道,同样的写入走显式保存会被判成「删除渠道」——后台写入照样不留。
func TestSaveLastAgentModelHashNeverLeavesRestorePoint(t *testing.T) {
	manager, path := newRestoreTestManager(t)
	external := manager.Current()
	external.Providers = append(external.Providers, restoreTestProvider("gamma", "sk-gamma"))
	if _, err := NewStore(path, "").Save(context.Background(), external); err != nil {
		t.Fatalf("external edit: %v", err)
	}
	holdReloadThrottle(manager)
	if err := manager.SaveLastAgentModelHash(context.Background(), "hash-1"); err != nil {
		t.Fatalf("save hash: %v", err)
	}
	if points := restorePointPaths(t, path); len(points) != 0 {
		t.Fatalf("后台写入不应留恢复点: %v", points)
	}

	// 对照:同一夹具下显式保存会留恢复点,证明上面不是因为判据没命中才没留。
	if _, err := NewStore(path, "").Save(context.Background(), external); err != nil {
		t.Fatalf("external edit again: %v", err)
	}
	holdReloadThrottle(manager)
	saveExplicit(t, manager, manager.currentConfig())
	if points := restorePointPaths(t, path); len(points) != 1 {
		t.Fatalf("同一夹具下显式保存应留恢复点: %v", points)
	}
}

// TestSaveLastAgentModelHashOverUnloadableFileLeavesNoRestorePoint 钉住:节流窗口内文件刚被写坏时,
// 后台写入只按 C23 留 .corrupt- 副本,不留恢复点。
func TestSaveLastAgentModelHashOverUnloadableFileLeavesNoRestorePoint(t *testing.T) {
	manager, path := newRestoreTestManager(t)
	writeConfigFile(t, path, "providers: [oops\n")
	holdReloadThrottle(manager)
	if err := manager.SaveLastAgentModelHash(context.Background(), "hash-1"); err != nil {
		t.Fatalf("save hash: %v", err)
	}
	if points := restorePointPaths(t, path); len(points) != 0 {
		t.Fatalf("后台写入不应留恢复点: %v", points)
	}
}

// TestExplicitSaveOverUnloadableFileAlwaysLeavesRestorePoint 钉住:旧文件无法解析时算不出是否破坏性,无条件留恢复点。
func TestExplicitSaveOverUnloadableFileAlwaysLeavesRestorePoint(t *testing.T) {
	manager, path := newRestoreTestManager(t)
	broken := "providers: [oops\n"
	writeConfigFile(t, path, broken)
	holdReloadThrottle(manager)
	saveExplicit(t, manager, manager.currentConfig())
	points := restorePointPaths(t, path)
	if len(points) != 1 || string(readBytes(t, points[0])) != broken {
		t.Fatalf("无法解析的旧文件应原样留成恢复点: %v", points)
	}
}

// seedRestorePoint 以指定的 19 位纳秒时间戳写一个恢复点。
func seedRestorePoint(t *testing.T, path string, stamp int64, body string) string {
	t.Helper()
	pointPath := fmt.Sprintf("%s.bak-%d", path, stamp)
	if err := os.WriteFile(pointPath, []byte(body), 0o600); err != nil {
		t.Fatalf("seed restore point: %v", err)
	}
	return pointPath
}

// restoreTestBaseStamp 是夹具用的最早时间戳(2001 年,19 位),之后逐个加 1。
const restoreTestBaseStamp = int64(1_000_000_000_000_000_000)

// TestRestorePointsCappedAtTenAndSkipUserFiles 钉住:恢复点最多 10 份,删最旧的;用户自己留的 .bak-* 不碰。
func TestRestorePointsCappedAtTenAndSkipUserFiles(t *testing.T) {
	manager, path := newRestoreTestManager(t)
	seeded := make([]string, 0, maxRestorePoints)
	for index := range maxRestorePoints {
		seeded = append(seeded, seedRestorePoint(t, path, restoreTestBaseStamp+int64(index), fmt.Sprintf("old-%d\n", index)))
	}
	userFiles := []string{path + ".bak-mine", path + ".bak-20240101"}
	for _, userFile := range userFiles {
		if err := os.WriteFile(userFile, []byte("mine\n"), 0o600); err != nil {
			t.Fatalf("write user file: %v", err)
		}
	}
	before := readBytes(t, path)
	cfg := manager.Current()
	cfg.Providers = cfg.Providers[:1]
	saveExplicit(t, manager, cfg)

	points := restorePointPaths(t, path)
	if len(points) != maxRestorePoints {
		t.Fatalf("应保留 %d 份,实际 %d: %v", maxRestorePoints, len(points), points)
	}
	if slices.Contains(points, seeded[0]) || !slices.Contains(points, seeded[1]) {
		t.Fatalf("应只删最旧的一份: %v", points)
	}
	if string(readBytes(t, points[len(points)-1])) != string(before) {
		t.Fatalf("最新的恢复点应是这次覆盖前的配置")
	}
	for _, userFile := range userFiles {
		if _, err := os.Stat(userFile); err != nil {
			t.Fatalf("用户自己的 %s 被删除: %v", userFile, err)
		}
	}
}

// TestRestorePointsDeduplicateByContent 钉住:同样内容的旧文件只留一份恢复点。
func TestRestorePointsDeduplicateByContent(t *testing.T) {
	manager, path := newRestoreTestManager(t)
	full := manager.Current()
	reduced := manager.Current()
	reduced.Providers = reduced.Providers[:1]
	saveExplicit(t, manager, reduced)
	saveExplicit(t, manager, full)
	saveExplicit(t, manager, reduced)
	if points := restorePointPaths(t, path); len(points) != 1 {
		t.Fatalf("同一份旧配置应只留 1 个恢复点,实际 %v", points)
	}
}
