package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"cursor/internal/logger"
)

// fakeClock 是可手动推进的时钟,限频窗口不依赖真实时间。
type fakeClock struct{ at time.Time }

func (clock *fakeClock) now() time.Time { return clock.at }

func (clock *fakeClock) advance(step time.Duration) { clock.at = clock.at.Add(step) }

func newRecordingLog() (*frontendErrorLog, *fakeClock, *[]string) {
	clock := &fakeClock{at: time.Date(2026, 10, 8, 9, 0, 0, 0, time.UTC)}
	lines := &[]string{}
	log := newFrontendErrorLog(clock.now, func(line string) { *lines = append(*lines, line) })
	return log, clock, lines
}

func sampleReport(message string) FrontendErrorReport {
	return FrontendErrorReport{Kind: "vue", Message: message, Stack: "at f (app.js:1:1)", Info: "render function", Route: "/models"}
}

// TestFrontendErrorDedupesWithinWindow 钉住去重:同一内容 60 秒内只记一行,窗口过后再记并带被抑制条数。
func TestFrontendErrorDedupesWithinWindow(t *testing.T) {
	log, clock, lines := newRecordingLog()
	log.record(sampleReport("boom"))
	clock.advance(30 * time.Second)
	log.record(sampleReport("boom"))
	if len(*lines) != 1 {
		t.Fatalf("60 秒内同一内容应只记 1 行,实际 %d 行: %q", len(*lines), *lines)
	}
	clock.advance(frontendErrorWindow)
	log.record(sampleReport("boom"))
	if len(*lines) != 2 || !strings.HasSuffix((*lines)[1], " suppressed=1") {
		t.Fatalf("窗口过后应再记一行并带 suppressed=1,实际 %q", *lines)
	}
}

// TestFrontendErrorGlobalRateLimit 钉住全局限频:每分钟最多 20 行,超出的计入下一行的 suppressed。
func TestFrontendErrorGlobalRateLimit(t *testing.T) {
	log, clock, lines := newRecordingLog()
	for index := 0; index < frontendErrorBurst+5; index++ {
		log.record(sampleReport(fmt.Sprintf("distinct %d", index)))
	}
	if len(*lines) != frontendErrorBurst {
		t.Fatalf("每分钟应最多 %d 行,实际 %d 行", frontendErrorBurst, len(*lines))
	}
	clock.advance(frontendErrorWindow)
	log.record(sampleReport("after window"))
	last := (*lines)[len(*lines)-1]
	if !strings.Contains(last, `message="after window"`) || !strings.HasSuffix(last, " suppressed=5") {
		t.Fatalf("窗口过后应恢复记录并带 suppressed=5,实际 %q", last)
	}
}

// TestFrontendErrorLineIsSingleEscapedLine 钉住行格式:外来字段用 %q 转义,换行伪造不出新的日志行。
func TestFrontendErrorLineIsSingleEscapedLine(t *testing.T) {
	log, _, lines := newRecordingLog()
	log.record(FrontendErrorReport{
		Kind:    "error",
		Message: "first\n2026-10-08T09:00:00Z ERR forged line",
		Stack:   "at a (x.js:1:1)\nat b (y.js:2:2)",
		Route:   "/relay",
	})
	if len(*lines) != 1 {
		t.Fatalf("应记 1 行,实际 %d", len(*lines))
	}
	line := (*lines)[0]
	if strings.ContainsAny(line, "\r\n") {
		t.Fatalf("日志行含原始换行: %q", line)
	}
	want := `[frontend] kind=error route="/relay" info="" message="first\n2026-10-08T09:00:00Z ERR forged line" stack="at a (x.js:1:1)\nat b (y.js:2:2)"`
	if line != want {
		t.Fatalf("行格式不符:\n实际 %s\n期望 %s", line, want)
	}
}

// TestFrontendErrorSkipsEmptyReport 钉住空上报不写行:没有 message 也没有 stack 的记录没有排障价值。
func TestFrontendErrorSkipsEmptyReport(t *testing.T) {
	log, _, lines := newRecordingLog()
	log.record(FrontendErrorReport{Kind: "vue", Route: "/relay"})
	if len(*lines) != 0 {
		t.Fatalf("空上报不应写行,实际 %q", *lines)
	}
}

// TestFrontendErrorLineRedactsKey 是脱敏的端到端钉子:Key 样本经完整上报链路后不得出现在日志行里。
func TestFrontendErrorLineRedactsKey(t *testing.T) {
	log, _, lines := newRecordingLog()
	const key = "sk-ant-api03-RealLookingKey0123456789"
	log.record(FrontendErrorReport{Kind: "unhandledrejection", Message: "save failed for " + key, Stack: "Bearer " + key})
	if len(*lines) != 1 || strings.Contains((*lines)[0], key) || strings.Contains((*lines)[0], "RealLookingKey") {
		t.Fatalf("Key 出现在日志行里: %q", *lines)
	}
}

type errorLineRecorder struct {
	mu    sync.Mutex
	lines []string
}

func (recorder *errorLineRecorder) Enabled(context.Context, slog.Level) bool { return true }
func (recorder *errorLineRecorder) WithAttrs([]slog.Attr) slog.Handler       { return recorder }
func (recorder *errorLineRecorder) WithGroup(string) slog.Handler            { return recorder }

func (recorder *errorLineRecorder) Handle(_ context.Context, record slog.Record) error {
	if record.Level < slog.LevelError {
		return nil
	}
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.lines = append(recorder.lines, record.Message)
	return nil
}

// TestReportFrontendErrorWritesErrorLevelLog 钉住桥接方法的默认出口:经 logger.Errorf 写 error 级、带 [frontend] 前缀。
func TestReportFrontendErrorWritesErrorLevelLog(t *testing.T) {
	logger.Init()
	previous := slog.Default()
	recorder := &errorLineRecorder{}
	slog.SetDefault(slog.New(recorder))
	t.Cleanup(func() { slog.SetDefault(previous) })

	service := NewWindowService()
	service.ReportFrontendError(sampleReport("render exploded"))
	service.ReportFrontendError(sampleReport("render exploded"))

	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	if len(recorder.lines) != 1 || !strings.HasPrefix(recorder.lines[0], "[frontend] kind=vue ") {
		t.Fatalf("应写 1 行 error 级 [frontend] 日志(第二次被去重),实际 %q", recorder.lines)
	}
}
