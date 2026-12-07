package forwarder

import (
	"context"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	"cursor/gen/agentv1"
)

// 客户端开着 bidi_append_fix 时,ack 丢失或收到可重试错误都会原样重发同一 seqno。
// seqno 起点因版本而异:旧版 Cursor 从 1 起(run_request 就是 1),Grok Build 从 0 起。
var firstSeqnoByClient = map[string]int64{"grok build 从 0 起": 0, "旧版从 1 起": 1}

func runClientMessage(messageID string) *agentv1.AgentClientMessage {
	conversationID := "conversation-replay"
	return &agentv1.AgentClientMessage{Message: &agentv1.AgentClientMessage_RunRequest{RunRequest: &agentv1.AgentRunRequest{
		ConversationId: &conversationID,
		Action: &agentv1.ConversationAction{Action: &agentv1.ConversationAction_UserMessageAction{
			UserMessageAction: &agentv1.UserMessageAction{UserMessage: &agentv1.UserMessage{Text: "hi", MessageId: messageID}},
		}},
	}}}
}

type bidiReplayFixture struct {
	t       *testing.T
	service *Service
	mailbox chan streamCommandEnvelope
}

func newBidiReplayFixture(t *testing.T) bidiReplayFixture {
	t.Helper()
	service := newBidiDispatchTestService(t)
	service.bidiDispatchBudgetOverride = 200 * time.Millisecond
	fixture := bidiReplayFixture{t: t, service: service, mailbox: make(chan streamCommandEnvelope, 128)}
	fixture.openLikeRunHandler()
	return fixture
}

// openLikeRunHandler 模拟 handleRunIntent:actor 处理 run 时会对同一 request 再 OpenStream 一次
// (代际号随之变化)。actor 被卡住的夹具不会走到那里,不补这一步就测不出重发判据是否扛得住。
func (fixture bidiReplayFixture) openLikeRunHandler() {
	fixture.t.Helper()
	if _, err := fixture.service.broker.OpenStream("req-replay", "conversation-replay", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hi"); err != nil {
		fixture.t.Fatalf("open stream: %v", err)
	}
	fixture.wedge()
}

// wedge 让当前的流没有消费者,入队的命令都留在 mailbox 里可数。
func (fixture bidiReplayFixture) wedge() {
	stream, _ := fixture.service.broker.Get("req-replay")
	stream.mu.Lock()
	defer stream.mu.Unlock()
	stream.ActorMailbox, stream.ActorDone = fixture.mailbox, make(chan struct{})
}

// send 必须被确认;返回这一次入队的命令数。
func (fixture bidiReplayFixture) send(seqno int64, message *agentv1.AgentClientMessage) int {
	fixture.t.Helper()
	before := len(fixture.mailbox)
	if err := callBidiAppend(fixture.t, fixture.service, bidiAppendBinaryRequest(fixture.t, "req-replay", seqno, message)); err != nil {
		fixture.t.Fatalf("seq %d error = %v", seqno, err)
	}
	queued := len(fixture.mailbox) - before
	if message.GetRunRequest() != nil && queued > 0 {
		fixture.openLikeRunHandler()
	}
	return queued
}

func (fixture bidiReplayFixture) wantQueued(seqno int64, message *agentv1.AgentClientMessage, want int) {
	fixture.t.Helper()
	if got := fixture.send(seqno, message); got != want {
		fixture.t.Fatalf("seq %d queued = %d, want %d", seqno, got, want)
	}
}

// endTurn 走真实的收尾路径;removed 表示下行也已结束、流随之移除,reopened 表示客户端又开了一条下行(占位流)。
func (fixture bidiReplayFixture) endTurn(end func(broker *StreamBroker) error, removed, reopened bool) {
	fixture.t.Helper()
	if err := end(fixture.service.broker); err != nil {
		fixture.t.Fatal(err)
	}
	if removed && !fixture.service.broker.RemoveIfIdle("req-replay") {
		fixture.t.Fatal("finished stream should be removed")
	}
	if reopened {
		fixture.subscribe()
		fixture.wedge()
	}
}

func (fixture bidiReplayFixture) subscribe() string {
	fixture.t.Helper()
	id, _, err := fixture.service.broker.Subscribe("req-replay")
	if err != nil {
		fixture.t.Fatal(err)
	}
	return id
}

