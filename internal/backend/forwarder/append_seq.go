package forwarder

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"
)

const appendSequenceRetention = 10 * time.Minute

// appendSequenceSweepInterval 限制过期状态回收的频率。回收是 O(活跃 request 数)
// 且要逐个抢 state 锁；挂在每一次 BidiAppend 上会在多会话并发时把全局锁变成瓶颈。
const appendSequenceSweepInterval = 30 * time.Second

type appendSequenceTracker struct {
	mu        sync.Mutex
	states    map[string]*appendSequenceState
	lastSweep time.Time
}

type appendSequenceState struct {
	mu         sync.Mutex
	next       int64
	processing bool
	ready      chan struct{}
	updatedAt  time.Time
	start      *appendReceipt // seqno 0 的回执，见 append_replay.go
	unnumbered bool
}

type appendSequenceTicket struct {
	state *appendSequenceState
	seq   int64
}

func newAppendSequenceTracker() *appendSequenceTracker {
	return &appendSequenceTracker{
		states: make(map[string]*appendSequenceState),
	}
}

// appendSequenceRequest 是一次取号请求；replayed 在需要区分「重发」与「从头开始」时才会被调用。
type appendSequenceRequest struct {
	requestID string
	seqno     int64
	replayed  func() bool
}

func (tracker *appendSequenceTracker) Acquire(ctx context.Context, requestID string, appendSeq int64) (appendSequenceTicket, bool, error) {
	return tracker.AcquireUnlessReplayed(ctx, appendSequenceRequest{requestID: requestID, seqno: appendSeq,
		replayed: func() bool { return false }})
}

// AcquireUnlessReplayed 与 Acquire 相同，另把首批消息的重发判为 stale（已确认过、不再处理）。
func (tracker *appendSequenceTracker) AcquireUnlessReplayed(ctx context.Context, request appendSequenceRequest) (appendSequenceTicket, bool, error) {
	request.requestID = strings.TrimSpace(request.requestID)
	if tracker == nil || request.requestID == "" {
		return appendSequenceTicket{}, false, nil
	}
	if request.seqno <= 0 {
		return appendSequenceTicket{}, request.replayed(), nil
	}
	state := tracker.state(request.requestID)
	stale, err := state.acquire(ctx, request)
	if err != nil || stale {
		return appendSequenceTicket{}, stale, err
	}
	return appendSequenceTicket{
		state: state,
		seq:   request.seqno,
	}, false, nil
}

func (tracker *appendSequenceTracker) state(requestID string) *appendSequenceState {
	now := time.Now().UTC()

	tracker.mu.Lock()
	defer tracker.mu.Unlock()
	if now.Sub(tracker.lastSweep) >= appendSequenceSweepInterval {
		tracker.lastSweep = now
		cutoff := now.Add(-appendSequenceRetention)
		for key, state := range tracker.states {
			if state == nil || state.expired(cutoff) {
				delete(tracker.states, key)
			}
		}
	}
	if state, ok := tracker.states[requestID]; ok && state != nil {
		state.touch(now)
		return state
	}
	state := &appendSequenceState{
		next:      1,
		ready:     make(chan struct{}),
		updatedAt: now,
	}
	tracker.states[requestID] = state
	return state
}

func (state *appendSequenceState) acquire(ctx context.Context, request appendSequenceRequest) (bool, error) {
	appendSeq := request.seqno
	for {
		state.mu.Lock()
		now := time.Now().UTC()
		if state.next <= 0 {
			state.next = 1
		}
		if state.ready == nil {
			state.ready = make(chan struct{})
		}
		state.updatedAt = now

		// Cursor may reuse the same request_id for a later turn and restart
		// append_seqno from 1. Accept that as a sequence restart when idle so
		// tool results are not discarded as stale forever.
		if appendSeq == 1 && state.next > 1 {
			if state.processing {
				ready := state.ready
				state.mu.Unlock()
				select {
				case <-ctx.Done():
					return false, ctx.Err()
				case <-ready:
				}
				continue
			}
			// 锁内判断：首发先登记、后放行，这里看到空闲就一定看得到它的登记。
			if request.replayed() {
				state.mu.Unlock()
				return true, nil
			}
			prevNext := state.next
			state.next = 1
			state.processing = true
			state.mu.Unlock()
			log.Printf("forwarder reset append sequence request_id=%s previous_next=%d append_seqno=1", request.requestID, prevNext)
			return false, nil
		}

		switch {
		case appendSeq < state.next:
			state.mu.Unlock()
			return true, nil
		case appendSeq == state.next && !state.processing:
			state.processing = true
			state.mu.Unlock()
			return false, nil
		default:
			ready := state.ready
			state.mu.Unlock()
			select {
			case <-ctx.Done():
				return false, ctx.Err()
			case <-ready:
			}
		}
	}
}

func (state *appendSequenceState) Release(seq int64) {
	if state == nil || seq <= 0 {
		return
	}

	state.mu.Lock()
	defer state.mu.Unlock()

	if state.processing && state.next == seq {
		state.processing = false
		state.next++
		close(state.ready)
		state.ready = make(chan struct{})
	}
	state.updatedAt = time.Now().UTC()
}

// Abort 归还处理权但不推进序号：用于「消息没有真正入队」的失败，
// 让同 seqno 的重试仍被接受。推进序号的唯一入口保持在 Release。
func (state *appendSequenceState) Abort(seq int64) {
	if state == nil || seq <= 0 {
		return
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.processing && state.next == seq {
		state.processing = false
		close(state.ready)
		state.ready = make(chan struct{})
	}
	state.updatedAt = time.Now().UTC()
}

func (state *appendSequenceState) expired(cutoff time.Time) bool {
	if state == nil {
		return true
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.processing {
		return false
	}
	return !state.updatedAt.IsZero() && state.updatedAt.Before(cutoff)
}

func (state *appendSequenceState) touch(now time.Time) {
	if state == nil {
		return
	}
	state.mu.Lock()
	state.updatedAt = now
	state.mu.Unlock()
}

func (ticket appendSequenceTicket) Release() {
	if ticket.state == nil || ticket.seq <= 0 {
		return
	}
	ticket.state.Release(ticket.seq)
}

func (ticket appendSequenceTicket) Abort() {
	if ticket.state == nil || ticket.seq <= 0 {
		return
	}
	ticket.state.Abort(ticket.seq)
}
