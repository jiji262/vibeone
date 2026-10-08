package config

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	legacyruntime "cursor/internal/runtime"
)

const configHotReloadMinInterval = 500 * time.Millisecond

type Manager struct {
	store       *Store
	current     atomic.Pointer[Config]
	listenersMu sync.RWMutex
	listeners   []func(Config)
	// reloadListeners 只在热重载成功加载时回调,同受 listenersMu 保护。
	reloadListeners []func(Config)
	reloadMu        sync.Mutex
	snapshot        fileSnapshot
	lastReload      time.Time
	reloadError     string
	// health 与 failedSnapshot 受 reloadMu 保护;failedSnapshot 是最近一次无法加载的文件快照。
	health         ConfigHealth
	failedSnapshot fileSnapshot
}

func NewManager(ctx context.Context, store *Store) (*Manager, error) {
	if store == nil {
		return nil, fmt.Errorf("config store is required")
	}
	cfg, err := store.Load(ctx)
	manager := &Manager{
		store:    store,
		snapshot: store.snapshot(),
	}
	if err != nil {
		var corrupt *CorruptConfigError
		if !errors.As(err, &corrupt) {
			return nil, err
		}
		// 启动期无法加载:以默认配置运行并标记降级态,原文件留给用户修正后热重载。
		log.Printf("config unloadable at startup, running with defaults path=%s error=%v", store.Path(), err)
		manager.reloadError = err.Error()
		manager.markDegradedLocked(manager.snapshot, corrupt)
	}
	manager.setCurrent(cfg)
	return manager, nil
}

func (manager *Manager) Current() Config {
	if manager == nil {
		return DefaultConfig()
	}
	manager.reloadIfChanged(context.Background())
	return manager.currentConfig()
}

func (manager *Manager) currentConfig() Config {
	if manager == nil {
		return DefaultConfig()
	}
	if current := manager.current.Load(); current != nil {
		return *current
	}
	return DefaultConfig()
}

func (manager *Manager) Load(ctx context.Context) (Config, error) {
	if manager == nil {
		return DefaultConfig(), nil
	}
	manager.reloadIfChanged(ctx)
	return manager.currentConfig(), nil
}

// Save 是用户显式保存:删除渠道或改动其凭据前先留恢复点。后台写入不经过这里。
func (manager *Manager) Save(ctx context.Context, cfg Config) (Config, error) {
	if manager == nil || manager.store == nil {
		return Config{}, fmt.Errorf("config manager is not initialized")
	}
	archived, err := manager.archiveBeforeOverwrite()
	if err != nil {
		return Config{}, err
	}
	normalized, err := manager.store.SaveWithRestorePoint(ctx, cfg)
	if err != nil {
		return Config{}, err
	}
	// 切换内存配置与 snapshot/降级态在同一临界区:锁外切换会被降级态只改内存的写入方用旧快照覆盖。
	manager.reloadMu.Lock()
	manager.commitSavedLocked(normalized)
	if archived != "" {
		// 本次保存覆盖了无法加载的原文:记下副本路径,界面据此告诉用户原文去了哪。
		manager.health.ArchivedPath = archived
	}
	manager.reloadMu.Unlock()
	manager.notify(normalized)
	return normalized, nil
}

// commitSavedLocked 在写盘成功后切换内存配置,并把 snapshot 与降级态对齐到刚写出的文件。
func (manager *Manager) commitSavedLocked(normalized Config) {
	manager.setCurrent(normalized)
	manager.snapshot = manager.store.snapshot()
	manager.lastReload = time.Now()
	manager.reloadError = ""
	manager.clearDegradedLocked()
}

func (manager *Manager) LastAgentModelHash() string {
	if manager == nil {
		return ""
	}
	return strings.TrimSpace(manager.Current().LastAgentModelHash)
}

func (manager *Manager) SaveLastAgentModelHash(ctx context.Context, value string) error {
	if manager == nil {
		return fmt.Errorf("config manager is not initialized")
	}
	normalizedValue := strings.TrimSpace(value)
	current := manager.Current()
	if strings.TrimSpace(current.LastAgentModelHash) == normalizedValue {
		return nil
	}
	setHash := func(cfg *Config) { cfg.LastAgentModelHash = normalizedValue }
	// 降级态下磁盘上是用户正在修的文件:后台写入只改内存,不覆盖它。
	if manager.updateCurrentIfDegraded(setHash) {
		return nil
	}
	return manager.saveBackground(ctx, setHash)
}

// saveBackground 是后台写入,不留恢复点:它不是用户的改动,留了只会把恢复点挤满。
// 节流窗口内文件刚被写坏、热重载还没发现时 Store.Save 拒写,这里照热重载失败处理:进入降级态、只改内存。
// 取内存配置、写盘、记失败与切换内存都持 reloadMu:锁外进行会与热重载交错,
// 用旧快照覆盖刚加载的配置,或把刚修好的文件误记成降级。mutate 持锁执行,不得回调 Manager 的方法。
func (manager *Manager) saveBackground(ctx context.Context, mutate func(*Config)) error {
	manager.reloadMu.Lock()
	next := manager.currentConfig()
	mutate(&next)
	// 先 stat 再读:之后文件再变,快照必然不同,下个周期照常重新加载。
	probed := manager.store.snapshot()
	normalized, err := manager.store.Save(ctx, next)
	var corrupt *CorruptConfigError
	if errors.As(err, &corrupt) {
		manager.recordReloadFailureLocked(probed, err)
		manager.setCurrent(next)
		manager.reloadMu.Unlock()
		return nil
	}
	if err != nil {
		manager.reloadMu.Unlock()
		return err
	}
	manager.commitSavedLocked(normalized)
	manager.reloadMu.Unlock()
	manager.notify(normalized)
	return nil
}

