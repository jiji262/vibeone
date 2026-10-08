package bridge

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"time"

	"cursor/internal/logger"
)

const (
	// frontendErrorWindow 内同一内容只记一行,全局最多记 frontendErrorBurst 行:
	// 前端刷屏会把 Go 侧的关键日志挤出 app.log 的行数窗口。
	frontendErrorWindow      = time.Minute
	frontendErrorBurst       = 20
	frontendErrorKindUnknown = "unknown"
)

// frontendErrorKinds 是前端上报来源的闭集,其余值一律记为 unknown。
var frontendErrorKinds = map[string]bool{"vue": true, "error": true, "unhandledrejection": true}

// FrontendErrorReport 是前端上报的一条未处理错误。
type FrontendErrorReport struct {
	Kind    string `json:"kind,omitempty"`
	Message string `json:"message,omitempty"`
	Stack   string `json:"stack,omitempty"`
	Info    string `json:"info,omitempty"`
	Route   string `json:"route,omitempty"`
}

// ReportFrontendError 把前端未处理的错误脱敏、限长、限频后写进 app.log。
func (s *WindowService) ReportFrontendError(report FrontendErrorReport) {
	s.frontendErrorLog().record(report)
}

// frontendErrorLog 不借用 s.mu:打开窗口时会持有它,上报不该排在窗口创建后面。
func (s *WindowService) frontendErrorLog() *frontendErrorLog {
	s.frontendErrorsOnce.Do(func() {
		if s.frontendErrors == nil {
			s.frontendErrors = newFrontendErrorLog(time.Now, writeFrontendErrorLine)
		}
	})
	return s.frontendErrors
}

func writeFrontendErrorLine(line string) {
	logger.Errorf("%s", line)
}

type frontendErrorEntry struct {
	kind, message, stack, info, route string
}

func (entry frontendErrorEntry) empty() bool {
	return entry.message == "" && entry.stack == ""
}

func (entry frontendErrorEntry) digest() [sha256.Size]byte {
	content := strings.Join([]string{entry.kind, entry.message, entry.stack, entry.info, entry.route}, "\x00")
	return sha256.Sum256([]byte(content))
}

// line 用 %q 转义外来字段,换行与控制字符伪造不出新的日志行。
func (entry frontendErrorEntry) line(suppressed int) string {
	line := fmt.Sprintf("[frontend] kind=%s route=%q info=%q message=%q stack=%q",
		entry.kind, entry.route, entry.info, entry.message, entry.stack)
	if suppressed > 0 {
		line += fmt.Sprintf(" suppressed=%d", suppressed)
	}
	return line
}

// frontendErrorLog 按内容去重、按全局窗口限频;被丢弃的条数记到下一行的 suppressed。
type frontendErrorLog struct {
	mu         sync.Mutex
	now        func() time.Time
	write      func(string)
	seen       map[[sha256.Size]byte]time.Time
	accepted   []time.Time
	suppressed int
}

func newFrontendErrorLog(now func() time.Time, write func(string)) *frontendErrorLog {
	return &frontendErrorLog{now: now, write: write, seen: map[[sha256.Size]byte]time.Time{}}
}

func (log *frontendErrorLog) record(report FrontendErrorReport) {
	entry := sanitizeFrontendError(report)
	if entry.empty() {
		return
	}
	if line, ok := log.admit(entry); ok {
		log.write(line)
	}
}

func (log *frontendErrorLog) admit(entry frontendErrorEntry) (string, bool) {
	log.mu.Lock()
	defer log.mu.Unlock()
	now := log.now()
	log.expire(now)
	key := entry.digest()
	if _, duplicate := log.seen[key]; duplicate || len(log.accepted) >= frontendErrorBurst {
		log.suppressed++
		return "", false
	}
	log.seen[key] = now
	log.accepted = append(log.accepted, now)
	line := entry.line(log.suppressed)
	log.suppressed = 0
	return line, true
}

// expire 清掉窗口外的记录;seen 只收已写出的条目,所以与 accepted 一样最多 frontendErrorBurst 条。
func (log *frontendErrorLog) expire(now time.Time) {
	for key, at := range log.seen {
		if now.Sub(at) >= frontendErrorWindow {
			delete(log.seen, key)
		}
	}
	stale := 0
	for stale < len(log.accepted) && now.Sub(log.accepted[stale]) >= frontendErrorWindow {
		stale++
	}
	log.accepted = log.accepted[stale:]
}
