package reqdiag

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func failure(client string, class Class) Summary {
	return Summary{Client: client, Class: class, Status: 502, Error: "boom"}
}

func TestRecorderKeepsRecentFailuresPerClient(t *testing.T) {
	recorder := NewRecorder()
	for i := 0; i < ringCapacity+10; i++ {
		item := failure(ClientClaudeCode, ClassConnectFailed)
		item.RequestID = fmt.Sprintf("req-%d", i)
		recorder.Record(item)
		recorder.Record(Summary{Client: ClientClaudeCode, Class: ClassOK, Status: 200})
		recorder.Record(Summary{Client: ClientClaudeCode, Class: ClassClientCancelled})
	}
	recorder.Record(failure(ClientCodex, ClassRateLimited))
	recent := recorder.Recent(ClientClaudeCode)
	if len(recent) != ringCapacity {
		t.Fatalf("环形缓冲应只保留最近 %d 条失败: %d", ringCapacity, len(recent))
	}
	if recent[0].RequestID != fmt.Sprintf("req-%d", ringCapacity+9) || recent[ringCapacity-1].RequestID != "req-10" {
		t.Fatalf("应按新到旧返回最近的失败: first=%s last=%s", recent[0].RequestID, recent[ringCapacity-1].RequestID)
	}
	if codex := recorder.Recent(ClientCodex); len(codex) != 1 || codex[0].Class != ClassRateLimited {
		t.Fatalf("各客户端互不干扰: %#v", codex)
	}
	if empty := recorder.Recent(ClientCursor); empty == nil || len(empty) != 0 {
		t.Fatalf("没有失败时返回空切片而不是 nil: %#v", empty)
	}
}

func TestRecorderRedactsOnRecordAndOnOutput(t *testing.T) {
	recorder := NewRecorder()
	recorder.SetSecretSource(func() []string { return []string{"", "config-secret-value"} })
	item := failure(ClientCodex, ClassAuthInvalid)
	item.Error = "per-request-secret config-secret-value"
	recorder.Record(item, "per-request-secret", "")
	got := recorder.Recent(ClientCodex)[0].Error
	if got != "[REDACTED] [REDACTED]" {
		t.Fatalf("记录时与输出时都要脱敏: %q", got)
	}
}

type wedgedWriter struct {
	entered chan struct{}
	release chan struct{}
}

func (writer *wedgedWriter) writeLines([]byte, int) error {
	select {
	case writer.entered <- struct{}{}:
	default:
	}
	<-writer.release
	return nil
}

// 文件 sink 卡死时请求路径绝不阻塞:队列满即丢弃并计数(参照 bidi wedged actor 手法)。
func TestRecorderSinkFullDropsWithoutBlocking(t *testing.T) {
	recorder := NewRecorder()
	wedged := &wedgedWriter{entered: make(chan struct{}, 1), release: make(chan struct{})}
	recorder.startSinkWith(SinkOptions{}, wedged)
	t.Cleanup(func() {
		close(wedged.release)
		recorder.stopSink()
	})
	recorder.Record(failure(ClientCursor, ClassUpstreamError))
	select {
	case <-wedged.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("sink 未开始写入")
	}
	done := make(chan struct{})
	go func() {
		for i := 0; i < sinkQueueCapacity*2; i++ {
			recorder.Record(failure(ClientCursor, ClassUpstreamError))
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("sink 卡死时 Record 被阻塞")
	}
	if dropped := recorder.Dropped(); dropped != sinkQueueCapacity {
		t.Fatalf("队列满后应丢弃并计数: dropped=%d", dropped)
	}
	if len(recorder.Recent(ClientCursor)) != ringCapacity {
		t.Fatal("丢弃只影响文件 sink,环形缓冲照常记录")
	}
}

type fakeClock struct{ now time.Time }

func (clock *fakeClock) Now() time.Time { return clock.now }

type memoryLines struct{ lines int }

func (memory *memoryLines) writeLines(_ []byte, lines int) error {
	memory.lines += lines
	return nil
}

func TestAppLogFailureLinesThrottledPerClass(t *testing.T) {
	clock := &fakeClock{now: time.Unix(1_700_000_000, 0)}
	var appLines []string
	worker := newSinkWorker(NewRecorder(), SinkOptions{
		AppLog: func(line string) { appLines = append(appLines, line) }, Now: clock.Now,
	}, &memoryLines{})
	worker.handleBatch([]Summary{
		failure(ClientClaudeCode, ClassConnectFailed), failure(ClientClaudeCode, ClassConnectFailed),
		{Client: ClientClaudeCode, Class: ClassOK, Status: 200},
		{Client: ClientClaudeCode, Class: ClassClientCancelled},
		failure(ClientClaudeCode, ClassRateLimited), failure(ClientCodex, ClassConnectFailed),
		failure(ClientClaudeCode, ClassConnectFailed),
	})
	if len(appLines) != 3 {
		t.Fatalf("每个 (client,class) 窗口内只写 1 行,成功与客户端取消不写: %d %q", len(appLines), appLines)
	}
	if !strings.Contains(appLines[0], "client=claude-code") || !strings.Contains(appLines[0], "class=connect_failed") {
		t.Fatalf("失败行缺少客户端与分类: %q", appLines[0])
	}
	clock.now = clock.now.Add(appLogThrottleWindow - time.Second)
	worker.handleBatch([]Summary{failure(ClientClaudeCode, ClassConnectFailed)})
	if len(appLines) != 3 {
		t.Fatalf("窗口未过不应再写: %q", appLines)
	}
	clock.now = clock.now.Add(2 * time.Second)
	worker.handleBatch([]Summary{failure(ClientClaudeCode, ClassConnectFailed)})
	if len(appLines) != 4 || !strings.Contains(appLines[3], "suppressed=3") {
		t.Fatalf("窗口过后再写 1 行并附抑制计数: %q", appLines)
	}
}
