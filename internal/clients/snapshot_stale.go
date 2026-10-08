package clients

import (
	"slices"
)

// 陈旧条目:manifest 里还有条目,live 却已确认不含我方任何值。main 上停用接管从不删条目,
// 凡在旧版本里启用后又停用过接管的用户,升级后都带着这样的条目。它与 CaptureOriginal 重拍条目
// 用同一判据(通用「我方值」之外再认条目记下的写入地址),不是待还原项——拿它恢复会用接管前的
// 旧文件盖掉用户之后的改动(Codex 的 auth.json 整份写回,会换掉用户重新登录的凭据)。

// entryOwnership 是判定条目是否陈旧时的「我方值」范围。
func entryOwnership(entry manifestClientState) claudeOwnership {
	return claudeOwnership{writtenBaseURLs: slices.Clone(entry.ClaudeBaseURLs)}
}

// SnapshotStale 判定客户端的快照条目是否陈旧(只读)。没有条目、manifest 读不了时为假。
func SnapshotStale(clientID string) bool {
	manifest, err := loadManifest()
	if err != nil {
		return false
	}
	entry, exists := manifest.Clients[clientID]
	return exists && liveFreeOfTakeover(clientID, entryOwnership(entry))
}

// RetireStaleSnapshot 丢弃陈旧条目,不写 live:旧快照先复制进归档(只挪不删,它可能是用户最早的
// 一份原始配置),再删条目,最后删快照文件。返回 true 即按陈旧条目处理过,调用方不得再按条目恢复;
// 此时 err 非空表示归档、写清单(这两种条目原样保留)或删快照文件失败。条目不陈旧、没有条目、
// manifest 读不了时什么也不做、返回 false,交给调用方原有的恢复路径(损坏的 manifest 由它报出
// 带手工出路的错误)。
func RetireStaleSnapshot(clientID string) (bool, error) {
	files := clientFiles(clientID)
	if files == nil {
		return false, nil
	}
	manifestMu.Lock()
	defer manifestMu.Unlock()
	manifest, err := loadManifest()
	if err != nil {
		return false, nil
	}
	entry, exists := manifest.Clients[clientID]
	if !exists || !liveFreeOfTakeover(clientID, entryOwnership(entry)) {
		return false, nil
	}
	for _, file := range files {
		if err := archiveSnapshotCopy(file.snapshotName); err != nil {
			return true, err
		}
	}
	delete(manifest.Clients, clientID)
	if err := saveManifest(manifest); err != nil {
		return true, err
	}
	return true, removeSnapshotFiles(files)
}

// archiveSnapshotCopy 把现有快照文件复制进归档,不删原文件;没有快照文件时什么也不做。
func archiveSnapshotCopy(snapshotName string) error {
	current, exists, err := readExistingSnapshot(snapshotName)
	if err != nil || !exists {
		return err
	}
	return archiveSnapshot(snapshotName, current)
}
