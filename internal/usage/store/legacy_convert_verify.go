package store

import (
	"context"
	"fmt"
	"strings"
)

// legacyFactCheck 逐列核对一张事实表:旧库每一行都要在账本里找到完全相同的一行,且账本没有多出来的行。
type legacyFactCheck struct{ table, original, match, same string }

func legacyFactChecks() []legacyFactCheck {
	session := append([]string{"native_id", "message_count", "user_message_count", "active_seconds", "started_at", "ended_at"},
		append(append([]string{}, projectDims.columns...), sessionDims.columns...)...)
	request := append([]string{"started_at", "ended_at"}, requestDims.columns...)
	attempt := append([]string{"started_at", "ended_at", "cost_micro_usd"}, attemptDims.columns...)
	tokens := " AND " + sameTokens("n", "o")
	return []legacyFactCheck{
		{"sessions", "legacy.sessions", "n.id=" + foldedID("o.id"),
			sameColumns(session) + " AND n.parent_id IS " + foldedID("NULLIF(o.parent_id,'')") + tokens},
		{"logical_requests", "legacy.logical_requests", "n.id=" + foldedID("o.id"), sameColumns(request) +
			" AND n.session_id IS " + foldedID("o.session_id") + " AND n.native_id IS COALESCE(" + keptNativeID("o") + ",'')" + tokens},
		{"network_attempts", "legacy_attempts",
			"n.request_id=" + foldedID("o.request_id") + " AND n.attempt_uid IS " + foldedAttemptUID("o"), sameColumns(attempt) + tokens},
		{"legacy_usage_daily", "legacy.legacy_usage_daily", "n.id=o.id", sameColumns([]string{"provenance_key", "source_tool",
			"usage_date", "timezone", "provider_calls", "turns_total", "valid_turns_total", "invalid_turns_total",
			"total_tokens"}) + tokens},
		{"pricing_snapshots", "legacy.pricing_snapshots", "n.id=o.id",
			sameColumns([]string{"version", "effective_at", "catalog_json", "source_url", "created_at"})},
	}
}

// sameColumns 比较两边的同名列;IS 把 NULL 当成相等的值来比。
func sameColumns(columns []string) string {
	terms := make([]string, len(columns))
	for index, column := range columns {
		terms[index] = "n." + column + " IS o." + column
	}
	return strings.Join(terms, " AND ")
}

// verifyConvertedFacts 在转换写完、文件重新只读打开之后执行,核对的就是将要启用的那份文件。
func verifyConvertedFacts(ctx context.Context, db sqlQueryer) error {
	for _, check := range legacyFactChecks() {
		var expected, stored, matched int64
		query := `SELECT (SELECT COUNT(*) FROM ` + check.original + `),(SELECT COUNT(*) FROM main.` + check.table + `),
			(SELECT COUNT(*) FROM ` + check.original + ` o CROSS JOIN main.` + check.table + ` n ON ` +
			check.match + ` WHERE ` + check.same + `)`
		if err := db.QueryRowContext(ctx, query).Scan(&expected, &stored, &matched); err != nil {
			return fmt.Errorf("verify converted %s: %w", check.table, err)
		}
		if stored != expected || matched != expected {
			return fmt.Errorf("converted %s differ from the original: %d rows, stored %d, identical %d",
				check.table, expected, stored, matched)
		}
	}
	return verifyLedgerStructure(ctx, db)
}

// verifyLedgerStructure 核对底表之间的归属,以及文件本身的完整性。按会话取调用靠的是会话行里的时间区间和请求数,
// 这两个派生值错了,调用就会在界面上消失。
func verifyLedgerStructure(ctx context.Context, db sqlQueryer) error {
	for _, check := range []struct{ name, query string }{
		{"session call ranges", `SELECT COUNT(*) FROM calls c LEFT JOIN session_rows s ON s.n=c.session
			WHERE c.session IS NOT NULL AND (c.started_at BETWEEN s.calls_from AND s.calls_to) IS NOT TRUE`},
		{"session call counts", `SELECT COUNT(*) FROM session_rows s LEFT JOIN (SELECT session,COUNT(*) calls FROM calls
			WHERE ordinal=0 GROUP BY session) x ON x.session=s.n WHERE s.calls IS NOT COALESCE(x.calls,0)`},
		{"attempt requests", `SELECT COUNT(*) FROM calls a LEFT JOIN calls r ON r.uid=a.uid AND r.ordinal=0
			WHERE a.ordinal>0 AND (r.uid IS NULL OR a.session IS NOT r.session)`},
	} {
		var broken int64
		if err := db.QueryRowContext(ctx, check.query).Scan(&broken); err != nil {
			return fmt.Errorf("verify %s: %w", check.name, err)
		}
		if broken != 0 {
			return fmt.Errorf("verify %s: %d problems", check.name, broken)
		}
	}
	// 写明 main:不写库名会连挂载着的旧库一起查,几个 GB 要多花两分钟。
	var outcome string
	if err := db.QueryRowContext(ctx, "PRAGMA main.integrity_check(1)").Scan(&outcome); err != nil {
		return fmt.Errorf("check converted usage database: %w", err)
	}
	if outcome != "ok" {
		return fmt.Errorf("converted usage database is damaged: %s", outcome)
	}
	return nil
}
