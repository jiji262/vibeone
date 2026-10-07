package reqdiag

import (
	"sync"
	"sync/atomic"
)

const (
	// ringCapacity 是每个客户端保留的最近失败条数。
	ringCapacity = 50
	// sinkQueueCapacity 是文件 sink 的队列容量,满了就丢弃并计数,绝不阻塞请求。
	sinkQueueCapacity = 256
)

// Recorder 收集请求摘要:失败进每客户端环形缓冲(内存,重启即清空),
// 全部摘要经非阻塞队列交给后台 sink 写 requests.log 与节流后的 app.log。
// Record 只做 O(1) 短锁与非阻塞发送,可在请求 goroutine 上直接调用。
type Recorder struct {
	mu      sync.Mutex
	rings   map[string]*summaryRing
	sink    atomic.Pointer[sinkWorker]
	dropped atomic.Uint64
	source  atomic.Pointer[func() []string]
}

var defaultRecorder = NewRecorder()

// Default 返回进程级 Recorder(参照 modeladapter 活跃度注册表的写法)。
func Default() *Recorder { return defaultRecorder }

// NewRecorder 构造独立 Recorder;测试用它避免进程级状态串扰。
func NewRecorder() *Recorder {
	return &Recorder{rings: map[string]*summaryRing{}}
}

// SetSecretSource 注册输出时补充脱敏的秘密来源(如当前配置里的全部 API Key)。
// 只在 sink 后台 goroutine 与 Recent 中调用,不进入请求路径。
func (recorder *Recorder) SetSecretSource(source func() []string) {
	if recorder == nil {
		return
	}
	if source == nil {
		recorder.source.Store(nil)
		return
	}
	recorder.source.Store(&source)
}

// Record 记录一条摘要;secrets 是本次请求实际发出的凭据,用于精确脱敏。
func (recorder *Recorder) Record(summary Summary, secrets ...string) {
	if recorder == nil {
		return
	}
	summary = summary.boundedFields()
	if summary.Error != "" {
		summary.Error = NewRedactor(secrets...).Redact(summary.Error)
	}
	if summary.Failed() {
		recorder.remember(summary)
	}
	worker := recorder.sink.Load()
	if worker == nil {
		return
	}
	select {
	case worker.queue <- summary:
	default:
		recorder.dropped.Add(1)
	}
}

// Recent 按新到旧返回某客户端最近的失败摘要;没有时返回空切片。
func (recorder *Recorder) Recent(client string) []Summary {
	if recorder == nil {
		return []Summary{}
	}
	recorder.mu.Lock()
	items := recorder.rings[client].newestFirst()
	recorder.mu.Unlock()
	redactor := recorder.outputRedactor()
	for index := range items {
		items[index].Error = redactor.Redact(items[index].Error)
	}
	return items
}

// Dropped 返回因 sink 队列已满而丢弃的摘要条数。
func (recorder *Recorder) Dropped() uint64 {
	if recorder == nil {
		return 0
	}
	return recorder.dropped.Load()
}

func (recorder *Recorder) remember(summary Summary) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	ring := recorder.rings[summary.Client]
	if ring == nil {
		ring = &summaryRing{}
		recorder.rings[summary.Client] = ring
	}
	ring.push(summary)
}

func (recorder *Recorder) outputRedactor() *Redactor {
	source := recorder.source.Load()
	if source == nil {
		return NewRedactor()
	}
	return NewRedactor((*source)()...)
}

// summaryRing 是定长环形缓冲,写满后覆盖最旧的一条。
type summaryRing struct {
	items [ringCapacity]Summary
	next  int
	count int
}

func (ring *summaryRing) push(summary Summary) {
	ring.items[ring.next] = summary
	ring.next = (ring.next + 1) % ringCapacity
	if ring.count < ringCapacity {
		ring.count++
	}
}

func (ring *summaryRing) newestFirst() []Summary {
	if ring == nil {
		return []Summary{}
	}
	items := make([]Summary, 0, ring.count)
	for offset := 1; offset <= ring.count; offset++ {
		items = append(items, ring.items[(ring.next-offset+ringCapacity)%ringCapacity])
	}
	return items
}
