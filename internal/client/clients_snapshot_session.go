package client

import (
	"strings"

	clientsengine "cursor/internal/clients"
	"cursor/internal/logger"
)

// forgetClientSnapshot 是测试缝,生产即 clientsengine.ForgetSnapshot。
var forgetClientSnapshot = clientsengine.ForgetSnapshot

// clientSnapshotInfo 是测试缝,生产即 clientsengine.SnapshotInfo(停服路径的快照预检用它)。
var clientSnapshotInfo = clientsengine.SnapshotInfo

// 恢复原因,写进 app.log 的摘要行。
const (
	restoreCauseDisable = "disable"
	restoreCauseStop    = "stop"
	restoreCauseQuit    = "quit"
	// restoreCauseRestoreAll 是设置页 / 激活页的「全部还原」与「卸载前清理」。
	restoreCauseRestoreAll = "restore-all"
)

// restoreClientLocked 供「停用接管」与「全部还原」使用(cause 写进摘要行),调用方持有该客户端的接管锁。
// 返回这次恢复的摘要,没有快照可恢复时为空。
// 没有快照条目时(停服后快照已丢弃):live 没有无歧义的接管证据(占位 key、vibeone- 别名、
// Codex 模板名)即 no-op——用户自己的回环 /claude 地址不算;有证据或读不了才交给引擎的
// 无快照恢复(两个客户端都只剥我方值,解析不了时拒绝并给出手工出路)。
// manifest 读不了时照旧走快照恢复,由引擎给出带手工出路的错误。
func (s *ProxyService) restoreClientLocked(clientID string, policy clientsengine.RestorePolicy, cause string) (*clientsengine.RestoreSummary, error) {
	captured, _, err := clientsengine.SnapshotInfo(clientID)
	if err != nil || captured {
		return s.restoreSnapshotLocked(clientID, policy, cause)
	}
	if !clientsengine.LiveMayCarryTakeover(clientID) {
		return nil, nil
	}
	return nil, s.composeClientMutation(clientID, func() error {
		return clientsengine.RestoreWithoutSnapshot(clientID, s.relayClientBaseURL())
	})
}

// restoreCapturedSnapshotLocked 供停服/退出路径使用,调用方持有该客户端的接管锁。锁外的预检
// 可能已过期:并发的「停用接管」可能已恢复并丢弃了快照,锁内再查一次,已无条目即视为已恢复。
// manifest 读不了时照旧走快照恢复,由引擎给出带手工出路的错误。
func (s *ProxyService) restoreCapturedSnapshotLocked(clientID string, cause string) error {
	captured, _, err := clientSnapshotInfo(clientID)
	if err != nil || captured {
		_, err := s.restoreSnapshotLocked(clientID, clientsengine.RestoreKeepExternal, cause)
		return err
	}
	return nil
}

// restoreSnapshotLocked 恢复本次会话快照,ComposeExternal 整体成功后在同一把客户端锁内丢弃快照,
// 下次接管重新捕获。不能放进回调:overlay 收尾失败会回滚 live 却不回滚快照;
// 不能放到锁外:并发 Apply 会因条目仍在而早退,随后条目被删,留下没有快照的接管态。
// 丢弃失败只记日志,下次 CaptureOriginal 按陈旧条目自愈。成功后在 app.log 记一行摘要。
func (s *ProxyService) restoreSnapshotLocked(clientID string, policy clientsengine.RestorePolicy, cause string) (*clientsengine.RestoreSummary, error) {
	var summary clientsengine.RestoreSummary
	if err := s.composeClientMutation(clientID, func() error {
		var restoreErr error
		summary, restoreErr = clientsengine.RestoreWithPolicy(clientID, policy)
		return restoreErr
	}); err != nil {
		return nil, err
	}
	logRestoreSummary(clientID, cause, summary)
	if err := forgetClientSnapshot(clientID); err != nil {
		logger.Errorf("丢弃 %s 本次接管快照失败,下次接管时自愈 err=%v", clientID, err)
	}
	return &summary, nil
}

// logRestoreSummary 记一行恢复摘要:只有键名与备份路径,不记任何取值(取值可能是密钥)。
func logRestoreSummary(clientID string, cause string, summary clientsengine.RestoreSummary) {
	logger.Infof("客户端接管已恢复 client=%s cause=%s mode=%s restored=%s kept=%s preserved=%s backups=%s",
		clientID, cause, summary.Mode, strings.Join(summary.RestoredKeys, ","), strings.Join(summary.KeptExternalKeys, ","),
		strings.Join(summary.PreservedEdits, ","), strings.Join(summary.BackupFiles, ","))
}
