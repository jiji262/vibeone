package store

import (
	"context"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/usagetest"
)

func observationForSubject(id, artifactID, subjectType, subjectID string) usage.Observation {
	return usage.Observation{ID: id, SourceID: usage.SourceCodex, SubjectType: subjectType,
		SubjectID: subjectID, Kind: "raw_json", ObservedAt: queryTestFilter().FromUTC.Add(time.Hour),
		CaptureLevel: usage.CaptureLevelRequestReported, ArtifactID: artifactID}
}

func observationOrigins(t *testing.T, db *Store, artifactID string) (int, map[string]int) {
	t.Helper()
	rows, err := db.db.Query(`SELECT entity_type,start_offset,end_offset FROM search_index_origins
		WHERE source_kind='observation' AND artifact_id=?`, artifactID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	owners := make(map[string]int)
	ranges := make(map[string]struct{})
	total := 0
	for rows.Next() {
		var entityType string
		var start, end int64
		if err := rows.Scan(&entityType, &start, &end); err != nil {
			t.Fatal(err)
		}
		owners[entityType]++
		ranges[string(rune(start))+"-"+string(rune(end))] = struct{}{}
		total++
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return total, owners
}

// makeObservations 为每个 request 各发一条 observation, 全部共享同一个 artifactID;
// syncSingletonSearchOriginTx 又给每条都配了 EndOffset=size 的整文件范围。于是含 N 个
// request 的会话文件会产生 N+1 条区间完全相同的 origin, 整文件被索引 N+1 遍。
// 真机实测: 单个 402338 字节的 artifact 上有 500 条 origin、只有 1 个不同区间。
//
// 搜索 SQL(search.go:230 searchStatement)没有 DISTINCT, 所以这还让一次匹配返回 N+1
// 条内容相同的命中, 各自归给不同 request —— 真正命中的是哪个 request 从未被定位。
// 结论: 每个 artifact 只保留一条 observation origin, 归属到 session。
func TestObservationSearchOriginsCollapsePerArtifact(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	artifact := incrementalArtifact("collapse-origin", time.Unix(100, 0).UTC())

	observations := []usage.Observation{
		observationForSubject("obs-session", artifact.ID, "session", "session-1"),
	}
	for _, requestID := range []string{"request-1", "request-2", "request-3", "request-4"} {
		observations = append(observations,
			observationForSubject("obs-"+requestID, artifact.ID, "request", requestID))
	}
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{artifact}, Observations: observations}); err != nil {
		t.Fatal(err)
	}

	total, owners := observationOrigins(t, db, artifact.ID)
	if total != 1 {
		t.Fatalf("observation origins = %d, want 1: %d 条 observation 共享同一 artifact, 整文件不该被索引 %d 遍",
			total, len(observations), total)
	}
	if owners["session"] != 1 {
		t.Fatalf("origin owners = %v, want the single origin attributed to the session", owners)
	}
}

// 没有 session observation 时仍必须留下恰好一条, 否则该文件彻底搜不到。
func TestObservationSearchOriginsKeepOneWithoutASession(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	artifact := incrementalArtifact("collapse-no-session", time.Unix(200, 0).UTC())

	observations := []usage.Observation{
		observationForSubject("obs-req-a", artifact.ID, "request", "request-1"),
		observationForSubject("obs-req-b", artifact.ID, "request", "request-2"),
	}
	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{artifact}, Observations: observations}); err != nil {
		t.Fatal(err)
	}

	if total, owners := observationOrigins(t, db, artifact.ID); total != 1 {
		t.Fatalf("observation origins = %d (%v), want exactly 1", total, owners)
	}
}

// 不同 artifact 之间互不影响。
func TestObservationSearchOriginsAreIndependentPerArtifact(t *testing.T) {
	usagetest.WithRawEvidence(t)
	db := openTestStore(t)
	seedQueryFacts(t, db)
	first := incrementalArtifact("collapse-first", time.Unix(300, 0).UTC())
	second := incrementalArtifact("collapse-second", time.Unix(400, 0).UTC())

	if err := db.Ingest(context.Background(), usage.IngestBatch{Status: usage.CollectStatusComplete,
		Artifacts: []usage.Artifact{first, second}, Observations: []usage.Observation{
			observationForSubject("obs-first-s", first.ID, "session", "session-1"),
			observationForSubject("obs-first-r", first.ID, "request", "request-1"),
			observationForSubject("obs-second-r", second.ID, "request", "request-2"),
		}}); err != nil {
		t.Fatal(err)
	}

	for _, artifact := range []usage.Artifact{first, second} {
		if total, owners := observationOrigins(t, db, artifact.ID); total != 1 {
			t.Fatalf("artifact %s origins = %d (%v), want 1", artifact.ID, total, owners)
		}
	}
}