func completeTurn(broker *StreamBroker) error { return broker.Complete("req-replay", "", "") }
func failTurn(broker *StreamBroker) error     { return broker.Fail("req-replay", "unknown", "boom") }
func cancelTurn(broker *StreamBroker) error   { return broker.Cancel("req-replay", "stop") }

func TestBidiAppendReplayedRunStartsOnce(t *testing.T) {
	for name, first := range firstSeqnoByClient {
		t.Run(name, func(t *testing.T) {
			fixture := newBidiReplayFixture(t)
			fixture.wantQueued(first, runClientMessage("m1"), 1)
			fixture.wantQueued(first+1, execResultClientMessage(), 1)
			fixture.wantQueued(first, runClientMessage("m1"), 0)
			fixture.wantQueued(first+2, execResultClientMessage(), 1)
		})
	}
}

// seq 1 重发不能被当成「同 request_id 开新 turn」:那会把序号拨回 1,后面的工具结果全部等到超时。
func TestBidiAppendReplayedFirstResultKeepsSequence(t *testing.T) {
	fixture := newBidiReplayFixture(t)
	fixture.wantQueued(0, runClientMessage("m1"), 1)
	for seqno := int64(1); seqno <= 4; seqno++ {
		fixture.wantQueued(seqno, execResultClientMessage(), 1)
	}
	fixture.wantQueued(1, execResultClientMessage(), 0)
	fixture.wantQueued(5, execResultClientMessage(), 1)
}

// Grok Build 的重发退避从 0 起随机:纯文本的快回合会在重发到达前就结束,下行收尾时流也已移除。
// 再跑一遍会多发一次模型请求、历史里多一条用户消息。
func TestBidiAppendRunReplayedAfterCompletedTurnRunsOnce(t *testing.T) {
	for name, removed := range map[string]bool{"流还在": false, "流已移除": true} {
		t.Run(name, func(t *testing.T) {
			fixture := newBidiReplayFixture(t)
			fixture.wantQueued(0, runClientMessage("m1"), 1)
			fixture.endTurn(completeTurn, removed, false)
			fixture.wantQueued(0, runClientMessage("m1"), 0)
			if _, present := fixture.service.broker.Get("req-replay"); present == removed {
				t.Fatalf("stream present = %v after replay", present)
			}
		})
	}
}

// 旧版 Cursor 重试和开下一轮都可能不换 request_id:回合失败后即使载荷逐字节相同也是新 turn,吞掉它对话就卡住了。
func TestBidiAppendReusedRequestIDStartsNewTurn(t *testing.T) {
	for name, test := range map[string]struct {
		first             int64
		end               func(*StreamBroker) error
		removed, reopened bool
	}{
		"从 0 起,失败":          {0, failTurn, false, false},
		"从 0 起,取消":          {0, cancelTurn, false, false},
		"从 0 起,失败后重开下行":     {0, failTurn, true, true},
		"从 1 起,失败":          {1, failTurn, false, false},
		"从 1 起,失败后重开下行":     {1, failTurn, true, true},
		"从 1 起,正常结束后又是同样内容": {1, completeTurn, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			fixture := newBidiReplayFixture(t)
			for round := range 2 {
				for offset, message := range []*agentv1.AgentClientMessage{
					runClientMessage("m1"), execResultClientMessage(), execResultClientMessage(),
				} {
					fixture.wantQueued(test.first+int64(offset), message, 1)
				}
				if round == 0 {
					fixture.endTurn(test.end, test.removed, test.reopened)
				}
			}
		})
	}
}

// 下行断开、流还在宽限期里时,不换 request_id 的旧版会重连后从头编号。首条 seqno 1 即使与上次相同(空心跳、
// 或同一条 run)也要让序号归位,否则后面的工具结果全部被当成过期消息丢掉。
func TestBidiAppendReconnectRestartsSequence(t *testing.T) {
	for client, first := range firstSeqnoByClient {
		for order, joinFirst := range map[string]bool{"旧连接已断": false, "旧连接还没收尾": true} {
			t.Run(client+"/"+order, func(t *testing.T) {
				fixture := newBidiReplayFixture(t)
				subscriber := fixture.subscribe()
				fixture.wantQueued(first, runClientMessage("m1"), 1)
				for offset := int64(1); offset <= 4; offset++ {
					fixture.wantQueued(first+offset, execResultClientMessage(), 1)
				}
				if !joinFirst {
					fixture.service.broker.Unsubscribe("req-replay", subscriber)
				}
				fixture.subscribe()
				fixture.send(first, runClientMessage("m1"))
				for offset := int64(1); offset <= 4; offset++ {
					fixture.wantQueued(first+offset, execResultClientMessage(), 1)
				}
			})
		}
	}
}

