package reqdiag

import (
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// ringCapacity 是每个客户端保留的最近失败条数。
	ringCapacity = 50
	// sinkQueueCapacity 是文件 sink 的队列容量,满了就丢弃并计数,绝不阻塞请求。
	sinkQueueCapacity = 256
	// maxRememberedSecrets 是秘密来源返回过的秘密最多记住的个数(超出丢最旧的;当前秘密始终参与脱敏)。
	maxRememberedSecrets = 256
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
	// remembered 是秘密来源返回过的秘密,只在输出路径(sink 与 Recent)读写,不进请求路径。
	secretsMu  sync.Mutex
	remembered []string
}

var defaultRecorder = NewRecorder()

// Default 返回进程级 Recorder(参照 modeladapter 活跃度注册表的写法)。
func Default() *Recorder { return defaultRecorder }

// NewRecorder 构造独立 Recorder;测试用它避免进程级状态串扰。
func NewRecorder() *Recorder {
	return &Recorder{rings: map[string]*summaryRing{}}
}

// SetSecretSource 注册输出时补充脱敏的秘密来源(如当前配置里的全部 API Key)。
// 只在 sink 后台 goroutine 与 Recent 中调用,不进入请求路径;返回过的秘密会被记住,
// 失败之后才轮换或删除的 Key 在输出时仍然遮住。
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
// 错误文本此时只脱敏、留较长副本,输出时最后一次脱敏之后才截到 maxErrorRunes,
// 只有秘密来源知道的 Key 跨过截断边界时也不会留下前缀。
func (recorder *Recorder) Record(summary Summary, secrets ...string) {
	if recorder == nil {
		return
	}
	summary = summary.boundedFields()
	if summary.Error != "" {
		summary.Error = TruncateRunes(NewRedactor(secrets...).Scrub(summary.Error), maxStoredErrorRunes)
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
	items := recorder.RecentUntruncated(client)
	for index := range items {
		items[index].Error = TruncateRunes(items[index].Error, maxErrorRunes)
	}
	return items
}

// RecentUntruncated 与 Recent 做同样的输出时脱敏,但错误文本不截到 maxErrorRunes(记录时已限在
// maxStoredErrorRunes)。调用方要再补自己的规则(诊断信息的额外秘密来源与隐藏 host)时用它,
// 补完再自己截断,否则只有调用方认得的片段跨过截断边界会留下前缀。
func (recorder *Recorder) RecentUntruncated(client string) []Summary {
	if recorder == nil {
		return []Summary{}
	}
	recorder.mu.Lock()
	items := recorder.rings[client].newestFirst()
	recorder.mu.Unlock()
	redactor := recorder.outputRedactor()
	for index := range items {
		items[index].Error = redactor.Scrub(items[index].Error)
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

// outputRedactor 用秘密来源的当前值加上曾经见过的旧值脱敏:失败之后才轮换或删除的 Key 仍然遮住。
func (recorder *Recorder) outputRedactor() *Redactor {
	var current []string
	if source := recorder.source.Load(); source != nil {
		current = (*source)()
	}
	// rememberSecrets 返回新切片,往它后面追加不会改写秘密来源返回的底层数组。
	return NewRedactor(append(recorder.rememberSecrets(current), current...)...)
}

// rememberSecrets 把当前秘密并入记忆(跳过空串与过短值,超出上限丢最旧的),返回记忆副本。
func (recorder *Recorder) rememberSecrets(current []string) []string {
	recorder.secretsMu.Lock()
	defer recorder.secretsMu.Unlock()
	for _, secret := range current {
		secret = strings.TrimSpace(secret)
		if len(secret) < minSecretLength || slices.Contains(recorder.remembered, secret) {
			continue
		}
		recorder.remembered = append(recorder.remembered, secret)
	}
	if overflow := len(recorder.remembered) - maxRememberedSecrets; overflow > 0 {
		recorder.remembered = append([]string(nil), recorder.remembered[overflow:]...)
	}
	return append([]string(nil), recorder.remembered...)
}

// RememberedSecrets 返回秘密来源曾经返回过的秘密副本(含已轮换或删除的旧值)。
// 诊断信息用它遮住 C14 sink 之外、日志里留下的旧 Key;只读,不并入当前秘密。
func (recorder *Recorder) RememberedSecrets() []string {
	if recorder == nil {
		return nil
	}
	recorder.secretsMu.Lock()
	defer recorder.secretsMu.Unlock()
	return append([]string(nil), recorder.remembered...)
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
