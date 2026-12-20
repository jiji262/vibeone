package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

func TestConvertLegacyUsageLeavesTheOriginalUntouched(t *testing.T) {
	seedLegacyDatabase(t)
	before := fileDigest(t, appdata.UsageLegacyDatabasePath())
	convertForTest(t)
	if fileDigest(t, appdata.UsageLegacyDatabasePath()) != before {
		t.Fatal("conversion modified the original database")
	}
}

// 每一列由转换自己的对账逐行核对;这里确认应用读出来的样子,空值与 0 也要分得开。
func TestConvertLegacyUsageKeepsSessions(t *testing.T) {
	seedLegacyDatabase(t)
	detail, err := convertForTest(t).GetSession(context.Background(), legacySession, nil)
	if err != nil {
		t.Fatal(err)
	}
	summary, session := detail.Summary, detail.Summary.Session
	got := fmt.Sprintf("%s %s messages=%d models=%v reasoning=%d cached=%d requests=%d attempts=%d children=%v",
		session.NativeID, session.WorkingDir, session.MessageCount, session.Models, tokenValue(session.TokenUsage.OutputReasoning),
		tokenValue(session.TokenUsage.InputCacheRead), summary.Requests, summary.Attempts, detail.ChildSessionIDs)
	want := "native-s /w messages=3 models=[opus haiku] reasoning=0 cached=-1 requests=2 attempts=3 children=[" +
		usage.CompactID(legacyChild) + "]"
	if got != want {
		t.Fatalf("converted session:\n%s\nwant:\n%s", got, want)
	}
}

func TestConvertLegacyUsageKeepsRequestsAndAttempts(t *testing.T) {
	seedLegacyDatabase(t)
	db := convertForTest(t)
	for id, want := range map[string]string{
		legacyRequest: "native= session=true | inferred in=10 cost=7 covered=true catalog",
		legacyGrown:   "native= session=true | inferred in=3 cost=-1 covered=false  | real-retry boom in=30 cost=-1 covered=false ",
		legacyOtel:    "native=" + legacyOtel + " session=false",
	} {
		detail := requestForTest(t, db, id)
		request := detail.Summary.Request
		got := fmt.Sprintf("native=%s session=%v", request.NativeID, request.SessionID == usage.CompactID(legacySession))
		for _, item := range detail.Attempts {
			name := strings.TrimSpace(item.ID + " " + item.Error)
			if usage.IsRequestInferredAttempt(item) {
				name = "inferred"
			}
			got += fmt.Sprintf(" | %s in=%d cost=%d covered=%v %s", name, tokenValue(item.TokenUsage.InputNonCached),
				tokenValue(item.CostMicroUSD), item.CostCovered, item.CostSource)
		}
		if got != want {
			t.Errorf("converted request:\n%s\nwant:\n%s", got, want)
		}
	}
}

// 报错的搜索文档不从旧库搬,由转换来的 attempt 重建。
func TestConvertLegacyUsageMakesErrorsSearchable(t *testing.T) {
	seedLegacyDatabase(t)
	found, err := convertForTest(t).Search(context.Background(), usage.SearchQuery{Text: "boom", Filter: usage.DashboardFilter{
		FromUTC: time.UnixMicro(0).UTC(), ToUTC: callAt, Timezone: "UTC", PricingMode: usage.PricingModeSnapshot}})
	if err != nil || len(found.Items) != 1 || found.Items[0].EntityID != "real-retry" {
		t.Fatalf("search for the converted error = %#v, %v", found, err)
	}
}

// 扫描进度、设置与事件序号跟着走;文件已经不在的进度和退役的游标不搬。
func TestConvertLegacyUsageKeepsCollectorState(t *testing.T) {
	log := seedLegacyDatabase(t)
	db := convertForTest(t)
	checkpoints, err := db.ListCheckpoints(context.Background(), "claude-code")
	if err != nil || len(checkpoints) != 1 || checkpoints["live"].Cursor != `{"version":1}` || checkpoints["live"].Path != log {
		t.Fatalf("checkpoints = %#v, %v", checkpoints, err)
	}
	if rows := rowCount(t, db, "settings WHERE key IN ('usage','raw_body_cursor:x')"); rows != 1 {
		t.Fatalf("settings rows = %d, want only the usage row", rows)
	}
	ingestForTest(t, db, mergeEvidenceBatch(callAt))
	var cursor int64
	if err := db.db.QueryRow("SELECT MIN(cursor) FROM usage_event_journal").Scan(&cursor); err != nil || cursor != 42 {
		t.Fatalf("next event cursor = %d, %v; want to continue after 41", cursor, err)
	}
}

// 删除过的数据不能因为转换又被扫回来:会话、请求的墓碑换成账本的编号,原文的墓碑保持原样。
func TestConvertLegacyUsageKeepsTombstones(t *testing.T) {
	seedLegacyDatabase(t)
	tombstones, err := convertForTest(t).ListTombstones(context.Background())
	if err != nil || len(tombstones) != 2 {
		t.Fatalf("tombstones = %v, %v", tombstones, err)
	}
	for _, id := range []string{usage.CompactID(legacyRequest), legacyRequest} {
		if _, found := tombstones[id]; !found {
			t.Fatalf("tombstones = %v, missing %s", tombstones, id)
		}
	}
}

