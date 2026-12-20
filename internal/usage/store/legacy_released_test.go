package store

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

// 0.1.0 的库里:两个 Codex 会话各有两次调用,其中一个的日志已经不在。
var (
	releasedLive = usage.CanonicalSessionID(usage.SourceCodex, "live")
	releasedGone = usage.CanonicalSessionID(usage.SourceCodex, "gone")
)

func releasedCall(native string) string { return usage.ComputeArtifactID([]byte("codex:" + native)) }

// releasedVersionStatements 把夹具退回 0.1.0 的形态:第一条撤掉"清空 Codex 等重扫"那次迁移的标记,
// 其余是当时留下的 Codex 记录。
func releasedVersionStatements() []string {
	statements := []string{`DROP TABLE codex_durable_usage_done`}
	for _, session := range []struct{ id, native string }{{releasedLive, "live"}, {releasedGone, "gone"}} {
		statements = append(statements, `INSERT INTO sessions(id,canonical_id,source_tool,native_id,message_count,
			models_json,capture_level,started_at,ended_at) VALUES ('`+session.id+`','`+session.id+`','codex','`+session.native+`',
			9,'[]','request_inferred',1000,3000)`)
		for _, call := range []struct{ native, at string }{{session.native + ":1", "1000"}, {session.native + ":2", "3000000000"}} {
			request := releasedCall(call.native)
			attempt := legacyInferredAttemptID(request)
			statements = append(statements, `INSERT INTO logical_requests(id,canonical_id,session_id,source_tool,native_id,model,
				capture_level,started_at,ended_at,input_non_cached) VALUES ('`+request+`','`+request+`','`+session.id+`','codex',
				'`+call.native+`','gpt','request_inferred',`+call.at+`,`+call.at+`,100)`,
				`INSERT INTO network_attempts(id,canonical_id,request_id,source_tool,model,attempt_number,capture_level,
				started_at,ended_at,input_non_cached) VALUES ('`+attempt+`','`+attempt+`','`+request+`','codex','gpt',1,
				'request_inferred',`+call.at+`,`+call.at+`,100)`)
		}
	}
	return statements
}