// 不编号的客户端每条都是 seqno 0,相邻两条可以逐字节相同(比如两段一样的命令输出),不能当重发丢掉。
func TestBidiAppendUnnumberedClientKeepsIdenticalMessages(t *testing.T) {
	fixture := newBidiReplayFixture(t)
	fixture.wantQueued(0, runClientMessage("m1"), 1)
	fixture.wantQueued(0, execResultClientMessage(), 1)
	fixture.wantQueued(0, execResultClientMessage(), 1)
}

// 流还活着时收到内容不同的首条消息,是客户端真的重新开始:后面的消息即使与上一条 run 的相同也要收下。
func TestBidiAppendDifferentRunOnLiveStreamIsDispatched(t *testing.T) {
	for name, first := range firstSeqnoByClient {
		t.Run(name, func(t *testing.T) {
			fixture := newBidiReplayFixture(t)
			for _, messageID := range []string{"m1", "m2"} {
				fixture.wantQueued(first, runClientMessage(messageID), 1)
				for offset := int64(1); offset <= 3; offset++ {
					fixture.wantQueued(first+offset, execResultClientMessage(), 1)
				}
			}
		})
	}
}

// 可重试错误必须对应「没有入队」:首条 run 因拥塞被拒后原样重发,要真正入队一次,不能判成重发而确认掉。
func TestBidiAppendRejectedRunIsQueuedOnRetry(t *testing.T) {
	for name, first := range firstSeqnoByClient {
		t.Run(name, func(t *testing.T) {
			fixture := newBidiReplayFixture(t)
			for len(fixture.mailbox) < cap(fixture.mailbox) {
				fixture.mailbox <- streamCommandEnvelope{}
			}
			err := callBidiAppend(t, fixture.service, bidiAppendBinaryRequest(t, "req-replay", first, runClientMessage("m1")))
			if connect.CodeOf(err) != connect.CodeUnavailable {
				t.Fatalf("saturated append error = %v, want CodeUnavailable", err)
			}
			<-fixture.mailbox
			fixture.wantQueued(first, runClientMessage("m1"), 1)
		})
	}
}

// waitSignalContext 在取号进入等待(首次取 Done)时发信号。
type waitSignalContext struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (ctx *waitSignalContext) Done() <-chan struct{} {
	ctx.once.Do(func() { close(ctx.waiting) })
	return ctx.Context.Done()
}

// 重发可能在首发还没放行时就到:必须等首发登记并放行后再判断,不能用到达那一刻的结论把序号拨回 1。
func TestAppendSequenceReplayArrivingWhileFirstIsProcessing(t *testing.T) {
	tracker := newAppendSequenceTracker()
	remembered := make(chan struct{})
	request := appendSequenceRequest{requestID: "req-race", seqno: 1, replayed: func() bool {
		select {
		case <-remembered:
			return true
		default:
			return false
		}
	}}
	// 先收下 1、2 再重开一轮,让重发到达时序号器停在「seqno 1 处理中」。
	for seqno := int64(1); seqno <= 2; seqno++ {
		ticket, _, _ := tracker.Acquire(t.Context(), "req-race", seqno)
		ticket.Release()
	}
	first, stale, err := tracker.AcquireUnlessReplayed(t.Context(), request)
	if err != nil || stale {
		t.Fatalf("first acquire: stale=%v err=%v", stale, err)
	}
	replay := make(chan [2]any, 1)
	waitCtx := &waitSignalContext{Context: t.Context(), waiting: make(chan struct{})}
	go func() {
		_, stale, err := tracker.AcquireUnlessReplayed(waitCtx, request)
		replay <- [2]any{stale, err}
	}()
	select {
	case <-waitCtx.waiting:
	case got := <-replay:
		t.Fatalf("replay returned while the first is still processing: %v", got)
	}
	close(remembered)
	first.Release()
	if got := <-replay; got != [2]any{true, nil} {
		t.Fatalf("replay (stale, err) = %v, want stale", got)
	}
	if _, stale, err := tracker.Acquire(t.Context(), "req-race", 2); err != nil || stale {
		t.Fatalf("seq 2 after replay: stale=%v err=%v", stale, err)
	}
}
