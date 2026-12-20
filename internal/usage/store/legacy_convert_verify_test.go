package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"cursor/internal/appdata"
)

// 对账读的是写完、关闭后重新打开的文件;任何一张表少一行、多一行或差一列都要拦下。
func TestConversionInspectionCatchesEveryDifference(t *testing.T) {
	for name, damage := range map[string]string{
		"lost call":         "DELETE FROM calls WHERE ordinal=0 AND native_id IS NOT NULL",
		"changed tokens":    "UPDATE calls SET output_non_reasoning=21 WHERE output_non_reasoning=20",
		"changed cost":      "UPDATE calls SET cost_micro_usd=8 WHERE cost_micro_usd=7",
		"lost attempt":      "DELETE FROM calls WHERE ordinal=2",
		"changed dimension": "UPDATE session_dims SET status='other' WHERE status='done'",
		"extra session": `INSERT INTO session_rows(uid,native_id,project,dim,message_count,user_message_count,active_seconds,
			started_at,ended_at) SELECT 5,'',project,dim,0,0,0,1,1 FROM session_rows LIMIT 1`,
		"lost history":   "DELETE FROM legacy_usage_daily",
		"changed prices": `UPDATE pricing_snapshots SET catalog_json='{"a":1}'`,
		"narrowed range": "UPDATE session_rows SET calls_to=calls_to-1 WHERE calls_to IS NOT NULL",
		"wrong count":    "UPDATE session_rows SET calls=calls+1",
	} {
		t.Run(name, func(t *testing.T) {
			seedLegacyDatabase(t)
			ctx := context.Background()
			if err := buildConvertedLedger(ctx); err != nil {
				t.Fatal(err)
			}
			temporary := canonicalDatabasePath(filepath.Join(appdata.UsageDataRootPath(), conversionTempName))
			db, err := sql.Open("sqlite", sqliteDSN(temporary))
			if err != nil {
				t.Fatal(err)
			}
			result, err := db.Exec(damage)
			if err != nil {
				t.Fatal(err)
			}
			if changed, _ := result.RowsAffected(); changed == 0 {
				t.Fatal("damage statement did not change anything")
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if err := inspectConvertedLedger(ctx); err == nil {
				t.Fatal("inspection accepted a damaged ledger")
			}
		})
	}
}

// 删除旧库前只剩账本自己可查:会话的时间区间、attempt 与请求的归属断了都要拦下。
func TestLedgerStructureCheckCatchesBrokenLinks(t *testing.T) {
	for name, damage := range map[string]string{
		"lost range":       "UPDATE session_rows SET calls_from=NULL WHERE calls_from IS NOT NULL",
		"moved attempt":    "UPDATE calls SET session=NULL WHERE ordinal=2",
		"orphaned attempt": "DELETE FROM calls WHERE ordinal=0 AND uid IN (SELECT uid FROM calls WHERE ordinal=2)",
	} {
		t.Run(name, func(t *testing.T) {
			seedLegacyDatabase(t)
			db := convertForTest(t)
			if err := verifyLedgerStructure(context.Background(), db.db); err != nil {
				t.Fatal(err)
			}
			result, err := db.db.Exec(damage)
			if err != nil {
				t.Fatal(err)
			}
			if changed, _ := result.RowsAffected(); changed == 0 {
				t.Fatal("damage statement did not change anything")
			}
			if err := verifyLedgerStructure(context.Background(), db.db); err == nil {
				t.Fatal("structure check accepted a damaged ledger")
			}
		})
	}
}