func codexCalls(t *testing.T, db *Store, session string) []string {
	t.Helper()
	detail, err := db.GetSession(context.Background(), session, nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := make([]string, 0, len(detail.Requests))
	for _, item := range detail.Requests {
		calls = append(calls, item.Request.ID)
	}
	slices.Sort(calls)
	return calls
}

func foldedCalls(natives ...string) []string {
	calls := make([]string, 0, len(natives))
	for _, native := range natives {
		calls = append(calls, usage.CompactID(releasedCall(native)))
	}
	slices.Sort(calls)
	return calls
}

// 转换不能替旧库执行那次清空:日志已经不在的 Codex 调用只剩这一份。
func TestConvertReleasedVersionKeepsCodexHistory(t *testing.T) {
	seedLegacyDatabase(t, releasedVersionStatements()...)
	before := fileDigest(t, appdata.UsageLegacyDatabasePath())
	db := convertForTest(t)
	if fileDigest(t, appdata.UsageLegacyDatabasePath()) != before {
		t.Fatal("conversion modified the original database")
	}
	for session, want := range map[string][]string{
		releasedLive: foldedCalls("live:1", "live:2"), releasedGone: foldedCalls("gone:1", "gone:2"),
	} {
		if got := codexCalls(t, db, session); !reflect.DeepEqual(got, want) {
			t.Fatalf("codex calls = %v, want %v", got, want)
		}
	}
}

// rescannedCodexPages 是采集器从头重读一份日志时发来的几页:先落会话,再落换了编号的调用,最后一页带累计值和进度。
// 日志里没有调用时只有最后一页。
func rescannedCodexPages(natives ...string) []usage.IngestBatch {
	return rescannedCodexPagesFrom(timeFromMicros(1000), natives...)
}

func rescannedCodexPagesFrom(at time.Time, natives ...string) []usage.IngestBatch {
	session := usage.Session{ID: releasedLive, SourceID: usage.SourceCodex, NativeID: "live",
		CaptureLevel: usage.CaptureLevelSessionOnly, StartedAt: at, EndedAt: at}
	final := usage.IngestBatch{Status: usage.CollectStatusComplete, Sessions: []usage.Session{session},
		Checkpoint: &usage.CollectorCheckpoint{CollectorID: usage.SourceCodex, Scope: releasedLive, Cursor: "{}", UpdatedAt: at}}
	if len(natives) == 0 {
		return []usage.IngestBatch{final}
	}
	final.Sessions[0].MessageCount, final.Sessions[0].CaptureLevel = 2, usage.CaptureLevelRequestInferred
	calls := usage.IngestBatch{Status: usage.CollectStatusComplete}
	for index, native := range natives {
		started := at.Add(time.Duration(index) * time.Second)
		calls.Requests = append(calls.Requests, usage.LogicalRequest{ID: releasedCall(native), SessionID: releasedLive,
			SourceID: usage.SourceCodex, NativeID: native, Model: "gpt", CaptureLevel: usage.CaptureLevelRequestInferred,
			StartedAt: started, EndedAt: started, TokenUsage: usage.TokenUsage{InputNonCached: usage.Int64(7)}})
	}
	return []usage.IngestBatch{{Status: usage.CollectStatusComplete, Sessions: []usage.Session{session}}, calls, final}
}

// sessionTotals 写出会话的累计条数和时长。
func sessionTotals(t *testing.T, db *Store, id string) string {
	t.Helper()
	detail, err := db.GetSession(context.Background(), id, nil)
	if err != nil {
		t.Fatal(err)
	}
	session := detail.Summary.Session
	return fmt.Sprintf("%d messages in %s", session.MessageCount, session.EndedAt.Sub(session.StartedAt))
}

// 日志被重新解析的会话整份换成新编号的记录,而且只换一次;日志已经不在的会话不受影响。
func TestRescannedCodexSessionReplacesItsOldCalls(t *testing.T) {
	seedLegacyDatabase(t, releasedVersionStatements()...)
	db := convertForTest(t)
	if err := db.WarmBucketCache(context.Background(), "UTC"); err != nil {
		t.Fatal(err)
	}
	ingestForTest(t, db, rescannedCodexPages("live:1", "live:3", "live:5")...)
	if totals := sessionTotals(t, db, releasedLive); totals != "2 messages in 0s" {
		t.Fatalf("rescanned session has %s, want the new totals", totals)
	}
	// 之后的增量只带新增的调用,前面的不能再被撤一遍。
	ingestForTest(t, db, rescannedCodexPages("live:7")...)
	if got, want := codexCalls(t, db, releasedLive), foldedCalls("live:1", "live:3", "live:5", "live:7"); !reflect.DeepEqual(got, want) {
		t.Fatalf("rescanned calls = %v, want %v", got, want)
	}
	if got, want := codexCalls(t, db, releasedGone), foldedCalls("gone:1", "gone:2"); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls without a log = %v, want %v", got, want)
	}
	incremental := dumpUsageBuckets(t, db)
	rebuildAllBucketsForTest(t, db)
	if full := dumpUsageBuckets(t, db); !reflect.DeepEqual(incremental, full) {
		t.Fatalf("buckets after replacement:\n%v\nfull rebuild:\n%v", incremental, full)
	}
}

// 没等到新编号的调用就不能撤旧的:重读可能半路失败,日志也可能只剩开头,旧调用那时是仅有的一份。
func TestCodexRescanKeepsOldCallsUntilNewOnesArrive(t *testing.T) {
	for name, scenario := range map[string]struct {
		pages []usage.IngestBatch
		later time.Time // 下一次扫描带来的 live:3 的时刻
		want  []string  // 那次扫描之后应有的调用
	}{
		"scan failed after the session page": {rescannedCodexPages("live:3")[:1], timeFromMicros(1000), []string{"live:3"}},
		// 日志里已经没有旧的那些调用,之后追加的与它们不是同一批。
		"log without calls": {rescannedCodexPages(), timeFromMicros(4000000000), []string{"live:1", "live:2", "live:3"}},
	} {
		t.Run(name, func(t *testing.T) {
			seedLegacyDatabase(t, releasedVersionStatements()...)
			db := convertForTest(t)
			ingestForTest(t, db, scenario.pages...)
			if got, want := codexCalls(t, db, releasedLive), foldedCalls("live:1", "live:2"); !reflect.DeepEqual(got, want) {
				t.Fatalf("calls = %v, want the old ones %v", got, want)
			}
			if totals := sessionTotals(t, db, releasedLive); totals != "9 messages in 2ms" {
				t.Fatalf("session has %s, want the old totals", totals)
			}
			ingestForTest(t, db, rescannedCodexPagesFrom(scenario.later, "live:3")...)
			if got, want := codexCalls(t, db, releasedLive), foldedCalls(scenario.want...); !reflect.DeepEqual(got, want) {
				t.Fatalf("calls after the next scan = %v, want %v", got, want)
			}
		})
	}
}

