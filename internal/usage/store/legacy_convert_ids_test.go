package store

import (
	"testing"

	"cursor/internal/usage"
)

// telemetryCallStatements 造一次实时遥测记下的调用:编号是对方给的原样文本,原生编号与它相同。
func telemetryCallStatements(id string) []string {
	quoted := sqlText(id)
	return []string{`INSERT INTO sessions(id,canonical_id,source_tool,native_id,models_json,capture_level,started_at,ended_at)
		VALUES (` + quoted + `,` + quoted + `,'otel',` + quoted + `,'[]','transport_full',600,600)`,
		`INSERT INTO logical_requests(id,canonical_id,session_id,source_tool,native_id,model,capture_level,started_at,ended_at)
		VALUES (` + quoted + `,` + quoted + `,` + quoted + `,'otel',` + quoted + `,'opus','transport_full',600,600)`}
}

// sqlText 把文本写成十六进制字面量再转回文本,引号和 NUL 都不用转义。
func sqlText(text string) string {
	const digits = "0123456789abcdef"
	encoded := make([]byte, 0, 2*len(text))
	for index := range len(text) {
		encoded = append(encoded, digits[text[index]>>4], digits[text[index]&15])
	}
	return "CAST(x'" + string(encoded) + "' AS TEXT)"
}

// 遥测的编号是对方给的自由文本:像数字的会折成指纹,原生编号就得留着;夹着 NUL 的不能被截断成同一个。
func TestConvertKeepsUnusualTelemetryIDs(t *testing.T) {
	ids := []string{"007", "1e5", "a\x00b", "a\x00c", "12\x00b", "12\x00c"}
	var statements []string
	for _, id := range ids {
		statements = append(statements, telemetryCallStatements(id)...)
	}
	seedLegacyDatabase(t, statements...)
	db := convertForTest(t)
	for _, id := range ids {
		request := requestForTest(t, db, id).Summary.Request
		if request.ID != usage.CompactID(id) || request.NativeID != id || request.SessionID != usage.CompactID(id) {
			t.Fatalf("converted %q = %q, native %q, session %q", id, request.ID, request.NativeID, request.SessionID)
		}
	}
}

// 直接落库的请求与转换来的同一条规则:只有能由原生编号算出来的编号才不另存原生编号。
func TestIngestKeepsTheNativeIDOfFoldedTelemetryIDs(t *testing.T) {
	db := openTestStore(t)
	batch := inferredCallBatch(10)
	batch.Requests[0].ID, batch.Requests[0].NativeID, batch.Attempts = "007", "007", nil
	ingestForTest(t, db, batch)
	if request := requestForTest(t, db, "007").Summary.Request; request.NativeID != "007" {
		t.Fatalf("stored native id = %q, want 007", request.NativeID)
	}
}
