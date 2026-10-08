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
// 返回这次恢复的摘要,没有快照可恢复时为空。陈旧条目先归档丢弃、live 不动(见 retireStaleSnapshotLocked),
// 也没有摘要——不论策略,「恢复接管前的值」同样不拿它恢复。
// 没有快照条目时(停服后快照已丢弃):live 没有无歧义的接管证据(占位 key、vibeone- 别名、
// Codex 模板名)即 no-op——用户自己的回环 /claude 地址不算;有证据或读不了才交给引擎的
// 无快照恢复(两个客户端都只剥我方值,解析不了时拒绝并给出手工出路)。
// manifest 读不了时照旧走快照恢复,由引擎给出带手工出路的错误。
func (s *ProxyService) restoreClientLocked(clientID string, policy clientsengine.RestorePolicy, cause string) (*clientsengine.RestoreSummary, error) {
	if retired, err := retireStaleSnapshotLocked(clientID, cause); retired {
		return nil, err
	}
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
// 陈旧条目只归档丢弃、live 不动(本次会话没接管成功时,开关开着的旧版条目会走到这里)。
// manifest 读不了时照旧走快照恢复,由引擎给出带手工出路的错误。
func (s *ProxyService) restoreCapturedSnapshotLocked(clientID string, cause string) error {
	if retired, err := retireStaleSnapshotLocked(clientID, cause); retired {
		return err
	}
	captured, _, err := clientSnapshotInfo(clientID)
	if err != nil || captured {
		_, err := s.restoreSnapshotLocked(clientID, clientsengine.RestoreKeepExternal, cause)
		return err
	}
	return nil
}

// retireStaleSnapshotLocked 先认陈旧条目(live 已能严格解析、不含我方任何值,见 clientsengine.RetireStaleSnapshot):
// 旧快照挪进归档、丢掉条目,live 一个字节不动——拿它恢复会用接管前的旧文件盖掉用户之后的改动
// (Codex 的 auth.json 整份写回,换掉重新登录的凭据)。之后不再交给无快照恢复:陈旧判据比它的触发
// 条件(有接管证据或读不了)更严,交过去只会是 no-op,却要再读一遍可能正被用户改的 live。
// 返回 true 即已按陈旧条目处理,调用方不得再恢复;调用方持有该客户端的接管锁。
func retireStaleSnapshotLocked(clientID string, cause string) (bool, error) {
	retired, err := clientsengine.RetireStaleSnapshot(clientID)
	if retired && err == nil {
		logger.Infof("陈旧的接管快照条目已归档并丢弃,live 未改动 client=%s cause=%s", clientID, cause)
	}
	return retired, err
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
