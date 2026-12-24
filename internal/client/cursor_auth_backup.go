package client

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/backend/server/upstream"
	"cursor/internal/cursor"
	localruntime "cursor/internal/runtime"
)

// cursorAuthBackupFileName 保存的是用户真实的 Cursor 登录缓存，
// 放在应用数据根目录下，与 ca.key 同级、同样不随安装包分发。
const cursorAuthBackupFileName = "cursor-auth-backup.json"

// cursorAccountMu 让「备份再覆盖」与「还原再删备份」互斥，保护的是本机唯一的状态库与备份文件。
// 装证书持 certMu、停服持 lifecycleMu，两条路径互不相让：还原插进备份与覆盖之间会删掉备份，
// 随后写进去的占位登录就再也还原不了。只包住本地文件读写，里面不再取别的锁。
var cursorAccountMu sync.Mutex

func cursorAuthBackupPath() string {
	return filepath.Join(appdata.DataRootPath(), cursorAuthBackupFileName)
}

// injectCursorAccountState 先备份再覆盖 Cursor 的登录缓存。
//
// 备份失败一律不注入：没有备份的覆盖不可还原，用户会被迫重新登录一次
// 官方账号，而界面承诺的是「移除后自动回到直连官方」。
func (s *ProxyService) injectCursorAccountState() error {
	bootstrap, err := upstream.LocalStatsigBootstrap(localruntime.InjectAuthToken, time.Now())
	if err != nil {
		return fmt.Errorf("生成 Grok Build 功能开关缓存失败，已跳过注入本地账号: %w", err)
	}
	cursorAccountMu.Lock()
	defer cursorAccountMu.Unlock()
	if err := cursor.BackupCursorAuthState(cursorAuthBackupPath()); err != nil {
		return fmt.Errorf("备份 Grok Build 登录缓存失败，已跳过注入本地账号: %w", err)
	}
	return cursor.InjectCursorUserInfo(cursor.InjectedCursorState{
		Email: localruntime.InjectAccountEmail, Token: localruntime.InjectAuthToken, StatsigBootstrap: bootstrap,
	})
}

// restoreCursorAccountState 把登录缓存还原成备份里的原值。
// 没有备份就是 no-op：我们从没覆盖过，不该反过来去动用户的登录态。
func (s *ProxyService) restoreCursorAccountState() error {
	cursorAccountMu.Lock()
	defer cursorAccountMu.Unlock()
	return cursor.RestoreCursorAuthState(cursorAuthBackupPath())
}
