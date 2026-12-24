package cursor

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"

	legacyruntime "cursor/internal/runtime"
)

// cursorTakeoverRuleMarker 是本地功能开关数据里禁用项的规则 ID，官方的规则 ID 是随机串。必须连字段名一起匹配：
// 官方动态配置里有叫 local_enabled 的参数，只认裸词会把用户的缓存误判成接管残留。
const cursorTakeoverRuleMarker = `"rule_id":"local_disabled"`

// cursorStateRow 是 ItemTable 里的一行；TEXT 与 BLOB 必须原样区分，客户端两种读法不同。
type cursorStateRow struct {
	found bool
	blob  bool
	data  []byte
}

type cursorStateQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readCursorStateRow(ctx context.Context, db cursorStateQueryer, key string) (cursorStateRow, error) {
	var valueType string
	var raw any
	err := db.QueryRowContext(ctx, "SELECT typeof(value), value FROM ItemTable WHERE key = ?", key).Scan(&valueType, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return cursorStateRow{}, nil
	}
	if err != nil {
		return cursorStateRow{}, fmt.Errorf("读取 Grok Build 登录缓存失败 key=%s: %w", key, err)
	}
	if valueType == "null" {
		return cursorStateRow{}, nil
	}
	row := cursorStateRow{found: true, blob: valueType == "blob"}
	switch typed := raw.(type) {
	case nil: // 空 BLOB
	case []byte:
		row.data = bytes.Clone(typed)
	case string:
		row.data = []byte(typed)
	default:
		row.data = []byte(fmt.Sprint(typed))
	}
	return row, nil
}

// isTakeoverValue 判断这一行是不是接管留下的，只认无歧义的值：占位账号 ID，以及带本地规则标记的
// 功能开关缓存（接管期间客户端会自己存下 mock 那份，旧版 VibeOne 还会把官方缓存就地改写）。
// 其余键不判断：注册方式这类固定值，用户自己的也可能恰好相同。
func (row cursorStateRow) isTakeoverValue(key string) bool {
	switch key {
	case cursorStateMembershipAuthIDKey:
		return string(row.data) == extractCursorJWTSubject(legacyruntime.InjectAuthToken)
	case cursorStateStatsigBootstrapKey:
		return bytes.Contains(row.data, []byte(cursorTakeoverRuleMarker))
	default:
		return false
	}
}

// readCursorAuthSnapshot 只读地取出指定键的当前值，接管残留不算用户的原值。状态库不存在时
// 返回空集合——那代表「原本什么都没有」，还原时应当把我们写进去的 key 全部删掉。
func readCursorAuthSnapshot(dbPath string, keys []string) (cursorAuthBackup, error) {
	snapshot := cursorAuthBackup{Values: map[string]string{}, Blobs: map[string][]byte{}}
	if _, err := os.Stat(dbPath); errors.Is(err, fs.ErrNotExist) {
		return snapshot, nil
	} else if err != nil {
		return cursorAuthBackup{}, fmt.Errorf("检查 Grok Build 状态库失败 path=%s: %w", dbPath, err)
	}
	db, err := openCursorStateDB(dbPath)
	if err != nil {
		return cursorAuthBackup{}, err
	}
	defer db.Close()

	for _, key := range keys {
		row, err := readCursorStateRow(context.Background(), db, key)
		if err != nil {
			return cursorAuthBackup{}, err
		}
		switch {
		case !row.found || row.isTakeoverValue(key):
		case row.blob:
			snapshot.Blobs[key] = row.data
		default:
			snapshot.Values[key] = string(row.data)
		}
	}
	return snapshot, nil
}

// writeCursorAuthSnapshot 把备份里的值写回去；采集过但没有值的 key 一律删除。
func writeCursorAuthSnapshot(dbPath string, backup cursorAuthBackup) error {
	if _, err := os.Stat(dbPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("检查 Grok Build 状态库失败 path=%s: %w", dbPath, err)
	}
	db, err := openCursorStateDB(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	ctx := context.Background()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("还原 Grok Build 登录缓存失败 path=%s: %w", dbPath, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	for _, key := range injectedCursorStateKeys() {
		if err := backup.restoreKey(ctx, tx, key); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 Grok Build 登录缓存还原失败 path=%s: %w", dbPath, err)
	}
	committed = true
	return nil
}

func (backup cursorAuthBackup) restoreKey(ctx context.Context, tx *sql.Tx, key string) error {
	if !backup.covers(key) {
		// 旧备份没采集过这个键：库里的值可能就是用户自己的，只清无歧义的接管残留。
		row, err := readCursorStateRow(ctx, tx, key)
		if err != nil || !row.found || !row.isTakeoverValue(key) {
			return err
		}
		return deleteCursorStateKey(ctx, tx, key)
	}
	var value any
	if blob, ok := backup.Blobs[key]; ok {
		if blob == nil {
			blob = []byte{}
		}
		value = blob
	} else if text, ok := backup.Values[key]; ok {
		value = text
	} else {
		return deleteCursorStateKey(ctx, tx, key)
	}
	if _, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO ItemTable(key, value) VALUES(?, ?)", key, value); err != nil {
		return fmt.Errorf("还原 Grok Build 登录缓存键失败 key=%s: %w", key, err)
	}
	return nil
}

func deleteCursorStateKey(ctx context.Context, tx *sql.Tx, key string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM ItemTable WHERE key = ?", key); err != nil {
		return fmt.Errorf("删除 Grok Build 登录缓存键失败 key=%s: %w", key, err)
	}
	return nil
}
