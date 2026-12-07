package forwarder

import (
	"crypto/sha256"
	"sync/atomic"

	"cursor/gen/aiserverv1"
)

// 客户端在 ack 丢失、或收到可重试错误后会原样重发同一条上行消息。seqno ≥ 2 由序号器天然去重；
// 头两个 seqno 单看序号分不出，靠载荷逐字节相同来认：
//   - 收下它的流还在进行，就是重发。
//   - 流已结束时，seqno 0（Grok Build 的 run_request）在回合正常结束后仍算重发：客户端的退避从 0 起随机，
//     纯文本的快回合常常先结束、流随即移除，所以回执由序号器保留，不跟着流走。
//   - 其余情况按新 turn 处理：旧版 Cursor 重试时可能不换 request_id，失败后会原样再要一遍；
//     seqno 1 还是它复用 request_id 开下一轮的起点，内容可能恰好相同（比如空心跳）。
const lastAmbiguousAppendSeqno = 1

type appendDigest [sha256.Size]byte

// appendReceipt 是一条已入队的首批消息的回执。
type appendReceipt struct {
	digest    appendDigest
	completed atomic.Bool // 回合已正常结束
}

type appendReplayProbe struct {
	service   *Service
	requestID string
	seqno     int64
	digest    appendDigest
}

// newAppendReplayProbe 对不需要探测的 seqno 返回 nil；nil 探针永远答「不是重发」。
func (service *Service) newAppendReplayProbe(requestID string, request *aiserverv1.BidiAppendRequest) *appendReplayProbe {
	if service.broker == nil || request.GetAppendSeqno() > lastAmbiguousAppendSeqno {
		return nil
	}
	payload := request.GetDataBinary()
	if len(payload) == 0 {
		payload = []byte(request.GetData())
	}
	return &appendReplayProbe{service: service, requestID: requestID, seqno: request.GetAppendSeqno(), digest: sha256.Sum256(payload)}
}

func (probe *appendReplayProbe) replayed() bool {
	if probe == nil {
		return false
	}
	if probe.seqno < lastAmbiguousAppendSeqno {
		start := probe.service.appendSeq.state(probe.requestID).startReceipt()
		if start == nil || start.digest != probe.digest {
			return false
		}
		if start.completed.Load() {
			return true
		}
	}
	stream, ok := probe.service.broker.Get(probe.requestID)
	if !ok || stream == nil {
		return false
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	accepted := stream.AcceptedAppends[probe.seqno]
	return accepted != nil && accepted.digest == probe.digest && !streamStateTerminalLocked(stream)
}

// remember 在消息真正入队之后、序号放行之前调用：并发到达的重发等到放行时必然看得到这条记录。
func (probe *appendReplayProbe) remember() {
	if probe == nil {
		return
	}
	receipt := &appendReceipt{digest: probe.digest}
	if probe.seqno < lastAmbiguousAppendSeqno {
		probe.service.appendSeq.state(probe.requestID).rememberStart(receipt)
	}
	stream, ok := probe.service.broker.Get(probe.requestID)
	if !ok || stream == nil {
		return
	}
	stream.mu.Lock()
	defer stream.mu.Unlock()
	if stream.AcceptedAppends == nil {
		stream.AcceptedAppends = make(map[int64]*appendReceipt, lastAmbiguousAppendSeqno+1)
	}
	if previous := stream.AcceptedAppends[0]; probe.seqno == 0 && previous != nil && previous.digest != receipt.digest {
		stream.forgetRestartAppendLocked() // 换了一条 run，后面的编号也从头来
	}
	stream.AcceptedAppends[probe.seqno] = receipt
	receipt.completed.Store(stream.Status == StreamStatusCompleted)
}

// forgetRestartAppendLocked 忘掉 seqno 1 的回执：客户端重连或换了一条 run 之后会从头编号，那条 seqno 1 即使
// 内容相同也不是重发，否则序号不归位，后面的工具结果全部被当成过期消息丢掉。调用方必须持有 stream.mu。
func (stream *ActiveStream) forgetRestartAppendLocked() {
	delete(stream.AcceptedAppends, lastAmbiguousAppendSeqno)
}

func (state *appendSequenceState) startReceipt() *appendReceipt {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.unnumbered {
		return nil
	}
	return state.start
}

// rememberStart 记下 seqno 0 的回执。同一 request 又收下一条不同的 seqno 0，说明客户端根本不编号：
// 它相邻的两条消息可以合法地逐字节相同，从此不再判重发。
func (state *appendSequenceState) rememberStart(receipt *appendReceipt) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.start != nil && state.start.digest != receipt.digest {
		state.unnumbered = true
	}
	state.start = receipt
}
