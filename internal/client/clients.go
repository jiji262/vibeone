package client

import (
	"errors"
	"fmt"
	"strings"

	serverconfig "cursor/internal/backend/server/config"
	clientsengine "cursor/internal/clients"
)

// ClientTakeoverState / ClientProviderDraft 是暴露给前端的接管状态与收录草稿 DTO。
type ClientTakeoverState = clientsengine.State

// ClientProviderDraft 是「收录现有配置」的只读草稿。
type ClientProviderDraft = clientsengine.ProviderDraft

// managedClientIDs 是接管体系支持的客户端固定清单。
func managedClientIDs() []string {
	return []string{serverconfig.ClientClaudeCode, serverconfig.ClientCodex}
}

// relayClientBaseURL 返回客户端配置里应写入的中继根地址:
// relay 运行中取实际监听地址(端口 0 时才与配置不同),否则回退配置值,
// 保证未启动服务时探测/预览也能算出期望值。
func (s *ProxyService) relayClientBaseURL() string {
	if s != nil && s.relayHost != nil && s.relayHost.IsRunning() {
		return s.relayHost.BaseURL()
	}
	cfg, err := s.LoadUserConfig()
	if err != nil || strings.TrimSpace(cfg.RelayListenAddr) == "" {
		return "http://" + serverconfig.DefaultRelayListenAddr
	}
	return "http://" + cfg.RelayListenAddr
}

// ListClientStates 返回全部受管客户端的探测状态(「客户端接入」列表页数据源)。
// manifest 损坏不会让本方法整体失败:Detect 把它降级为 State.SnapshotBroken,
// 列表页保持可用,由前端在该客户端卡片上提示手工恢复。
func (s *ProxyService) ListClientStates() ([]ClientTakeoverState, error) {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return nil, err
	}
	base := s.relayClientBaseURL()
	states := make([]ClientTakeoverState, 0, 2)
	for _, clientID := range managedClientIDs() {
		state, detectErr := clientsengine.Detect(clientID, cfg.Clients[clientID], base)
		if detectErr != nil {
			return nil, detectErr
		}
		states = append(states, state)
	}
	return states, nil
}

// ApplyClientTakeover 对单个客户端执行接管写盘。要求绑定已启用:
// 开关状态是权威配置,先 SaveUserConfig 再调本方法,写盘失败开关仍为开、
// 状态以 Drift 呈现,用户可重试或停用。
func (s *ProxyService) ApplyClientTakeover(clientID string) (ClientTakeoverState, error) {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return ClientTakeoverState{}, err
	}
	binding, ok := cfg.Clients[clientID]
	if !ok || !binding.Enabled {
		return ClientTakeoverState{}, fmt.Errorf("客户端 %s 未启用接管,请先保存启用状态", clientID)
	}
	base := s.relayClientBaseURL()
	unlock := s.clientTakeoverLocks.lock(clientID)
	err = s.composeClientMutation(clientID, func() error {
		return clientsengine.Apply(clientID, binding, base)
	})
	unlock()
	if err != nil {
		return ClientTakeoverState{}, err
	}
	return clientsengine.Detect(clientID, binding, base)
}

// RestoreClientTakeover 恢复本次接管前的快照并停用绑定,按默认策略保留接管期间的外部修改
// (与停服恢复同一结论)。顺序刻意为「先关持久化开关,再写 live」:若中途崩溃,下次启动的幂等重放
// 不会把已恢复的配置又接管回去(对齐外部配置管理工具的恢复顺序)。没有快照可恢复时
// (停服后再点停用)也必须先落盘开关,no-op 只替换写 live 那一段。
func (s *ProxyService) RestoreClientTakeover(clientID string) (ClientTakeoverState, error) {
	return s.restoreClientTakeover(clientID, clientsengine.RestoreKeepExternal)
}

// RestoreClientTakeoverWithPolicy 同 RestoreClientTakeover,policy 决定接管期间被外部改过的受管项
// 保留(keep-external,空串同此)还是换回接管前的值(snapshot)。未知策略在改动任何东西之前拒绝。
func (s *ProxyService) RestoreClientTakeoverWithPolicy(clientID string, policy string) (ClientTakeoverState, error) {
	parsed, err := clientsengine.ParseRestorePolicy(policy)
	if err != nil {
		return ClientTakeoverState{}, err
	}
	return s.restoreClientTakeover(clientID, parsed)
}

