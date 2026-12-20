package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cursor/internal/appdata"
	"cursor/internal/usage"
)

//go:embed testdata/legacy_usage.sql
var legacyDatabaseSchema string

// 夹具里的编号都是旧库里真实出现过的形态:Claude/Codex 是 sha256,实时遥测是原样文本。
var (
	legacySession  = usage.CanonicalSessionID(usage.SourceClaude, "session")
	legacyChild    = usage.CanonicalSessionID(usage.SourceClaude, "child")
	legacyRequest  = usage.ComputeArtifactID([]byte("request"))
	legacyGrown    = usage.ComputeArtifactID([]byte("grown"))
	legacyOtel     = "req_011CW9"
	legacySnapshot = "sha256:" + strings.Repeat("5", 64)
)

// seedLegacyDatabase 在隔离的主目录里造一份旧布局的 usage.db,返回一个还在的日志文件路径。
func seedLegacyDatabase(t *testing.T, extra ...string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	log := filepath.Join(home, "live.jsonl")
	if err := os.WriteFile(log, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(appdata.UsageDataRootPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	db := openLegacyForTest(t)
	statements := append([]string{"PRAGMA journal_mode=WAL", legacyDatabaseSchema}, legacyFixtureStatements(log)...)
	for _, statement := range append(statements, extra...) {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return log
}

func legacyFixtureStatements(log string) []string {
	const sessionColumns = `INSERT INTO sessions(id,canonical_id,source_tool,native_id,parent_id,project,working_dir,
		message_count,user_message_count,active_seconds,primary_model,models_json,status,capture_level,started_at,ended_at,output_reasoning) VALUES `
	const requestColumns = `INSERT INTO logical_requests(id,canonical_id,session_id,source_tool,native_id,model,status,
		capture_level,started_at,ended_at,input_non_cached,output_non_reasoning) VALUES `
	const attemptColumns = `INSERT INTO network_attempts(id,canonical_id,request_id,source_tool,model,attempt_number,error,
		capture_level,started_at,ended_at,input_non_cached,output_non_reasoning,cost_micro_usd,cost_covered,pricing_snapshot_id,cost_source) VALUES `
	inferred := legacyInferredAttemptID
	return []string{
		`INSERT INTO pricing_snapshots VALUES ('` + legacySnapshot + `','v1',1,'{}','',2)`,
		sessionColumns + `('` + legacySession + `','s','claude-code','native-s',NULL,'vibeone','/w',3,2,5,'opus','["opus","haiku"]','done','request_reported',100,900,0),
			('` + legacyChild + `','c','claude-code','native-c','` + legacySession + `','vibeone','/w',0,0,0,'','null','','session_only',200,200,NULL)`,
		requestColumns + `('` + legacyRequest + `','r','` + legacySession + `','claude-code','call:msg_1','opus','ok','request_reported',100,160,10,20),
			('` + legacyGrown + `','g','` + legacySession + `','claude-code','call:msg_2','opus','ok','request_reported',300,400,30,40),
			('` + legacyOtel + `','o',NULL,'claude-code','` + legacyOtel + `','opus','','transport_full',500,500,NULL,NULL)`,
		attemptColumns + `('` + inferred(legacyRequest) + `','a','` + legacyRequest + `','claude-code','opus',1,'','request_inferred',100,160,10,20,7,1,'` + legacySnapshot + `','catalog'),
			('` + inferred(legacyGrown) + `','b','` + legacyGrown + `','claude-code','opus',1,'','request_inferred',300,350,3,4,NULL,0,NULL,''),
			('real-retry','x','` + legacyGrown + `','claude-code','opus',2,'boom','transport_full',310,420,30,40,NULL,0,NULL,'')`,
		`INSERT INTO collector_cursors(collector_id,scope,source_tool,cursor,path,offset,tail_hash,updated_at) VALUES
			('claude-code','live','claude-code','{"version":1}','` + log + `',3,'tail',1),
			('claude-code','gone','claude-code','{"version":1}','` + log + `.gone',3,'tail',1)`,
		`INSERT INTO legacy_usage_daily(id,provenance_key,source_tool,usage_date,timezone,provider_calls,input_non_cached,imported_at)
			VALUES ('daily','k','vibeone-legacy','2026-01-02','UTC',9,70,1)`,
		`INSERT INTO tombstones(entity_type,canonical_id,deleted_at) VALUES ('session','` + legacyRequest + `',1),('artifact','` + legacyRequest + `',1)`,
		`INSERT INTO settings(key,value_json,revision,updated_at) VALUES ('usage','{"a":1}',4,1),('raw_body_cursor:x','{}',1,1)`,
		`INSERT INTO usage_event_journal(cursor,name,payload_json,created_at) VALUES (41,'usage:updated','{}',1)`,
		`DELETE FROM usage_event_journal`,
	}
}

func convertForTest(t *testing.T) *Store {
	t.Helper()
	if err := ConvertLegacyUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	db := openPathForTest(t, appdata.UsageDatabasePath())
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// openLegacyForTest 像旧版本那样以读写方式打开旧库。
func openLegacyForTest(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteDSN(canonicalDatabasePath(appdata.UsageLegacyDatabasePath())))
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func requireMissing(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s should not exist: %v", path, err)
		}
	}
}
