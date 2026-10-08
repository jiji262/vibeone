package config

import (
	"context"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

// configRecorder 记下每次回调收到的配置;回调都在触发方的 goroutine 里同步执行。
type configRecorder struct {
	calls []Config
}

func (recorder *configRecorder) record(cfg Config) {
	recorder.calls = append(recorder.calls, cfg)
}

func (recorder *configRecorder) lastProviderName(t *testing.T) string {
	t.Helper()
	if len(recorder.calls) == 0 {
		t.Fatalf("还没有任何回调")
	}
	last := recorder.calls[len(recorder.calls)-1]
	if len(last.Providers) != 1 {
		t.Fatalf("回调里的配置应含 1 个 Provider,实际 %d", len(last.Providers))
	}
	return last.Providers[0].DisplayName
}

// writeExternalEdit 模拟用户在应用外手改 config.yaml:写入完整归一化后的内容,
// 避免 Load 因缺键再写回一次、下个周期被当成又一次外部改动。
func writeExternalEdit(t *testing.T, path, providerName string) {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Providers = []ProviderConfig{{
		DisplayName: providerName,
		Type:        "openai",
		BaseURL:     "https://api.example.com/v1",
		APIKey:      "sk-edit",
		Models:      []ProviderModelConfig{{ModelID: "gpt-edit", DisplayName: "gpt-edit", Enabled: true}},
	}}
	normalized, err := NormalizeConfig(cfg)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	data, err := yaml.Marshal(normalized)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	writeConfigFile(t, path, string(data))
}

// reloadNow 越过节流立即检查一次文件变化。
func reloadNow(manager *Manager) {
	forceReload(manager)
	_ = manager.Current()
}

func saveProviderNamed(t *testing.T, manager *Manager, name string) {
	t.Helper()
	cfg := manager.Current()
	cfg.Providers[0].DisplayName = name
	if _, err := manager.Save(context.Background(), cfg); err != nil {
		t.Fatalf("save: %v", err)
	}
}

// TestSubscribeReloadSkipsSaveAndBackgroundWrite 钉住:显式保存与后台写入不触发热重载订阅,
// 之后文件没被外部改动,再检查也不触发。
func TestSubscribeReloadSkipsSaveAndBackgroundWrite(t *testing.T) {
	manager := newManagerAt(t, filepath.Join(t.TempDir(), "config.yaml"), healthTestProviderYAML)
	reloads := &configRecorder{}
	manager.SubscribeReload(reloads.record)
	saveProviderNamed(t, manager, "Saved")
	if err := manager.SaveLastAgentModelHash(context.Background(), "hash-1"); err != nil {
		t.Fatalf("background write: %v", err)
	}
	reloadNow(manager)
	if len(reloads.calls) != 0 {
		t.Fatalf("显式保存与后台写入不应触发热重载订阅,实际 %d 次", len(reloads.calls))
	}
}

// TestSubscribeReloadFiresOnceOnExternalEdit 钉住:外部改动成功加载时回调一次并带上新配置;
// 文件没再变时不重复;写坏的文件加载失败不回调;修好后恢复加载算一次。
func TestSubscribeReloadFiresOnceOnExternalEdit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	manager := newManagerAt(t, path, healthTestProviderYAML)
	reloads := &configRecorder{}
	manager.SubscribeReload(reloads.record)
	writeExternalEdit(t, path, "HandEdited")
	reloadNow(manager)
	reloadNow(manager)
	if len(reloads.calls) != 1 || reloads.lastProviderName(t) != "HandEdited" {
		t.Fatalf("外部改动应回调恰好一次并带上手改内容,实际 %d 次", len(reloads.calls))
	}
	writeConfigFile(t, path, "providers: [oops\n")
	reloadNow(manager)
	if len(reloads.calls) != 1 {
		t.Fatalf("加载失败不应回调,实际 %d 次", len(reloads.calls))
	}
	writeExternalEdit(t, path, "Repaired")
	reloadNow(manager)
	if len(reloads.calls) != 2 || reloads.lastProviderName(t) != "Repaired" {
		t.Fatalf("修好后恢复加载应回调一次,实际 %d 次", len(reloads.calls))
	}
}

// TestSubscribeReloadUnsubscribeStopsCallbacks 钉住:取消订阅后不再回调,且不影响其他订阅。
func TestSubscribeReloadUnsubscribeStopsCallbacks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	manager := newManagerAt(t, path, healthTestProviderYAML)
	dropped, kept := &configRecorder{}, &configRecorder{}
	unsubscribe := manager.SubscribeReload(dropped.record)
	manager.SubscribeReload(kept.record)
	unsubscribe()
	writeExternalEdit(t, path, "HandEdited")
	reloadNow(manager)
	if len(dropped.calls) != 0 || len(kept.calls) != 1 {
		t.Fatalf("取消的订阅应不再回调、其余照常: dropped=%d kept=%d", len(dropped.calls), len(kept.calls))
	}
}

// TestSubscribeStillFiresOnEveryConfigChange 钉住旧行为:Subscribe 在显式保存、后台写入、热重载时都回调,
// 取消后不再回调。
func TestSubscribeStillFiresOnEveryConfigChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	manager := newManagerAt(t, path, healthTestProviderYAML)
	all := &configRecorder{}
	unsubscribe := manager.Subscribe(all.record)
	saveProviderNamed(t, manager, "Saved")
	if err := manager.SaveLastAgentModelHash(context.Background(), "hash-1"); err != nil {
		t.Fatalf("background write: %v", err)
	}
	writeExternalEdit(t, path, "HandEdited")
	reloadNow(manager)
	if len(all.calls) != 3 || all.lastProviderName(t) != "HandEdited" {
		t.Fatalf("Subscribe 应在保存、后台写入、热重载各回调一次,实际 %d 次", len(all.calls))
	}
	unsubscribe()
	writeExternalEdit(t, path, "Again")
	reloadNow(manager)
	if len(all.calls) != 3 {
		t.Fatalf("取消订阅后不应再回调,实际 %d 次", len(all.calls))
	}
}
