package cursor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	_ "modernc.org/sqlite"
)

// cursorAuthBackup 是「首次覆盖前」的 Cursor 登录缓存快照。
// Values 里没有的 key 表示原本就不存在，还原时必须删掉而不是留着我们注入的值。
type cursorAuthBackup struct {
	Values map[string]string `json:"values"`
}

// cursorAuthStateKeys 从 buildCursorAuthStateValues 推导，保证备份/还原覆盖的
// key 与注入覆盖的 key 逐字一致——漏一个就还原不回原来的登录态。
func cursorAuthStateKeys() []string {
	values := buildCursorAuthStateValues("", "")
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// BackupCursorAuthState 在首次覆盖前把 Cursor 登录缓存的原值存盘。
//
// 已存在备份就原样保留：第一次读到的才是用户真正的登录态，第二次读到的
// 多半已经是我们注入的假 token，覆盖备份等于把还原路径彻底毁掉。
func BackupCursorAuthState(backupPath string) error {
	dbPath, err := resolveCursorStateDBPath()
	if err != nil {
		return err
	}
	return backupCursorAuthStateAt(dbPath, backupPath)
}

func backupCursorAuthStateAt(dbPath, backupPath string) error {
	switch _, err := os.Stat(backupPath); {
	case err == nil:
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("检查 Cursor 登录缓存备份失败 path=%s: %w", backupPath, err)
	}
	values, err := readCursorAuthValues(dbPath)
	if err != nil {
		return err
	}
	encoded, err := json.Marshal(cursorAuthBackup{Values: values})
	if err != nil {
		return fmt.Errorf("编码 Cursor 登录缓存备份失败: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(backupPath), 0o700); err != nil {
		return fmt.Errorf("创建 Cursor 登录缓存备份目录失败: %w", err)
	}
	return writeCursorAuthBackupAtomic(backupPath, encoded)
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
	data, err := os.ReadFile(backupPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取 Cursor 登录缓存备份失败 path=%s: %w", backupPath, err)
	}
	var backup cursorAuthBackup
	if err := json.Unmarshal(data, &backup); err != nil {
		return fmt.Errorf("解析 Cursor 登录缓存备份失败 path=%s: %w", backupPath, err)
	}
	if err := writeCursorAuthValues(dbPath, backup.Values); err != nil {
		return err
	}
	if err := os.Remove(backupPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("删除 Cursor 登录缓存备份失败 path=%s: %w", backupPath, err)
	}
	return nil
}

// readCursorAuthValues 只读地取出当前登录缓存。状态库不存在时返回空集合——
// 那代表「原本什么都没有」，还原时应当把我们写进去的 key 全部删掉。
func readCursorAuthValues(dbPath string) (map[string]string, error) {
	if _, err := os.Stat(dbPath); errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	} else if err != nil {
		return nil, fmt.Errorf("检查 Cursor 状态库失败 path=%s: %w", dbPath, err)
	}
	db, err := openCursorStateDB(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()

	ctx := context.Background()
	values := make(map[string]string, len(cursorAuthStateKeys()))
	for _, key := range cursorAuthStateKeys() {
		var value sql.NullString
		err := db.QueryRowContext(ctx, "SELECT value FROM ItemTable WHERE key = ?", key).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("读取 Cursor 登录缓存失败 key=%s: %w", key, err)
		}
		if value.Valid {
			values[key] = value.String
		}
	}
	return values, nil
}

// writeCursorAuthValues 把备份里的值写回去；备份里没有的 key 一律删除。
func writeCursorAuthValues(dbPath string, values map[string]string) error {
	if _, err := os.Stat(dbPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("检查 Cursor 状态库失败 path=%s: %w", dbPath, err)
	}
	db, err := openCursorStateDB(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	ctx := context.Background()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("还原 Cursor 登录缓存失败 path=%s: %w", dbPath, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	for _, key := range cursorAuthStateKeys() {
		if err := restoreCursorAuthKey(ctx, tx, key, values); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 Cursor 登录缓存还原失败 path=%s: %w", dbPath, err)
	}
	committed = true
	return nil
}

func restoreCursorAuthKey(ctx context.Context, tx *sql.Tx, key string, values map[string]string) error {
	value, ok := values[key]
	if !ok {
		if _, err := tx.ExecContext(ctx, "DELETE FROM ItemTable WHERE key = ?", key); err != nil {
			return fmt.Errorf("删除 Cursor 登录缓存键失败 key=%s: %w", key, err)
		}
		return nil
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO ItemTable(key, value) VALUES(?, ?)", key, value); err != nil {
		return fmt.Errorf("还原 Cursor 登录缓存键失败 key=%s: %w", key, err)
	}
	return nil
}

func openCursorStateDB(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("打开 Cursor 状态库失败 path=%s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", cursorStateSQLiteBusyTimeoutMS)); err != nil {
		db.Close()
		return nil, fmt.Errorf("设置 Cursor 状态库超时失败 path=%s: %w", path, err)
	}
	if _, err := db.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS ItemTable (key TEXT UNIQUE ON CONFLICT REPLACE, value BLOB)"); err != nil {
		db.Close()
		return nil, fmt.Errorf("准备 Cursor 状态库失败 path=%s: %w", path, err)
	}
	return db, nil
}

// writeCursorAuthBackupAtomic 以 0600 落盘：备份里存的是用户真实的 access /
// refresh token，权限必须比 Cursor 配置更紧。
func writeCursorAuthBackupAtomic(backupPath string, encoded []byte) error {
	tempFile, err := os.CreateTemp(filepath.Dir(backupPath), filepath.Base(backupPath)+".*.tmp")
	if err != nil {
		return fmt.Errorf("写入 Cursor 登录缓存备份临时文件失败: %w", err)
	}
	tempPath := tempFile.Name()
	cleanup := func(cause error) error {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
		return fmt.Errorf("写入 Cursor 登录缓存备份失败: %w", cause)
	}
	if _, err := tempFile.Write(encoded); err != nil {
		return cleanup(err)
	}
	if err := tempFile.Chmod(0o600); err != nil {
		return cleanup(err)
	}
	if err := tempFile.Close(); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("写入 Cursor 登录缓存备份失败: %w", err)
	}
	if err := os.Rename(tempPath, backupPath); err != nil {
		_ = os.Remove(tempPath)
		return fmt.Errorf("保存 Cursor 登录缓存备份失败: %w", err)
	}
	return nil
}
