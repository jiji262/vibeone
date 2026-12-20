package store

import (
	"strings"
	"testing"

	"cursor/internal/usage"
)

// namedCallBatch 是同一会话里的一次调用;attempt 为空时用请求推导出来的那条,否则是遥测上报的。
func namedCallBatch(request, attempt string, tokens int64) usage.IngestBatch {
	batch := inferredCallBatch(tokens)
	batch.Requests[0].ID, batch.Requests[0].NativeID = request, request
	item := &batch.Attempts[0]
	item.ID, item.RequestID = usage.RequestInferredAttemptID(request), request
	if attempt != "" {
		item.ID, item.CaptureLevel = attempt, usage.CaptureLevelTransportFull
	}
	return batch
}

// attemptsForTest 把一个请求下的 attempt 写成「编号=输入用量」,推导出来的编号写成 inferred。
func attemptsForTest(t *testing.T, db *Store, request string) string {
	t.Helper()
	var parts []string
	for _, item := range requestForTest(t, db, request).Attempts {
		name := item.ID
		if usage.IsRequestInferredAttempt(item) {
			name = "inferred"
		}
		parts = append(parts, name+"="+strings.Repeat("|", int(tokenValue(item.TokenUsage.InputNonCached))))
	}
	return strings.Join(parts, " ")
}

func requireAttempts(t *testing.T, db *Store, want map[string]string) {
	t.Helper()
	for request, attempts := range want {
		if got := attemptsForTest(t, db, request); got != attempts {
			t.Errorf("attempts of %s = %q, want %q", request, got, attempts)
		}
	}
}

// 遥测的 attempt 编号是对方给的自由文本,可能与别的请求、与自己的请求重名。重名不能让它和请求推导出来的
// 那条混在一起:不论谁先到,两个请求各自的 attempt 都要在,后来的补充也只改到自己那条。
func TestAttemptNamedLikeARequestStaysSeparate(t *testing.T) {
	inferred, reported := namedCallBatch("q", "", 2), namedCallBatch("r", "q", 1)
	for name, batches := range map[string][]usage.IngestBatch{
		"inferred first": {inferred, reported}, "reported first": {reported, inferred},
		"reported again": {inferred, reported, reported}, "inferred again": {reported, inferred, inferred},
	} {
		t.Run(name, func(t *testing.T) {
			db := openTestStore(t)
			ingestForTest(t, db, batches...)
			requireAttempts(t, db, map[string]string{"q": "inferred=||", "r": "q=|"})
		})
	}
}

func TestAttemptNamedLikeItsOwnRequestIsReported(t *testing.T) {
	for _, id := range []string{"same", "5"} {
		db := openTestStore(t)
		second := namedCallBatch(id, id+"-retry", 3)
		second.Requests = nil
		ingestForTest(t, db, namedCallBatch(id, id, 1), namedCallBatch(id, "", 1), second)
		requireAttempts(t, db, map[string]string{id: id + "=| " + id + "-retry=|||"})
	}
}

// 转换按旧库的写法认出推导 attempt,重名的上报 attempt 原样留下,之后再收到它也只归并、不重复。
func TestConvertKeepsAttemptsNamedLikeRequests(t *testing.T) {
	const columns = `INSERT INTO network_attempts(id,canonical_id,request_id,source_tool,attempt_number,capture_level,
		started_at,ended_at,input_non_cached) VALUES `
	statements := append(telemetryCallStatements("call-q"), telemetryCallStatements("call-r")...)
	statements = append(statements, telemetryCallStatements("5")...)
	statements = append(statements,
		columns+`('`+legacyInferredAttemptID("call-q")+`','1','call-q','otel',1,'request_inferred',600,600,2)`,
		columns+`('call-q','2','call-r','otel',1,'transport_full',600,600,1)`,
		columns+`('5','3','5','otel',1,'transport_full',600,600,1)`)
	seedLegacyDatabase(t, statements...)
	db := convertForTest(t)
	want := map[string]string{"call-q": "inferred=||", "call-r": "call-q=|", "5": "5=|"}
	requireAttempts(t, db, want)
	again := namedCallBatch("call-r", "call-q", 1)
	again.Sessions, again.Requests = nil, nil
	ingestForTest(t, db, again)
	requireAttempts(t, db, want)
}
