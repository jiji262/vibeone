package client

import (
	clientsengine "cursor/internal/clients"
	"cursor/internal/logger"
)

// forgetClientSnapshot 是测试缝,生产即 clientsengine.ForgetSnapshot。
var forgetClientSnapshot = clientsengine.ForgetSnapshot

// clientSnapshotInfo 是测试缝,生产即 clientsengine.SnapshotInfo(停服路径的快照预检用它)。
var clientSnapshotInfo = clientsengine.SnapshotInfo

// restoreClientLocked 供「停用接管」使用,调用方持有该客户端的接管锁。
// 没有快照条目时(停服后快照已丢弃):live 没有无歧义的接管证据(占位 key、vibeone- 别名、
// Codex 模板名)即 no-op——用户自己的回环 /claude 地址不算;有证据或读不了才交给引擎的
// 无快照恢复(Claude 只剥我方值,Codex 维持原错误)。
// manifest 读不了时照旧走快照恢复,由引擎给出带手工出路的错误。
func (s *ProxyService) restoreClientLocked(clientID string) error {
	captured, _, err := clientsengine.SnapshotInfo(clientID)
	if err != nil || captured {
		return s.restoreSnapshotLocked(clientID)
	}
	if !clientsengine.LiveMayCarryTakeover(clientID) {
		return nil
	}
	return s.composeClientMutation(clientID, func() error {
		return clientsengine.RestoreWithoutSnapshot(clientID, s.relayClientBaseURL())
	})
}

// restoreCapturedSnapshotLocked 供停服/退出路径使用,调用方持有该客户端的接管锁。锁外的预检
// 可能已过期:并发的「停用接管」可能已恢复并丢弃了快照,锁内再查一次,已无条目即视为已恢复。
// manifest 读不了时照旧走快照恢复,由引擎给出带手工出路的错误。
func (s *ProxyService) restoreCapturedSnapshotLocked(clientID string) error {
	captured, _, err := clientSnapshotInfo(clientID)
	if err != nil || captured {
		return s.restoreSnapshotLocked(clientID)
	}
	return nil
}

// restoreSnapshotLocked 恢复本次会话快照,ComposeExternal 整体成功后在同一把客户端锁内丢弃快照,
// 下次接管重新捕获。不能放进回调:overlay 收尾失败会回滚 live 却不回滚快照;
// 不能放到锁外:并发 Apply 会因条目仍在而早退,随后条目被删,留下没有快照的接管态。
// 丢弃失败只记日志,下次 CaptureOriginal 按陈旧条目自愈。
func (s *ProxyService) restoreSnapshotLocked(clientID string) error {
	if err := s.composeClientMutation(clientID, func() error {
		return clientsengine.Restore(clientID)
	}); err != nil {
		return err
	}
	if err := forgetClientSnapshot(clientID); err != nil {
		logger.Errorf("丢弃 %s 本次接管快照失败,下次接管时自愈 err=%v", clientID, err)
	}
	return nil
}