// 归并、改价、再扫描都要认得转换来的编号,否则同一次调用会记成两次。
func TestIngestAfterConversionMergesIntoConvertedFacts(t *testing.T) {
	seedLegacyDatabase(t)
	db := convertForTest(t)
	at := time.UnixMicro(100).UTC()
	tokens := usage.TokenUsage{InputNonCached: usage.Int64(10), OutputNonReasoning: usage.Int64(20)}
	rescanned := usage.IngestBatch{Status: usage.CollectStatusComplete,
		Requests: []usage.LogicalRequest{{ID: legacyRequest, SessionID: legacySession, SourceID: usage.SourceClaude,
			NativeID: "call:msg_1", Model: "opus", Status: "ok", CaptureLevel: usage.CaptureLevelRequestReported,
			StartedAt: at, EndedAt: at.Add(60 * time.Microsecond), TokenUsage: tokens}},
		Attempts: []usage.NetworkAttempt{{ID: usage.RequestInferredAttemptID(legacyRequest), RequestID: legacyRequest,
			SourceID: usage.SourceClaude, Model: "opus", AttemptNumber: 1, CaptureLevel: usage.CaptureLevelRequestInferred,
			StartedAt: at, EndedAt: at.Add(60 * time.Microsecond), TokenUsage: tokens}}}
	installFactWriteProbe(t, db)
	ingestForTest(t, db, rescanned)
	if writes := rowCount(t, db, "fact_write_probe"); writes != 0 {
		t.Fatalf("rescanning converted facts caused %d row writes", writes)
	}
}

func TestConvertLegacyUsageLeavesExistingLedgerAlone(t *testing.T) {
	seedLegacyDatabase(t)
	ledger := openPathForTest(t, appdata.UsageDatabasePath())
	ingestForTest(t, ledger, mergeEvidenceBatch(callAt))
	if err := ledger.Close(); err != nil {
		t.Fatal(err)
	}
	before := fileDigest(t, appdata.UsageDatabasePath())
	if err := ConvertLegacyUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fileDigest(t, appdata.UsageDatabasePath()) != before {
		t.Fatal("conversion replaced an existing ledger")
	}
}

// 转换期间账本已经由别的进程建好:不能拿转换的结果顶掉它。
func TestConversionNeverReplacesALedgerThatAppearedMeanwhile(t *testing.T) {
	seedLegacyDatabase(t)
	if err := buildConvertedLedger(context.Background()); err != nil {
		t.Fatal(err)
	}
	appeared := []byte("ledger written by another process")
	if err := os.WriteFile(appdata.UsageDatabasePath(), appeared, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishConvertedLedger(); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("publishing over an existing ledger = %v", err)
	}
	if kept, err := os.ReadFile(appdata.UsageDatabasePath()); err != nil || !bytes.Equal(kept, appeared) {
		t.Fatalf("existing ledger = %q, %v", kept, err)
	}
}

// 只删了账本主文件、日志还在:日志不清掉就会被重放进刚发布的账本。
func TestConvertLegacyUsageDropsLogsOfAVanishedLedger(t *testing.T) {
	seedLegacyDatabase(t)
	vanished := filepath.Join(t.TempDir(), "ledger.db")
	ledger := openPathForTest(t, vanished)
	defer ledger.Close()
	ingestForTest(t, ledger, mergeEvidenceBatch(callAt))
	log, err := os.ReadFile(vanished + "-wal")
	if err != nil || len(log) == 0 {
		t.Fatalf("log of the vanished ledger = %d bytes, %v", len(log), err)
	}
	if err := os.WriteFile(appdata.UsageDatabasePath()+"-wal", log, 0o600); err != nil {
		t.Fatal(err)
	}
	if requests := rowCount(t, convertForTest(t), "logical_requests"); requests != 3 {
		t.Fatalf("converted ledger has %d requests, want the 3 from the original database", requests)
	}
}

func TestConvertLegacyUsageWithoutLegacyDatabaseDoesNothing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := ConvertLegacyUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	requireMissing(t, appdata.UsageDatabasePath())
}

// 旧版本第一次建库时被杀,会留下没有任何表的文件:没有东西可转,不能从此一直卡在转换失败。
func TestConvertIgnoresALegacyDatabaseWithoutTables(t *testing.T) {
	for name, statement := range map[string]string{"empty file": "SELECT 1", "header only": "PRAGMA journal_mode=WAL"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			if err := os.MkdirAll(appdata.UsageDataRootPath(), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(appdata.UsageLegacyDatabasePath(), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			db := openLegacyForTest(t)
			if _, err := db.Exec(statement); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if err := ConvertLegacyUsage(context.Background()); err != nil {
				t.Fatal(err)
			}
			requireMissing(t, appdata.UsageDatabasePath())
		})
	}
}

// 建账本时被杀只留下空文件,里面没有任何记录:照样要转换旧库,不能当成已经有账本。
func TestConvertReplacesAnEmptyLedgerFile(t *testing.T) {
	seedLegacyDatabase(t)
	if err := os.WriteFile(appdata.UsageDatabasePath(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if requests := rowCount(t, convertForTest(t), "logical_requests"); requests != 3 {
		t.Fatalf("converted ledger has %d requests, want 3", requests)
	}
}

// 取消、对账失败都不能留下半成品,也不能让账本出现;旧库原样,下次从头再来。
func TestFailedConversionPublishesNothing(t *testing.T) {
	seedLegacyDatabase(t)
	before := fileDigest(t, appdata.UsageLegacyDatabasePath())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := ConvertLegacyUsage(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled conversion = %v", err)
	}
	requireMissing(t, appdata.UsageDatabasePath(), filepath.Join(appdata.UsageDataRootPath(), conversionTempName))
	if fileDigest(t, appdata.UsageLegacyDatabasePath()) != before {
		t.Fatal("canceled conversion modified the original database")
	}
	convertForTest(t)
}
