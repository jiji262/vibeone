package forwarder

import (
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"cursor/gen/agentv1"
	"cursor/gen/aiserverv1"
)

// newBidiDispatchTestService 构造覆盖 BidiAppend 派发路径所需的最小 Service。
func newBidiDispatchTestService(t *testing.T) *Service {
	t.Helper()
	return &Service{
		store:     NewConversationFileStore(t.TempDir()),
		projector: NewHistoryProjector(),
		broker:    NewStreamBroker(),
		appendSeq: newAppendSequenceTracker(),
	}
}

// wedgeStreamActor 给 stream 装一个没有消费者的 mailbox，模拟 actor 卡在慢命令里。
// ensureStreamActor 看到已有 mailbox 就不会再启动真正的 actor goroutine。
func wedgeStreamActor(stream *ActiveStream, capacity int) (chan streamCommandEnvelope, chan struct{}) {
	mailbox := make(chan streamCommandEnvelope, capacity)
	done := make(chan struct{})
	stream.mu.Lock()
	stream.ActorMailbox = mailbox
	stream.ActorDone = done
	stream.mu.Unlock()
	return mailbox, done
}

func bidiAppendRequest(t *testing.T, requestID string, seqno int64, message *agentv1.AgentClientMessage) *connect.Request[aiserverv1.BidiAppendRequest] {
	t.Helper()
	payload, err := proto.Marshal(message)
	if err != nil {
		t.Fatalf("marshal client message: %v", err)
	}
	return connect.NewRequest(&aiserverv1.BidiAppendRequest{
		Data:        hex.EncodeToString(payload),
		RequestId:   &aiserverv1.BidiRequestId{RequestId: requestID},
		AppendSeqno: seqno,
	})
}

func execResultClientMessage() *agentv1.AgentClientMessage {
	return &agentv1.AgentClientMessage{
		Message: &agentv1.AgentClientMessage_ExecClientMessage{
			ExecClientMessage: &agentv1.ExecClientMessage{},
		},
	}
}

// callBidiAppend 在独立 goroutine 里调用 BidiAppend，并用宽预算断言它按时返回。
func callBidiAppend(t *testing.T, service *Service, req *connect.Request[aiserverv1.BidiAppendRequest]) error {
	t.Helper()
	type outcome struct{ err error }
	done := make(chan outcome, 1)
	go func() {
		_, err := service.BidiAppend(context.Background(), req)
		done <- outcome{err: err}
	}()
	select {
	case result := <-done:
		return result.err
	case <-time.After(5 * time.Second):
		t.Fatal("BidiAppend did not return within budget; handler is blocking on the actor")
		return nil
	}
}