// 续写过的会话有好几份日志,读到哪份都不动它之前的旧调用:前面的日志可能已经不在,旧调用是仅有的一份。
// 先读到哪份、重读多少遍,结果都一样。
func TestEachLogKeepsTheCallsBeforeIt(t *testing.T) {
	first := rescannedCodexPages("live:3", "live:5")
	second := rescannedCodexPagesFrom(timeFromMicros(2000000000), "live:7")
	for name, scenario := range map[string]struct {
		logs [][]usage.IngestBatch
		want []string
	}{
		"first log is gone":      {[][]usage.IngestBatch{second}, []string{"live:1", "live:7"}},
		"first log read last":    {[][]usage.IngestBatch{second, first}, []string{"live:3", "live:5", "live:7"}},
		"first log read first":   {[][]usage.IngestBatch{first, second}, []string{"live:3", "live:5", "live:7"}},
		"later log has no calls": {[][]usage.IngestBatch{rescannedCodexPages(), first}, []string{"live:3", "live:5"}},
	} {
		t.Run(name, func(t *testing.T) {
			seedLegacyDatabase(t, releasedVersionStatements()...)
			db := convertForTest(t)
			if err := db.WarmBucketCache(context.Background(), "UTC"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				for _, pages := range scenario.logs {
					ingestForTest(t, db, pages...)
				}
				if got, want := codexCalls(t, db, releasedLive), foldedCalls(scenario.want...); !reflect.DeepEqual(got, want) {
					t.Fatalf("calls = %v, want %v", got, want)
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

// 换编号的只有 Codex 日志里的调用;遥测写进同一会话的调用没有第二份,不能一起撤掉。
func TestRescannedCodexSessionKeepsCallsFromOtherSources(t *testing.T) {
	seedLegacyDatabase(t, releasedVersionStatements()...)
	db := convertForTest(t)
	reported := namedCallBatch("reported", "reported-attempt", 9)
	reported.Sessions, reported.Requests[0].SessionID = nil, releasedLive
	reported.Requests[0].SourceID, reported.Attempts[0].SourceID = "otel", "otel"
	reported.Attempts[0].EndedAt = reported.Attempts[0].EndedAt.Add(time.Second)
	ingestForTest(t, db, reported)
	before := requestForTest(t, db, "reported")
	// 先读到的那份从遥测调用进行到一半时开始:它跨过这一刻,但不是被改写过的旧调用。
	ingestForTest(t, db, rescannedCodexPagesFrom(callAt.Add(time.Second), "live:5")...)
	ingestForTest(t, db, rescannedCodexPages("live:3")...)
	after := requestForTest(t, db, "reported")
	if !reflect.DeepEqual(after.Summary, before.Summary) || !reflect.DeepEqual(after.Attempts, before.Attempts) {
		t.Fatalf("reported call = %+v, want %+v", after, before)
	}
	want := append(foldedCalls("live:3", "live:5"), "reported")
	if got := codexCalls(t, db, releasedLive); !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

// 编号不是指纹的会话也要能记进待替换名单,不能让整个转换失败。
func TestConvertReleasedVersionAcceptsPlainSessionIDs(t *testing.T) {
	seedLegacyDatabase(t, `DROP TABLE codex_durable_usage_done`, `INSERT INTO sessions(id,canonical_id,source_tool,native_id,
		models_json,capture_level,started_at,ended_at) VALUES ('plain','plain','codex','plain','[]','session_only',1000,1000)`)
	if marked := rowCount(t, convertForTest(t), "superseded_sessions WHERE session='plain'"); marked != 1 {
		t.Fatalf("%d sessions marked as superseded, want the plain one", marked)
	}
}

// 已经执行过那次清空的库里都是新编号,重扫照常归并,不撤任何记录。
func TestConvertCurrentVersionNeverReplacesSessions(t *testing.T) {
	seedLegacyDatabase(t, releasedVersionStatements()[1:]...)
	if marked := rowCount(t, convertForTest(t), "superseded_sessions"); marked != 0 {
		t.Fatalf("%d sessions marked as superseded", marked)
	}
}

// 0.1.0 之前的库没有 cost_source 列,也能直接转换;已定价的行来源留空,读取方把空来源当精选价。
func TestConvertLegacyUsageFromOlderLayout(t *testing.T) {
	seedLegacyDatabase(t, `ALTER TABLE network_attempts DROP COLUMN cost_source`, `DROP TABLE codex_durable_usage_done`)
	db := convertForTest(t)
	attempts := requestForTest(t, db, legacyRequest).Attempts
	if len(attempts) != 1 || attempts[0].CostSource != "" || !attempts[0].CostCovered || *attempts[0].CostMicroUSD != 7 {
		t.Fatalf("attempts = %#v", attempts)
	}
}
