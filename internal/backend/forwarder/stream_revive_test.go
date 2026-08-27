package forwarder

import (
	"errors"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
)

// terminalStreamWithDeadActor 构造「旧 turn 已终结、actor 已退出」的保留期形态。
func terminalStreamWithDeadActor(t *testing.T, service *Service, requestID string, conversationID string) *ActiveStream {
	t.Helper()
	stream, err := service.broker.OpenStream(
		requestID, conversationID, 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	mailbox := make(chan streamCommandEnvelope, 8)
	done := make(chan struct{})
	close(done)
	stream.mu.Lock()
	stream.Status = StreamStatusCanceled
	stream.Phase = TurnPhaseCanceled
	stream.ActorMailbox = mailbox
	stream.ActorDone = done
	stream.Backlog = append(stream.Backlog, StreamEvent{End: true, TerminalErrorCode: "canceled"})
	// 旧 turn 的残留计时器 token 与未决 checkpoint：复活时必须被清掉。
	stream.TimerTokens = map[string]uint64{string(streamTimerOrphanCancel): 7}
	stream.PendingCheckpoint = &pendingCheckpointPublish{}
	stream.PendingCheckpointBlobWrites = map[uint32]string{1: "blob-key"}
	stream.mu.Unlock()
	return stream
}

func noopStreamCommand() streamCommand {
	return streamCommand{
		Kind:  streamCommandTimerFired,
		Timer: &streamTimerEvent{Key: "missing", Token: 99},
	}
}

func TestOpenStreamReuseAfterTerminalResetsForNewTurn(t *testing.T) {
	service := newBidiDispatchTestService(t)
	stream := terminalStreamWithDeadActor(t, service, "req-revive", "conversation-revive")

	reused, err := service.broker.OpenStream(
		"req-revive", "conversation-revive", 2, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "next turn",
	)
	if err != nil {
		t.Fatalf("OpenStream() reuse error = %v", err)
	}
	if reused != stream {
		t.Fatal("reuse must return the same stream instance")
	}

	stream.mu.Lock()
	status := stream.Status
	phase := stream.Phase
	mailbox := stream.ActorMailbox
	done := stream.ActorDone
	backlogLen := len(stream.Backlog)
	staleTimerToken := stream.TimerTokens[string(streamTimerOrphanCancel)]
	pendingCheckpoint := stream.PendingCheckpoint
	pendingBlobWrites := len(stream.PendingCheckpointBlobWrites)
	stream.mu.Unlock()
	if status != StreamStatusCreated || phase != TurnPhaseIdle {
		t.Fatalf("reused stream status=%s phase=%s, want created/idle", status, phase)
	}
	if mailbox != nil || done != nil {
		t.Fatal("dead actor channels must be detached on terminal reuse")
	}
	if backlogLen != 0 {
		t.Fatalf("old turn backlog len=%d, want 0 (End event must not replay into the new turn)", backlogLen)
	}
	// 旧 turn 的 orphan/checkpoint 计时器 token 是 epoch-0 无条件取消的入口，
	// 复活时必须一并清掉，否则 stale timer 会在新 turn 出生窗口把它误杀。
	if staleTimerToken != 0 {
		t.Fatalf("stale timer token %d survived terminal reuse", staleTimerToken)
	}
	if pendingCheckpoint != nil || pendingBlobWrites != 0 {
		t.Fatalf("stale pending checkpoint survived terminal reuse: checkpoint=%v blob_writes=%d", pendingCheckpoint != nil, pendingBlobWrites)
	}
}

func TestEnsureStreamActorRestartsAfterExitWhenStreamRevived(t *testing.T) {
	service := newBidiDispatchTestService(t)
	stream, err := service.broker.OpenStream(
		"req-restart", "conversation-restart", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	// actor 已退出（done 关闭），但流处于非终态（新 turn 已经开始）。
	oldDone := make(chan struct{})
	close(oldDone)
	stream.mu.Lock()
	stream.ActorMailbox = make(chan streamCommandEnvelope, 8)
	stream.ActorDone = oldDone
	stream.mu.Unlock()

	result := make(chan error, 1)
	go func() { result <- service.postStreamCommandWait(stream, noopStreamCommand()) }()
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("command on revived stream error = %v, want live actor to process it", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("command on revived stream was not processed; actor was not restarted")
	}

	stream.mu.Lock()
	newDone := stream.ActorDone
	stream.mu.Unlock()
	if newDone == oldDone {
		t.Fatal("actor channels were not replaced for the revived stream")
	}
}

func TestEnsureStreamActorKeepsDeadChannelsWhenTerminal(t *testing.T) {
	service := newBidiDispatchTestService(t)
	stream := terminalStreamWithDeadActor(t, service, "req-stay-dead", "conversation-stay-dead")

	result := make(chan error, 1)
	go func() { result <- service.postStreamCommandWait(stream, noopStreamCommand()) }()
	select {
	case err := <-result:
		if !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("command on terminal stream error = %v, want interrupted (no resurrect)", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("command on terminal stream did not return")
	}
}

func TestBidiAppendRunOnReusedTerminalStreamIsAccepted(t *testing.T) {
	service := newBidiDispatchTestService(t)
	terminalStreamWithDeadActor(t, service, "req-newturn", "conversation-newturn")

	// 模拟 streamForIntent 之前的修复效果，然后装受控 actor 观察入队。
	stream, err := service.broker.OpenStream(
		"req-newturn", "conversation-newturn", 2, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "next turn",
	)
	if err != nil {
		t.Fatalf("OpenStream() reuse error = %v", err)
	}
	mailbox, _ := wedgeStreamActor(stream, 8)

	runMessage := &agentv1.AgentClientMessage{
		Message: &agentv1.AgentClientMessage_RunRequest{
			RunRequest: &agentv1.AgentRunRequest{ConversationId: proto.String("conversation-newturn")},
		},
	}
	if err := callBidiAppend(t, service, bidiAppendRequest(t, "req-newturn", 1, runMessage)); err != nil {
		t.Fatalf("run on reused stream error = %v, want ack", err)
	}
	select {
	case envelope := <-mailbox:
		if envelope.command.Kind != streamCommandRun {
			t.Fatalf("queued kind = %s, want run", envelope.command.Kind)
		}
	default:
		t.Fatal("run command was not queued to the revived actor")
	}
}

// TestTerminalReuseRaceEventuallyServesNewTurn 覆盖「terminal 后立即复用同
// request_id 开新 turn」与 actor 退出的竞态：真实 actor 因终态退出的瞬间发起复用，
// 新 turn 的派发允许有限次 interrupted 重试（Cursor 语义），但必须很快被服务。
func TestTerminalReuseRaceEventuallyServesNewTurn(t *testing.T) {
	service := newBidiDispatchTestService(t)
	for round := 0; round < 30; round++ {
		requestID := "req-race"
		stream, err := service.broker.OpenStream(
			requestID, "conversation-race", 1, "default", "default",
			agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
		)
		if err != nil {
			t.Fatalf("round %d OpenStream() error = %v", round, err)
		}
		// 拉起真实 actor 并让它因终态退出；Wait 返回与 close(done) 之间存在竞态窗口。
		if err := service.postStreamCommandWait(stream, noopStreamCommand()); err != nil {
			t.Fatalf("round %d warmup command error = %v", round, err)
		}
		stream.mu.Lock()
		stream.Status = StreamStatusCanceled
		stream.mu.Unlock()
		_ = service.postStreamCommandWait(stream, noopStreamCommand())

		// 立即复用开新 turn，并模拟 Cursor 的重试语义派发命令。
		deadline := time.Now().Add(5 * time.Second)
		served := false
		for time.Now().Before(deadline) {
			if _, err := service.broker.OpenStream(
				requestID, "conversation-race", 2, "default", "default",
				agentv1.AgentMode_AGENT_MODE_AGENT, "next turn",
			); err != nil {
				t.Fatalf("round %d reuse OpenStream() error = %v", round, err)
			}
			err := service.postStreamCommandWait(stream, noopStreamCommand())
			if err == nil {
				served = true
				break
			}
			if !errors.Is(err, errProviderLoopInterrupted) {
				t.Fatalf("round %d dispatch error = %v, want nil or interrupted", round, err)
			}
		}
		if !served {
			t.Fatalf("round %d new turn was never served after terminal reuse", round)
		}
		// 收尾：终结并让 actor 退出，避免 goroutine 泄漏进下一轮。
		stream.mu.Lock()
		stream.Status = StreamStatusCanceled
		stream.mu.Unlock()
		_ = service.postStreamCommandWait(stream, noopStreamCommand())
		service.broker.RemoveIfIdle(requestID)
	}
}
