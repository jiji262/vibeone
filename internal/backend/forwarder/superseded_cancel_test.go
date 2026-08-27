package forwarder

import (
	"fmt"
	"sync"
	"testing"

	"cursor/gen/agentv1"
)

// openStreamWithLiveActor 打开流并拉起真实 actor（用 noop 命令确认存活）。
func openStreamWithLiveActor(t *testing.T, service *Service, requestID string, conversationID string) *ActiveStream {
	t.Helper()
	stream, err := service.broker.OpenStream(
		requestID, conversationID, 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream(%s) error = %v", requestID, err)
	}
	if err := service.postStreamCommandWait(stream, noopStreamCommand()); err != nil {
		t.Fatalf("warmup command for %s error = %v", requestID, err)
	}
	return stream
}

func streamEpoch(stream *ActiveStream) uint64 {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.TurnEpoch
}

func streamStatus(stream *ActiveStream) StreamStatus {
	stream.mu.Lock()
	defer stream.mu.Unlock()
	return stream.Status
}

func TestOpenStreamStampsMonotonicTurnEpoch(t *testing.T) {
	service := newBidiDispatchTestService(t)
	first, err := service.broker.OpenStream(
		"req-epoch-1", "conversation-epoch", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	epoch1 := streamEpoch(first)
	if epoch1 == 0 {
		t.Fatal("newly opened stream must carry a non-zero turn epoch")
	}
	second, err := service.broker.OpenStream(
		"req-epoch-2", "conversation-epoch", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	if streamEpoch(second) <= epoch1 {
		t.Fatalf("later stream epoch %d must exceed earlier %d", streamEpoch(second), epoch1)
	}
	// 复用（新 turn）也必须重新盖章。
	if _, err := service.broker.OpenStream(
		"req-epoch-1", "conversation-epoch", 2, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "next turn",
	); err != nil {
		t.Fatalf("OpenStream() reuse error = %v", err)
	}
	if streamEpoch(first) <= streamEpoch(second) {
		t.Fatalf("reused stream epoch %d must exceed %d", streamEpoch(first), streamEpoch(second))
	}
}

func TestSupersededCancelStaleEpochIgnored(t *testing.T) {
	service := newBidiDispatchTestService(t)
	older := openStreamWithLiveActor(t, service, "req-older", "conversation-epoch-race")
	newer := openStreamWithLiveActor(t, service, "req-newer", "conversation-epoch-race")

	// 较旧 turn 的 superseded cancel 不能杀掉较新的 turn。
	service.cancelOtherConversationActors(
		"conversation-epoch-race", "req-older",
		"[canceled] Superseded by newer request", streamEpoch(older),
	)
	if status := streamStatus(newer); isTerminalStreamStatus(status) {
		t.Fatalf("newer stream killed by stale superseded cancel: status=%s", status)
	}

	// 较新 turn 的 superseded cancel 必须杀掉较旧的 turn。
	service.cancelOtherConversationActors(
		"conversation-epoch-race", "req-newer",
		"[canceled] Superseded by newer request", streamEpoch(newer),
	)
	if status := streamStatus(older); status != StreamStatusCanceled {
		t.Fatalf("older stream status = %s, want canceled", status)
	}
}

func TestUserCancelIgnoresEpochGuard(t *testing.T) {
	service := newBidiDispatchTestService(t)
	stream := openStreamWithLiveActor(t, service, "req-user-cancel", "conversation-user-cancel")

	// 用户主动 cancel 不带 epoch（0），任何时候都必须生效。
	if err := service.handleCancelIntent(InboundIntent{
		Kind:         "cancel",
		RequestID:    "req-user-cancel",
		CancelReason: "user stopped",
	}); err != nil {
		t.Fatalf("handleCancelIntent() error = %v", err)
	}
	if status := streamStatus(stream); status != StreamStatusCanceled {
		t.Fatalf("user cancel status = %s, want canceled", status)
	}
}

// TestConcurrentSupersededRunsNewerWins 是本仓约定的并发故障专门测试：
// 同会话两个 run 近同时互发 superseded cancel，任何交错下都必须是较旧者被取消、
// 较新者存活——不允许「双双被杀」或「双双存活」。
func TestConcurrentSupersededRunsNewerWins(t *testing.T) {
	service := newBidiDispatchTestService(t)
	for round := 0; round < 20; round++ {
		conversationID := fmt.Sprintf("conversation-duel-%d", round)
		older := openStreamWithLiveActor(t, service, fmt.Sprintf("req-duel-a-%d", round), conversationID)
		newer := openStreamWithLiveActor(t, service, fmt.Sprintf("req-duel-b-%d", round), conversationID)
		if streamEpoch(older) >= streamEpoch(newer) {
			t.Fatalf("round %d epoch order violated: %d >= %d", round, streamEpoch(older), streamEpoch(newer))
		}

		var duel sync.WaitGroup
		duel.Add(2)
		go func() {
			defer duel.Done()
			service.cancelOtherConversationActors(
				conversationID, older.RequestID,
				"[canceled] Superseded by newer request", streamEpoch(older),
			)
		}()
		go func() {
			defer duel.Done()
			service.cancelOtherConversationActors(
				conversationID, newer.RequestID,
				"[canceled] Superseded by newer request", streamEpoch(newer),
			)
		}()
		duel.Wait()

		if status := streamStatus(older); status != StreamStatusCanceled {
			t.Fatalf("round %d older stream status = %s, want canceled", round, status)
		}
		if status := streamStatus(newer); isTerminalStreamStatus(status) {
			t.Fatalf("round %d newer stream was killed: status=%s", round, status)
		}
	}
}
