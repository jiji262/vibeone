package client

import (
	"fmt"
	"path/filepath"

	"cursor/internal/appdata"
	"cursor/internal/cursor"
	localruntime "cursor/internal/runtime"
)

// cursorAuthBackupFileName 保存的是用户真实的 Cursor 登录缓存，
// 放在应用数据根目录下，与 ca.key 同级、同样不随安装包分发。
const cursorAuthBackupFileName = "cursor-auth-backup.json"

func cursorAuthBackupPath() string {
	return filepath.Join(appdata.DataRootPath(), cursorAuthBackupFileName)
}

// injectCursorAccountState 先备份再覆盖 Cursor 的登录缓存。
//
// 备份失败一律不注入：没有备份的覆盖不可还原，用户会被迫重新登录一次
// 官方账号，而界面承诺的是「移除后自动回到直连官方」。
func (s *ProxyService) injectCursorAccountState() error {
	backupPath := cursorAuthBackupPath()
	if err := cursor.BackupCursorAuthState(backupPath); err != nil {
		return fmt.Errorf("备份 Cursor 登录缓存失败，已跳过注入本地账号: %w", err)
	}
	return cursor.InjectCursorUserInfo(localruntime.InjectAccountEmail, localruntime.InjectAuthToken)
}

// restoreCursorAccountState 把登录缓存还原成备份里的原值。
// 没有备份就是 no-op：我们从没覆盖过，不该反过来去动用户的登录态。
func (s *ProxyService) restoreCursorAccountState() error {
	return cursor.RestoreCursorAuthState(cursorAuthBackupPath())
}
