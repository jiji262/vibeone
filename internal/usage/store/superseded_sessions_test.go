package store

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"cursor/internal/usage"
)

// laterLogAt 是续写文件里第一次调用的时刻,第二次在一秒之后;单位是微秒。
const laterLogAt = 7_200_000_000

// overwrittenLog 把 live 会话改成 0.1.0 先后读到两份日志之后的样子:它只按编号认调用,续写文件里的同号调用盖掉了
// 请求的用量和模型,时刻从前一次拉到后一次;前一次的用量和费用冻结在 attempt 里。
func overwrittenLog(tokens int, extra ...string) []string {
	statements := releasedVersionStatements()
	for index, native := range []string{"live:1", "live:2"} {
		request, ended := releasedCall(native), laterLogAt+index*int(time.Second/time.Microsecond)
		statements = append(statements,
			fmt.Sprintf(`UPDATE logical_requests SET ended_at=%d,input_non_cached=%d,model='later' WHERE id='%s'`, ended, tokens, request),
			fmt.Sprintf(`UPDATE network_attempts SET ended_at=%d,cost_micro_usd=12,cost_covered=1 WHERE request_id='%s'`, ended, request))
	}
	return append(statements, extra...)
}

// storedCodexCalls 按时刻列出会话的每次调用:起止时刻、模型、用量,以及 attempt 的终点、用量和费用。
func storedCodexCalls(t *testing.T, db *Store, session string) []string {
	t.Helper()
	rows, err := db.db.Query(`SELECT r.started_at,r.ended_at,r.model,r.input_non_cached,
		COALESCE(a.ended_at||' '||a.model||' '||a.input_non_cached||' $'||COALESCE(a.cost_micro_usd,'?'),'none')
		FROM logical_requests r LEFT JOIN network_attempts a ON a.request_id=r.id WHERE r.session_id=?
		ORDER BY r.started_at`, idArg(usage.CompactID(session)))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var calls []string
	for rows.Next() {
		var started, ended, tokens int64
		var model, attempt string
		if err := rows.Scan(&started, &ended, &model, &tokens, &attempt); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, fmt.Sprintf("%d-%d %s %d, attempt %s", started, ended, model, tokens, attempt))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return calls
}

// 读到续写文件时,它的同号调用会重新入账,被它盖掉的那几行要还给前一份日志:不还,同一批用量就记了两遍;
// 整行撤掉,前一份日志已经不在时那几次调用就没了。
func TestOverwrittenCallsAreGivenBackToTheFirstLog(t *testing.T) {
	const (
		first       = "1000-1000 gpt 100, attempt 1000 gpt 100 $12"
		firstSecond = "3000000000-3000000000 gpt 100, attempt 3000000000 gpt 100 $12"
		later       = "7200000000-7200000000 gpt 7, attempt none"
		laterSecond = "7201000000-7201000000 gpt 7, attempt none"
	)
	laterLog := rescannedCodexPagesFrom(timeFromMicros(laterLogAt), "live:1", "live:2")
	withoutAttempt := fmt.Sprintf(`DELETE FROM network_attempts WHERE request_id='%s'`, releasedCall("live:1"))
	for name, scenario := range map[string]struct {
		seed []string
		logs [][]usage.IngestBatch
		want []string
	}{
		"first log is gone": {overwrittenLog(7), [][]usage.IngestBatch{laterLog},
			[]string{first, firstSecond, later, laterSecond}},
		"both calls used the same": {overwrittenLog(100), [][]usage.IngestBatch{laterLog},
			[]string{first, firstSecond, later, laterSecond}},
		"nothing left of one call": {overwrittenLog(7, withoutAttempt), [][]usage.IngestBatch{laterLog},
			[]string{firstSecond, later, laterSecond}},
		"first log read afterwards": {overwrittenLog(7), [][]usage.IngestBatch{laterLog, rescannedCodexPages("live:1")},
			[]string{"1000-1000 gpt 7, attempt none", later, laterSecond}},
		// 盖掉它们的那份日志还没重读:这两行是那两次调用仅有的记录,先不动。
		"overwritten by another log": {overwrittenLog(7),
			[][]usage.IngestBatch{rescannedCodexPagesFrom(timeFromMicros(laterLogAt).Add(time.Minute), "live:1")},
			[]string{"1000-7200000000 later 7, attempt 7200000000 gpt 100 $12",
				"3000000000-7201000000 later 7, attempt 7201000000 gpt 100 $12", "7260000000-7260000000 gpt 7, attempt none"}},
	} {
		t.Run(name, func(t *testing.T) {
			seedLegacyDatabase(t, scenario.seed...)
			db := convertForTest(t)
			if err := db.WarmBucketCache(context.Background(), "UTC"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				for _, pages := range scenario.logs {
					ingestForTest(t, db, pages...)
				}
				if got := storedCodexCalls(t, db, releasedLive); !reflect.DeepEqual(got, scenario.want) {
					t.Fatalf("calls =\n%q\nwant\n%q", got, scenario.want)
				}
			}
			incremental := dumpUsageBuckets(t, db)
			rebuildAllBucketsForTest(t, db)
			if full := dumpUsageBuckets(t, db); !reflect.DeepEqual(incremental, full) {
				t.Fatalf("buckets after replacement:\n%v\nfull rebuild:\n%v", incremental, full)
			}
		})
	}
}

// 早先建的账本还没有 replaced_from 列。执行过的脚本不会重跑,要靠新脚本补上,否则 Codex 的调用再也落不了库。
func TestEarlierLedgerStillTakesCodexCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.db")
	if err := openPathForTest(t, path).Close(); err != nil {
		t.Fatal(err)
	}
	raw := openRawDatabase(t, path)
	for _, statement := range []string{"ALTER TABLE superseded_sessions DROP COLUMN replaced_from", "PRAGMA user_version=4"} {
		if _, err := raw.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	db := openPathForTest(t, path)
	defer db.Close()
	ingestForTest(t, db, rescannedCodexPages("live:1")...)
	if got, want := codexCalls(t, db, releasedLive), foldedCalls("live:1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}
