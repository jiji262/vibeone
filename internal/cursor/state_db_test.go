package cursor

import (
	"path/filepath"
	"testing"
)

const (
	testPlaceholderToken = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJmYWtlLWN1cnNvci1sb2NhbC11c2VyIn0.sig"
	testPlaceholderSub   = "fake-cursor-local-user"
	testLocalBootstrap   = `{"feature_gates":{"cursor_agent_host":{"value":false,"rule_id":"local_disabled"}},"hash_used":"none"}`
	// 官方动态配置里真有 local_enabled 这样的参数名，不能因此被认成接管残留。
	testOfficialBootstrap = `{"dynamic_configs":{"1":{"value":{"local_enabled":false,"local_disabled":true}}},"feature_gates":{"1000759055":{"value":true,"rule_id":"6xKq:100.00:3"}},"hash_used":"djb2","time":1796645888338}`
)

func testInjectedState() InjectedCursorState {
	return InjectedCursorState{Email: "cursor@ai.com", Token: testPlaceholderToken, StatsigBootstrap: testLocalBootstrap}
}

// 客户端把这一行当字符串读:存成 BLOB 会在渲染进程里解析失败,整份开关缓存作废、退回包内默认值。
// 真机(Grok Build 3.33.23)对照过:同一份数据存 TEXT 时生效,存 BLOB 时完全不生效。
func TestInjectedStatsigBootstrapIsStoredAsText(t *testing.T) {
	for name, existing := range map[string]any{
		"没有缓存":       nil,
		"官方缓存":       testOfficialBootstrap,
		"旧版留下的 BLOB": []byte(testLocalBootstrap),
	} {
		t.Run(name, func(t *testing.T) {
			path := seedCursorAuthState(t, nil)
			if existing != nil {
				putCursorStateValue(t, path, cursorStateStatsigBootstrapKey, existing)
			}
			for range 2 {
				if err := writeInjectedCursorState(path, buildInjectedCursorValues(testInjectedState())); err != nil {
					t.Fatalf("inject: %v", err)
				}
				valueType, value := readCursorStateValue(t, path, cursorStateStatsigBootstrapKey)
				if valueType != "text" || value != testLocalBootstrap {
					t.Fatalf("bootstrap = (%s, %s), want text %s", valueType, value, testLocalBootstrap)
				}
			}
		})
	}
}

// stripeMembershipOwnedByCurrentSession 拿这个键与 access token 的 sub 比较,不一致就忽略会员缓存。
func TestInjectedMembershipAuthIDMatchesTokenSubject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.vscdb")
	if err := writeInjectedCursorState(path, buildInjectedCursorValues(testInjectedState())); err != nil {
		t.Fatalf("inject: %v", err)
	}
	if got, ok := readAuthValue(t, path, cursorStateMembershipAuthIDKey); !ok || got != testPlaceholderSub {
		t.Fatalf("membership auth id = %q (ok=%t), want %q", got, ok, testPlaceholderSub)
	}
}

func putCursorStateValue(t *testing.T, dbPath, key string, value any) {
	t.Helper()
	db, err := openCursorStateDB(dbPath)
	if err != nil {
		t.Fatalf("open state db: %v", err)
	}
	defer db.Close()
	if _, err := db.Exec("INSERT OR REPLACE INTO ItemTable(key, value) VALUES(?, ?)", key, value); err != nil {
		t.Fatalf("put %s: %v", key, err)
	}
}

// readCursorStateValue 返回存储类型与内容;键不存在时类型为空串。
func readCursorStateValue(t *testing.T, dbPath, key string) (string, string) {
	t.Helper()
	db, err := openCursorStateDB(dbPath)
	if err != nil {
		t.Fatalf("open state db: %v", err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT typeof(value), value FROM ItemTable WHERE key = ?", key)
	if err != nil {
		t.Fatalf("query %s: %v", key, err)
	}
	defer rows.Close()
	if !rows.Next() {
		return "", ""
	}
	var valueType string
	var value []byte
	if err := rows.Scan(&valueType, &value); err != nil {
		t.Fatalf("scan %s: %v", key, err)
	}
	return valueType, string(value)
}