func (manager *Manager) ProviderStreamIdleTimeout(ctx context.Context) time.Duration {
	if manager == nil {
		return time.Duration(DefaultProviderStreamIdleTimeoutSeconds) * time.Second
	}
	manager.reloadIfChanged(ctx)
	seconds := normalizeProviderStreamIdleTimeout(manager.currentConfig().ProviderStreamIdleTimeout)
	return time.Duration(seconds) * time.Second
}

func (manager *Manager) IsObservabilityLogEnabled(ctx context.Context) bool {
	if manager == nil {
		return false
	}
	manager.reloadIfChanged(ctx)
	return manager.currentConfig().Log
}

func (manager *Manager) Subscribe(listener func(Config)) func() {
	if manager == nil || listener == nil {
		return func() {}
	}
	return manager.addListener(&manager.listeners, listener)
}

func (manager *Manager) LegacyRuntimeSnapshot(_ context.Context) (legacyruntime.RuntimeConfigSnapshot, error) {
	cfg := manager.Current()
	adapters := make([]legacyruntime.ModelAdapterConfig, 0, len(cfg.ModelAdapters))
	for _, item := range cfg.ModelAdapters {
		adapters = append(adapters, legacyruntime.ModelAdapterConfig{
			ID:                          item.ID,
			DisplayName:                 item.DisplayName,
			Type:                        item.Type,
			BaseURL:                     item.BaseURL,
			APIKey:                      item.APIKey,
			CredentialSource:            item.CredentialSource,
			TooltipData:                 item.TooltipData,
			ModelID:                     item.ModelID,
			ReasoningEffort:             item.ReasoningEffort,
			OpenAIEndpoint:              item.OpenAIEndpoint,
			OpenAIExtraParamsEnabled:    item.OpenAIExtraParamsEnabled,
			OpenAIExtraParamsJSON:       item.OpenAIExtraParamsJSON,
			CustomHeadersEnabled:        item.CustomHeadersEnabled,
			CustomHeadersJSON:           item.CustomHeadersJSON,
			AnthropicExtraParamsEnabled: item.AnthropicExtraParamsEnabled,
			AnthropicExtraParamsJSON:    item.AnthropicExtraParamsJSON,
			ContextWindowTokens:         item.ContextWindowTokens,
			MaxCompletionTokens:         item.MaxCompletionTokens,
			AnthropicMaxTokens:          item.AnthropicMaxTokens,
			AnthropicThinkingEffort:     item.AnthropicThinkingEffort,
			ThinkingBudgetTokens:        item.ThinkingBudgetTokens,
		})
	}
	return legacyruntime.RuntimeConfigSnapshot{
		ObservabilityLogEnabled:   cfg.Log,
		ProviderStreamIdleTimeout: cfg.ProviderStreamIdleTimeout,
		ModelAdapters:             adapters,
		LastAgentModelHash:        cfg.LastAgentModelHash,
	}, nil
}

func (manager *Manager) RouteMode(hasUpstreamURL bool) string {
	if !hasUpstreamURL {
		return DefaultRoutingMode
	}
	if manager == nil {
		return DefaultRoutingMode
	}
	mode := normalizeRoutingMode(manager.Current().Routing.Mode)
	if mode == "" {
		return DefaultRoutingMode
	}
	return mode
}

func (manager *Manager) setCurrent(cfg Config) {
	next := cfg
	manager.current.Store(&next)
}

func (manager *Manager) reloadIfChanged(ctx context.Context) {
	if manager == nil || manager.store == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	now := time.Now()
	manager.reloadMu.Lock()
	if !manager.lastReload.IsZero() && now.Sub(manager.lastReload) < configHotReloadMinInterval {
		manager.reloadMu.Unlock()
		return
	}
	manager.lastReload = now
	nextSnapshot := manager.store.snapshot()
	if nextSnapshot == manager.snapshot || manager.isKnownFailureLocked(nextSnapshot) {
		manager.reloadMu.Unlock()
		return
	}
	cfg, err := manager.store.Load(ctx)
	if err != nil {
		manager.recordReloadFailureLocked(nextSnapshot, err)
		manager.reloadMu.Unlock()
		return
	}
	manager.snapshot = nextSnapshot
	manager.reloadError = ""
	manager.clearDegradedLocked()
	manager.setCurrent(cfg)
	manager.reloadMu.Unlock()
	manager.notify(cfg)
	manager.notifyReload(cfg)
}

func (manager *Manager) notify(cfg Config) {
	callListeners(manager.copyListeners(&manager.listeners), cfg)
}