func (s *ProxyService) restoreClientTakeover(clientID string, policy clientsengine.RestorePolicy) (ClientTakeoverState, error) {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return ClientTakeoverState{}, err
	}
	binding, ok := cfg.Clients[clientID]
	if ok && binding.Enabled {
		binding.Enabled = false
		cfg.Clients[clientID] = binding
		if err := s.SaveUserConfig(cfg); err != nil {
			return ClientTakeoverState{}, err
		}
	}
	unlock := s.clientTakeoverLocks.lock(clientID)
	summary, err := s.restoreClientLocked(clientID, policy, restoreCauseDisable)
	unlock()
	if err != nil {
		return ClientTakeoverState{}, err
	}
	state, err := clientsengine.Detect(clientID, binding, s.relayClientBaseURL())
	if err != nil {
		return state, err
	}
	state.LastRestore = summary
	return state, nil
}

// PreviewClientRestore 预演「停用接管」按默认策略会保留下来的外部修改(只读,不写任何文件),
// 前端据此决定是否给出三选一。没有快照可恢复时为空。
func (s *ProxyService) PreviewClientRestore(clientID string) ([]string, error) {
	return clientsengine.RestoreConflicts(clientID)
}

// DetectClientDrift 重新探测单个客户端状态(「检测并修复」入口的检测半边;
// 修复半边即 ApplyClientTakeover 重放或 RestoreClientTakeover 恢复)。
func (s *ProxyService) DetectClientDrift(clientID string) (ClientTakeoverState, error) {
	cfg, err := s.LoadUserConfig()
	if err != nil {
		return ClientTakeoverState{}, err
	}
	return clientsengine.Detect(clientID, cfg.Clients[clientID], s.relayClientBaseURL())
}

// ImportClientProviderDraft 读取客户端 live 配置里的第三方渠道供收录(只读不写)。
func (s *ProxyService) ImportClientProviderDraft(clientID string) (ClientProviderDraft, error) {
	return clientsengine.ImportExisting(clientID)
}

// applyEnabledClients 对所有启用绑定的客户端重新 apply。
// 幂等,兼作崩溃残留自愈(spec §4.5-1);单客户端失败不阻断其余客户端。
func (s *ProxyService) applyEnabledClients(cfg serverconfig.Config) error {
	var finalErr error
	base := s.relayClientBaseURL()
	for _, clientID := range managedClientIDs() {
		binding, ok := cfg.Clients[clientID]
		if !ok || !binding.Enabled {
			continue
		}
		unlock := s.clientTakeoverLocks.lock(clientID)
		err := s.composeClientMutation(clientID, func() error {
			return clientsengine.Apply(clientID, binding, base)
		})
		unlock()
		if err != nil {
			finalErr = errors.Join(finalErr, fmt.Errorf("接管 %s 失败: %w", clientID, err))
		}
	}
	return finalErr
}

// restoreCapturedClients 恢复所有「已启用且已捕获快照」的客户端,成功后丢弃快照。
// 从未接管过(无快照)的跳过;不翻动 Enabled 开关——停止服务只是临时恢复,
// 下次启动仍按开关重新接管,「停用接管」语义由 RestoreClientTakeover 承担。
// 按默认策略恢复,每个客户端只在 app.log 记一行带 cause 的摘要,不弹窗。
func (s *ProxyService) restoreCapturedClients(cfg serverconfig.Config, cause string) error {
	var finalErr error
	for _, clientID := range managedClientIDs() {
		binding, ok := cfg.Clients[clientID]
		if !ok || !binding.Enabled {
			continue
		}
		captured, _, err := clientSnapshotInfo(clientID)
		if err != nil {
			finalErr = errors.Join(finalErr, err)
			continue
		}
		if !captured {
			continue
		}
		unlock := s.clientTakeoverLocks.lock(clientID)
		err = s.restoreCapturedSnapshotLocked(clientID, cause)
		unlock()
		if err != nil {
			finalErr = errors.Join(finalErr, fmt.Errorf("恢复 %s 失败: %w", clientID, err))
		}
	}
	return finalErr
}
