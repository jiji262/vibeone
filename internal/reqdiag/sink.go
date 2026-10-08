package reqdiag

import (
	"encoding/json"
	"fmt"
	"time"
)

const (
	// requestsLogMaxLines/requestsLogTrimReserve 是 requests.log 的行数窗口,与 app.log 分开,
	// 不挤掉启动诊断。
	requestsLogMaxLines    = 5000
	requestsLogTrimReserve = 500
	// sinkMaxBatch 是一次批量写入的最大条数。
	sinkMaxBatch = 64
	// appLogThrottleWindow 内同一 (client,class) 的失败在 app.log 里最多写 1 行。
	appLogThrottleWindow = 10 * time.Second
)

// SinkOptions 配置后台 sink。Path 为空时只写 app.log;AppLog 为空时不写 app.log。
type SinkOptions struct {
	Path   string
	AppLog func(string)
	Now    func() time.Time
}

// lineWriter 是 requests.log 的写入端;测试注入卡死或内存实现。
type lineWriter interface {
	writeLines(payload []byte, lines int) error
}

type sinkWorker struct {
	recorder *Recorder
	queue    chan Summary
	done     chan struct{}
	stopped  chan struct{}
	out      lineWriter
	appLog   func(string)
	throttle *failureThrottle
	reported uint64
}

// StartSink 启动后台 sink(重复调用无副作用)。应在应用启动完成之后惰性调用。
func (recorder *Recorder) StartSink(options SinkOptions) error {
	if recorder == nil || recorder.sink.Load() != nil {
		return nil
	}
	var out lineWriter
	if options.Path != "" {
		file, err := openLineWindowFile(options.Path, requestsLogMaxLines, requestsLogTrimReserve)
		if err != nil {
			return err
		}
		out = file
	}
	recorder.startSinkWith(options, out)
	return nil
}

func (recorder *Recorder) startSinkWith(options SinkOptions, out lineWriter) {
	worker := newSinkWorker(recorder, options, out)
	if !recorder.sink.CompareAndSwap(nil, worker) {
		return
	}
	go worker.run()
}

// StopSink 停止后台 sink 并等待其退出、关闭 requests.log;供测试收尾,生产不调用(进程退出即止)。
func (recorder *Recorder) StopSink() {
	if recorder == nil {
		return
	}
	worker := recorder.sink.Swap(nil)
	if worker == nil {
		return
	}
	close(worker.done)
	<-worker.stopped
	if file, ok := worker.out.(*lineWindowFile); ok {
		file.close()
	}
}

func newSinkWorker(recorder *Recorder, options SinkOptions, out lineWriter) *sinkWorker {
	now := options.Now
	if now == nil {
		now = time.Now
	}
	return &sinkWorker{
		recorder: recorder, queue: make(chan Summary, sinkQueueCapacity),
		done: make(chan struct{}), stopped: make(chan struct{}), out: out, appLog: options.AppLog,
		throttle: &failureThrottle{now: now, entries: map[string]*throttleEntry{}},
	}
}

func (worker *sinkWorker) run() {
	defer close(worker.stopped)
	batch := make([]Summary, 0, sinkMaxBatch)
	for {
		select {
		case <-worker.done:
			return
		case first := <-worker.queue:
			worker.handleBatch(worker.drain(append(batch[:0], first)))
		}
	}
}

func (worker *sinkWorker) drain(batch []Summary) []Summary {
	for len(batch) < sinkMaxBatch {
		select {
		case item := <-worker.queue:
			batch = append(batch, item)
		default:
			return batch
		}
	}
	return batch
}

// handleBatch 输出时再按秘密来源脱敏一遍,批量写 requests.log,失败按节流写 app.log。
func (worker *sinkWorker) handleBatch(batch []Summary) {
	redactor := worker.recorder.outputRedactor()
	var payload []byte
	lines := 0
	for index := range batch {
		batch[index].Error = redactor.Redact(batch[index].Error)
		if line, err := json.Marshal(batch[index]); err == nil {
			payload = append(append(payload, line...), '\n')
			lines++
		}
	}
	if worker.out != nil && lines > 0 {
		_ = worker.out.writeLines(payload, lines)
	}
	worker.logFailures(batch)
	worker.reportDrops()
}

func (worker *sinkWorker) logFailures(batch []Summary) {
	if worker.appLog == nil {
		return
	}
	for _, item := range batch {
		if !item.Failed() {
			continue
		}
		if suppressed, ok := worker.throttle.admit(item.Client + "|" + string(item.Class)); ok {
			worker.appLog(formatFailureLine(item, suppressed))
		}
	}
}

func (worker *sinkWorker) reportDrops() {
	dropped := worker.recorder.Dropped()
	if worker.appLog == nil || dropped == worker.reported {
		return
	}
	if _, ok := worker.throttle.admit("sink|dropped"); ok {
		worker.appLog(fmt.Sprintf("请求摘要队列已满，累计丢弃 %d 条（requests.log 不完整）", dropped))
		worker.reported = dropped
	}
}

// formatFailureLine 拼一行 app.log 失败摘要;error 已脱敏。外来字段一律 %q 转义,
// 即使上游漏掉清理也只能占一行(同 app 包隔离日志的写法)。
func formatFailureLine(item Summary, suppressed int) string {
	line := fmt.Sprintf("请求失败 client=%s class=%s origin=%s status=%d route=%q provider=%q channel=%q model=%q total_ms=%d",
		item.Client, item.Class, item.Origin, item.Status, item.Route, item.ProviderID, item.ChannelID, item.Model, item.TotalMs)
	if suppressed > 0 {
		line += fmt.Sprintf(" suppressed=%d", suppressed)
	}
	if item.Error != "" {
		line += fmt.Sprintf(" error=%q", item.Error)
	}
	return line
}

type throttleEntry struct {
	last       time.Time
	suppressed int
}

// failureThrottle 只在 sink goroutine 内使用,不需要加锁。
type failureThrottle struct {
	now     func() time.Time
	entries map[string]*throttleEntry
}

// admit 判定此刻能否写一行;能写时返回上个窗口内被抑制的条数并清零。
func (throttle *failureThrottle) admit(key string) (int, bool) {
	now := throttle.now()
	entry := throttle.entries[key]
	if entry == nil {
		throttle.entries[key] = &throttleEntry{last: now}
		return 0, true
	}
	if now.Sub(entry.last) < appLogThrottleWindow {
		entry.suppressed++
		return 0, false
	}
	suppressed := entry.suppressed
	entry.last, entry.suppressed = now, 0
	return suppressed, true
}
