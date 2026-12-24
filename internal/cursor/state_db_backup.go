package cursor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"

	_ "modernc.org/sqlite"
)

// cursorAuthBackup 是「首次覆盖前」的 Cursor 状态快照。
// 采集过、但 Values 与 Blobs 里都没有的 key 表示原本就不存在，还原时必须删掉而不是留着我们注入的值；
// 部分新版 Cursor 以二进制 BLOB（含 UTF-16LE NUL 字节或 safeStorage 密文）存 token，
// 拆进 Blobs 做 base64 序列化可避免 JSON 字符串把非 UTF-8 字节替换成 \ufffd，并在写回时保留 BLOB 类型。
type cursorAuthBackup struct {
	Values map[string]string `json:"values"`
	Blobs  map[string][]byte `json:"blobs,omitempty"`
	// Keys 列出采集过的键。「没采集过」与「采集时不存在」必须分得开：前者库里的值可能就是用户自己的。
	// 旧版备份没有这个字段，只采集过 legacyCursorBackupKeys。
	Keys []string `json:"keys,omitempty"`
}

// legacyCursorBackupKeys 是旧版 VibeOne 采集的全部键，不要随新增注入键改动。
var legacyCursorBackupKeys = []string{
	"cursorAuth/accessToken",
	"cursorAuth/cachedEmail",
	"cursorAuth/cachedSignUpType",
	"cursorAuth/refreshToken",
	"cursorAuth/stripeMembershipType",
	"cursorAuth/stripeSubscriptionStatus",
}

func (backup cursorAuthBackup) covers(key string) bool {
	if len(backup.Keys) == 0 {
		return slices.Contains(legacyCursorBackupKeys, key)
	}
	return slices.Contains(backup.Keys, key)
}

// injectedCursorStateKeys 从 buildInjectedCursorValues 推导，保证备份/还原覆盖的
// key 与注入覆盖的 key 逐字一致——漏一个就还原不回原来的登录态。
func injectedCursorStateKeys() []string {
	values := buildInjectedCursorValues(InjectedCursorState{})
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// BackupCursorAuthState 在首次覆盖前把 Cursor 登录缓存的原值存盘。
//
// 已采集过的键原样保留：第一次读到的才是用户真正的登录态，第二次读到的
// 多半已经是我们注入的假 token，覆盖备份等于把还原路径彻底毁掉。
// 旧版留下的备份缺新增的键，趁还没覆盖补采进去。
func BackupCursorAuthState(backupPath string) error {
	dbPath, err := resolveCursorStateDBPath()
	if err != nil {
		return err
	}
	return backupCursorAuthStateAt(dbPath, backupPath)
}

func backupCursorAuthStateAt(dbPath, backupPath string) error {
	backup, err := loadCursorAuthBackup(backupPath)
	exists := !errors.Is(err, fs.ErrNotExist)
	if exists && err != nil {
		return err
	}
	missing := injectedCursorStateKeys()
	if exists {
		missing = slices.DeleteFunc(missing, backup.covers)
	}
	if len(missing) == 0 {
		return nil
	}
	snapshot, err := readCursorAuthSnapshot(dbPath, missing)
	if err != nil {
		return err
	}
	backup.absorb(snapshot)
	backup.Keys = injectedCursorStateKeys()
	encoded, err := json.Marshal(backup)
	if err != nil {
		return fmt.Errorf("编码 Grok Build 登录缓存备份失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(backupPath), 0o700); err != nil {
		return fmt.Errorf("创建 Grok Build 登录缓存备份目录失败: %w", err)
	}
	return writeCursorAuthBackupAtomic(backupPath, encoded)
}

func (backup *cursorAuthBackup) absorb(snapshot cursorAuthBackup) {
	if backup.Values == nil {
		backup.Values = make(map[string]string, len(snapshot.Values))
	}
	maps.Copy(backup.Values, snapshot.Values)
	if backup.Blobs == nil {
		backup.Blobs = make(map[string][]byte, len(snapshot.Blobs))
	}
	maps.Copy(backup.Blobs, snapshot.Blobs)
}

// loadCursorAuthBackup 读取备份；文件不存在时返回 fs.ErrNotExist。读不懂一律报错：
// 那是用户登录态的唯一副本，当成没有备份继续注入就再也还原不了。
func loadCursorAuthBackup(backupPath string) (cursorAuthBackup, error) {
	data, err := os.ReadFile(backupPath)
	if err != nil {
		return cursorAuthBackup{}, fmt.Errorf("读取 Grok Build 登录缓存备份失败 path=%s: %w", backupPath, err)
	}
	var backup cursorAuthBackup
	if err := json.Unmarshal(data, &backup); err != nil {
		return cursorAuthBackup{}, fmt.Errorf("解析 Grok Build 登录缓存备份失败 path=%s: %w", backupPath, err)
	}
	if backup.Values == nil {
		// 各版本写出的备份都带 values 对象（可以为空）。缺了它还照单全收，还原会把登录态当成「原本没有」删掉。
		return cursorAuthBackup{}, fmt.Errorf("解析 Grok Build 登录缓存备份失败 path=%s: 缺少 values", backupPath)
	}
	return backup, nil
}

// RestoreCursorAuthState 把登录缓存还原成备份里的原值，随后删除备份。
// 备份不存在 = 我们从未覆盖过，直接返回，绝不凭空改用户的登录缓存。
func RestoreCursorAuthState(backupPath string) error {
	dbPath, err := resolveCursorStateDBPath()
	if err != nil {
		return err
	}
	return restoreCursorAuthStateAt(dbPath, backupPath)
}

func restoreCursorAuthStateAt(dbPath, backupPath string) error {
	backup, err := loadCursorAuthBackup(backupPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := writeCursorAuthSnapshot(dbPath, backup); err != nil {
		return err
	}
	if err := os.Remove(backupPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("删除 Grok Build 登录缓存备份失败 path=%s: %w", backupPath, err)
	}
	return nil
}

func openCursorStateDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("打开 Grok Build 状态库失败 path=%s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", cursorStateSQLiteBusyTimeoutMS)); err != nil {
		db.Close()
		return nil, fmt.Errorf("设置 Grok Build 状态库超时失败 path=%s: %w", path, err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS ItemTable (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB)"); err != nil {
		db.Close()
		return nil, fmt.Errorf("准备 Grok Build 状态库失败 path=%s: %w", path, err)
	}
	return db, nil
}

// writeCursorAuthBackupAtomic 以 0600 落盘：备份里存的是用户真实的 access /
// refresh token，权限必须比 Cursor 配置更紧。
func writeCursorAuthBackupAtomic(backupPath string, encoded []byte) error {
	tempFile, err := os.CreateTemp(filepath.Dir(backupPath), filepath.Base(backupPath)+".*.tmp")
	if err != nil {
		return fmt.Errorf("写入 Grok Build 登录缓存备份临时文件失败: %w", err)
	}
	tempPath := tempFile.Name()
	cleanup := func(cause error) error {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("写入 Grok Build 登录缓存备份失败: %w", cause)
	}
	if _, err := tempFile.Write(encoded); err != nil {
		return cleanup(err)
	}
	if err := tempFile.Chmod(0o600); err != nil {
		return cleanup(err)
	}
	if err := tempFile.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("写入 Grok Build 登录缓存备份失败: %w", err)
	}
	if err := os.Rename(tempPath, backupPath); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("保存 Grok Build 登录缓存备份失败: %w", err)
	}
	return nil
}