func TestBidiAppendAcksWhileActorBusy(t *testing.T) {
	service := newBidiDispatchTestService(t)
	stream, err := service.broker.OpenStream(
		"req-busy", "conversation-busy", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	mailbox, _ := wedgeStreamActor(stream, 128)

	// actor 完全不消费的情况下，两个顺序 append 都必须快速 ack。
	if err := callBidiAppend(t, service, bidiAppendRequest(t, "req-busy", 1, execResultClientMessage())); err != nil {
		t.Fatalf("seq 1 ack error = %v", err)
	}
	if err := callBidiAppend(t, service, bidiAppendRequest(t, "req-busy", 2, execResultClientMessage())); err != nil {
		t.Fatalf("seq 2 ack error = %v", err)
	}

	if got := len(mailbox); got != 2 {
		t.Fatalf("mailbox depth = %d, want 2 queued commands", got)
	}
	first := <-mailbox
	second := <-mailbox
	if first.command.Kind != streamCommandExecResult || second.command.Kind != streamCommandExecResult {
		t.Fatalf("queued kinds = %s, %s; want exec_result in FIFO order", first.command.Kind, second.command.Kind)
	}
	if first.result != nil || second.result != nil {
		t.Fatal("async dispatch must not attach a synchronous result channel")
	}
	if first.onError == nil || second.onError == nil {
		t.Fatal("async dispatch must attach an onError policy callback")
	}
}

func TestBidiAppendMailboxSaturatedReturnsRetriableAndKeepsSeq(t *testing.T) {
	service := newBidiDispatchTestService(t)
	service.bidiDispatchBudgetOverride = 200 * time.Millisecond
	stream, err := service.broker.OpenStream(
		"req-full", "conversation-full", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	mailbox, _ := wedgeStreamActor(stream, 1)
	mailbox <- streamCommandEnvelope{command: streamCommand{Kind: streamCommandMaybeOrphaned}}

	appendErr := callBidiAppend(t, service, bidiAppendRequest(t, "req-full", 1, execResultClientMessage()))
	if connect.CodeOf(appendErr) != connect.CodeUnavailable {
		t.Fatalf("saturated append error = %v, want CodeUnavailable", appendErr)
	}

	// 腾出容量后重试同一个 seqno：消息之前没有入队，seqno 不能被推进成 stale。
	<-mailbox
	if err := callBidiAppend(t, service, bidiAppendRequest(t, "req-full", 1, execResultClientMessage())); err != nil {
		t.Fatalf("retry after saturation error = %v", err)
	}
	envelope := <-mailbox
	if envelope.command.Kind != streamCommandExecResult {
		t.Fatalf("retried command kind = %s, want exec_result", envelope.command.Kind)
	}
}

func TestBidiAppendSequenceWaitTimeoutReturnsUnavailable(t *testing.T) {
	service := newBidiDispatchTestService(t)
	service.bidiDispatchBudgetOverride = 200 * time.Millisecond
	if _, err := service.broker.OpenStream(
		"req-gap", "conversation-gap", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	); err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}

	// 人为占住 seq 1，模拟队头 append 尚未完成入队。
	hold, stale, err := service.appendSeq.Acquire(context.Background(), "req-gap", 1)
	if err != nil || stale {
		t.Fatalf("hold seq 1: stale=%v err=%v", stale, err)
	}
	defer hold.Release()

	appendErr := callBidiAppend(t, service, bidiAppendRequest(t, "req-gap", 2, execResultClientMessage()))
	if connect.CodeOf(appendErr) != connect.CodeUnavailable {
		t.Fatalf("sequence wait error = %v, want CodeUnavailable instead of hanging to the mitm 60s timeout", appendErr)
	}
}

func TestKvResultInlineConfirmsBlobsWhileActorBusy(t *testing.T) {
	service, stream, projection := testCheckpointBlobProjection(t)
	service.appendSeq = newAppendSequenceTracker()
	if err := service.queueCheckpointProjection(stream, projection, nil); err != nil {
		t.Fatalf("queueCheckpointProjection() error = %v", err)
	}
	mailbox, _ := wedgeStreamActor(stream, 128)

	stream.mu.Lock()
	pendingIDs := make([]uint32, 0, len(stream.PendingCheckpointBlobWrites))
	for requestID := range stream.PendingCheckpointBlobWrites {
		pendingIDs = append(pendingIDs, requestID)
	}
	stream.mu.Unlock()
	if len(pendingIDs) == 0 {
		t.Fatal("checkpoint projection has no pending blob writes")
	}

	for index, blobRequestID := range pendingIDs {
		message := &agentv1.AgentClientMessage{
			Message: &agentv1.AgentClientMessage_KvClientMessage{
				KvClientMessage: &agentv1.KvClientMessage{
					Id: blobRequestID,
					Message: &agentv1.KvClientMessage_SetBlobResult{
						SetBlobResult: &agentv1.SetBlobResult{},
					},
				},
			},
		}
		if err := callBidiAppend(t, service, bidiAppendRequest(t, stream.RequestID, int64(index+1), message)); err != nil {
			t.Fatalf("kv_result seq %d ack error = %v", index+1, err)
		}
	}

	// blob 确认必须内联生效，不依赖被堵住的 actor。
	stream.mu.Lock()
	pendingAfter := len(stream.PendingCheckpointBlobWrites)
	confirmedAfter := len(stream.ConfirmedCheckpointBlobs)
	stream.mu.Unlock()
	if pendingAfter != 0 || confirmedAfter != len(pendingIDs) {
		t.Fatalf("inline bookkeeping pending=%d confirmed=%d, want 0/%d", pendingAfter, confirmedAfter, len(pendingIDs))
	}

	// 收尾的 checkpoint publish 作为 actor 命令排队；手动执行后应发布 checkpoint。
	published := false
	for len(mailbox) > 0 {
		envelope := <-mailbox
		if err := service.handleStreamCommand(stream, envelope.command); err != nil {
			t.Fatalf("handleStreamCommand(%s) error = %v", envelope.command.Kind, err)
		}
		published = true
	}
	if !published {
		t.Fatal("no follow-up actor command queued for checkpoint publish")
	}
	checkpointCount := 0
	for _, event := range readCheckpointTestEvents(t, service, stream) {
		if event.Message.GetConversationCheckpointUpdate() != nil {
			checkpointCount++
		}
	}
	if checkpointCount != 1 {
		t.Fatalf("checkpoints after inline ACK = %d, want 1", checkpointCount)
	}
}

func TestCheckpointBlobTimeoutPublishesWhenAllBlobsConfirmed(t *testing.T) {
	service, stream, projection := testCheckpointBlobProjection(t)
	if err := service.queueCheckpointProjection(stream, projection, nil); err != nil {
		t.Fatalf("queueCheckpointProjection() error = %v", err)
	}
	// 内联路径已确认全部 blob，但 publish 命令还没被 actor 处理时超时先到：
	// 超时处理必须补发 checkpoint，而不是把 turn 判失败。
	stream.mu.Lock()
	for requestID, key := range stream.PendingCheckpointBlobWrites {
		stream.ConfirmedCheckpointBlobs[key] = struct{}{}
		delete(stream.PendingCheckpointBlobWrites, requestID)
	}
	stream.mu.Unlock()

	if err := service.handleCheckpointBlobTimeout(stream); err != nil {
		t.Fatalf("handleCheckpointBlobTimeout() error = %v", err)
	}
	checkpointCount := 0
	for _, event := range readCheckpointTestEvents(t, service, stream) {
		if event.Message.GetConversationCheckpointUpdate() != nil {
			checkpointCount++
		}
	}
	if checkpointCount != 1 {
		t.Fatalf("checkpoints after timeout with confirmed blobs = %d, want 1", checkpointCount)
	}
}

func TestCancelSupersededActorsDoesNotHangOnWedgedActor(t *testing.T) {
	service := newBidiDispatchTestService(t)
	service.supersededCancelTimeoutOverride = 200 * time.Millisecond
	other, err := service.broker.OpenStream(
		"req-old", "conversation-shared", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	mailbox, _ := wedgeStreamActor(other, 128)

	done := make(chan struct{})
	go func() {
		service.cancelOtherConversationActors("conversation-shared", "req-new", "[canceled] superseded", streamEpoch(other)+1)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancelOtherConversationActors hung on a wedged actor")
	}

	// 超时只是不再同步等待；cancel 命令仍必须已入队，等 actor 恢复后执行。
	select {
	case envelope := <-mailbox:
		if envelope.command.Kind != streamCommandCancel {
			t.Fatalf("queued kind = %s, want cancel", envelope.command.Kind)
		}
	default:
		t.Fatal("cancel command was not queued to the wedged actor")
	}
}

func TestActorExitDrainsAbandonedCommands(t *testing.T) {
	service := newBidiDispatchTestService(t)
	stream, err := service.broker.OpenStream(
		"req-drain", "conversation-drain", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	stream.mu.Lock()
	stream.Status = StreamStatusCanceled
	stream.mu.Unlock()

	mailbox := make(chan streamCommandEnvelope, 8)
	done := make(chan struct{})
	// 第一条 no-op 命令处理完后，actor 因 terminal 状态退出；
	// 排在后面的两条已 ack 命令必须收到 interrupted，而不是静默蒸发。
	mailbox <- streamCommandEnvelope{command: streamCommand{
		Kind:  streamCommandTimerFired,
		Timer: &streamTimerEvent{Key: "missing", Token: 99},
	}}
	asyncErr := make(chan error, 1)
	mailbox <- streamCommandEnvelope{
		command: streamCommand{Kind: streamCommandRun},
		onError: func(err error) { asyncErr <- err },
	}
	waitResult := make(chan error, 1)
	mailbox <- streamCommandEnvelope{command: streamCommand{Kind: streamCommandCancel}, result: waitResult}

	service.runStreamActor(stream, mailbox, done)

	select {
	case <-done:
	default:
		t.Fatal("done channel not closed after actor exit")
	}
	select {
	case err := <-asyncErr:
		if !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("abandoned async command error = %v, want interrupted", err)
		}
	default:
		t.Fatal("abandoned async command's onError was not invoked")
	}
	select {
	case err := <-waitResult:
		if !errors.Is(err, errProviderLoopInterrupted) {
			t.Fatalf("abandoned wait command error = %v, want interrupted", err)
		}
	default:
		t.Fatal("abandoned wait command's result was not delivered")
	}
}

// 「run 落在已死 actor 上」的端到端构造已被 stream 复活修复消解：
// OpenStream 复用会摘除死通道、ensureStreamActor 会重新拉起 actor，
// 见 stream_revive_test.go。「未入队失败不推进 seqno」的契约由
// TestBidiAppendMailboxSaturatedReturnsRetriableAndKeepsSeq 与 Abort 单测承载。

func TestAsyncInboundIntentFailurePolicy(t *testing.T) {
	service := newBidiDispatchTestService(t)
	stream, err := service.broker.OpenStream(
		"req-policy", "conversation-policy", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}

	// 非 run 类 intent 的异步错误只记录，不能把整个 turn 判死。
	service.asyncInboundIntentFailure(stream, InboundIntent{Kind: "exec_result", RequestID: "req-policy"})(errors.New("boom"))
	stream.mu.Lock()
	statusAfterExec := stream.Status
	stream.mu.Unlock()
	if isTerminalStreamStatus(statusAfterExec) {
		t.Fatalf("exec_result async failure terminated stream: status=%s", statusAfterExec)
	}

	// run 起不来必须让用户在流上看到失败。
	service.asyncInboundIntentFailure(stream, InboundIntent{Kind: "run", RequestID: "req-policy"})(errors.New("boom"))
	stream.mu.Lock()
	statusAfterRun := stream.Status
	stream.mu.Unlock()
	if statusAfterRun != StreamStatusFailed {
		t.Fatalf("run async failure status = %s, want failed", statusAfterRun)
	}
}

func bidiAppendBinaryRequest(t *testing.T, requestID string, seqno int64, message *agentv1.AgentClientMessage) *connect.Request[aiserverv1.BidiAppendRequest] {
	t.Helper()
	payload, err := proto.Marshal(message)
	if err != nil {
		t.Fatalf("marshal client message: %v", err)
	}
	return connect.NewRequest(&aiserverv1.BidiAppendRequest{
		DataBinary:  payload,
		RequestId:   &aiserverv1.BidiRequestId{RequestId: requestID},
		AppendSeqno: seqno,
	})
}

func TestBidiAppendAcceptsGrokBuildBinaryAndLegacyHexInSameStream(t *testing.T) {
	service := newBidiDispatchTestService(t)
	stream, err := service.broker.OpenStream(
		"req-dual", "conversation-dual", 1, "default", "default",
		agentv1.AgentMode_AGENT_MODE_AGENT, "hello",
	)
	if err != nil {
		t.Fatalf("OpenStream() error = %v", err)
	}
	mailbox, _ := wedgeStreamActor(stream, 128)

	// seq 1 走 Grok Build (3.33+) 默认的 data_binary 载荷，seq 2 走旧版 Cursor 的 hex data 载荷。
	if err := callBidiAppend(t, service, bidiAppendBinaryRequest(t, "req-dual", 1, execResultClientMessage())); err != nil {
		t.Fatalf("binary seq 1 ack error = %v", err)
	}
	if err := callBidiAppend(t, service, bidiAppendRequest(t, "req-dual", 2, execResultClientMessage())); err != nil {
		t.Fatalf("hex seq 2 ack error = %v", err)
	}

	if got := len(mailbox); got != 2 {
		t.Fatalf("mailbox depth = %d, want 2 queued commands", got)
	}
	first := <-mailbox
	second := <-mailbox
	if first.command.Kind != streamCommandExecResult || second.command.Kind != streamCommandExecResult {
		t.Fatalf("queued kinds = %s, %s; want exec_result for both binary and hex", first.command.Kind, second.command.Kind)
	}

	// 非法 data_binary 必须返回 InvalidArgument（不静默吞掉）。
	badReq := connect.NewRequest(&aiserverv1.BidiAppendRequest{
		DataBinary:  []byte{0xff, 0xff, 0xff},
		RequestId:   &aiserverv1.BidiRequestId{RequestId: "req-dual"},
		AppendSeqno: 3,
	})
	if err := callBidiAppend(t, service, badReq); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("invalid binary payload error = %v, want CodeInvalidArgument", err)
	}
}
