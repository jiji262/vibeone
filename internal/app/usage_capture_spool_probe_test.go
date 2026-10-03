package app

import (
	"context"
	"os"
	"testing"
	"time"

	"cursor/internal/usage"
	"cursor/internal/usage/realtime"
)

const (
	probeBodyBytes     = 1 << 20
	probeDrainLimit    = 90 * time.Second
	probeConsumerLimit = 90 * time.Second
)

// TestProbeRelayCaptureSpoolRetention 是 env-gated 探针:测 relay 请求原文与认证头
// 在 capture spool 里的落盘、ack、compaction 全过程。只记录事实,只对隔离性硬断言。
//
// 启用:VIBEONE_PROBE_CAPTURE_SPOOL=1 go test -count=1 -timeout 4m -run TestProbeRelayCaptureSpoolRetention -v ./internal/app/
//
// -timeout 必须 < 5m:进程内运行时的 OrphanMonitor 5 分钟后会第一次调用 launchctl(按
// label 作用于真实 gui 域,不受 HOME 隔离)。
//
// 生产链路:NewDesktopUsage 默认依赖(PrepareRelayRealtime → RelayQueue → relay worker →
// OpenCaptureSpool)+ relay.NewHost + SetUsageObserver + 真实 loopback HTTP;消费者是
// startInProcessUsageRuntime(store.Open → RealtimeHook → Adapter → AckEnvelope)。
// 替身只有:httptest 假上游、临时配置管理器、newObserver 外层透传 spy。
func TestProbeRelayCaptureSpoolRetention(t *testing.T) {
	if os.Getenv(captureSpoolProbeEnv) != "1" {
		t.Skip("set " + captureSpoolProbeEnv + "=1 to run (writes only under a temp HOME)")
	}
	home := isolateProbeHome(t)
	guardRealData(t)
	t.Logf("PROBE tempHome=%s RetainRawEvidence=%v RelayCaptureEnabled=%v", home, usage.RetainRawEvidence, usage.RelayCaptureEnabled)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	upstream := newProbeUpstream(t)
	probe := startProbeRelay(t, ctx, upstream.URL, true)
	baseline := logSpool(t, "baseline")

	probeSendAndDrain(t, ctx, probe, false, "probe-json-1mib")
	afterJSON := logSpool(t, "after_submit_json")
	probeSendAndDrain(t, ctx, probe, true, "probe-sse-1mib")
	afterSubmit := logSpool(t, "after_submit_sse")
	t.Logf("PROBE growth json=%d sse=%d total=%d bodyBytes=%d ratio(total/2 bodies)=%.3f",
		afterJSON.totalBytes-baseline.totalBytes, afterSubmit.totalBytes-afterJSON.totalBytes,
		afterSubmit.totalBytes-baseline.totalBytes, probeBodyBytes,
		float64(afterSubmit.totalBytes-baseline.totalBytes)/float64(2*probeBodyBytes))
	logGaps(t, "after_submit", probe.queue)

	inspection := inspectSpool(t, ctx)
	logInspection(t, "before_ack", inspection)
	logSpool(t, "after_inspect_reopen")

	stopWatch := watchSpoolFiles(t, "consumer")
	probeRunConsumer(t, ctx, probe, inspection.maxSequence)
	stopWatch()
	logSpool(t, "after_ack")

	_ = probe.host.Stop(ctx)
	probe.shutdownDesktop(t)
	logSpool(t, "after_shutdown")

	reopened, err := realtime.OpenCaptureSpool()
	if err != nil {
		t.Fatalf("OpenCaptureSpool(reopen for compaction): %v", err)
	}
	pending, _ := reopened.PendingCount()
	_ = reopened.Close()
	t.Logf("PROBE reopen pending=%d (OpenCaptureSpool.initialize = next app start / gap sink open)", pending)
	logSpool(t, "after_reopen_compaction")
	scanHomeForMarkers(t, home)
	logProbeAppLogIssues(t)
}

func probeSendAndDrain(t *testing.T, ctx context.Context, probe *probeRelay, sse bool, requestID string) {
	t.Helper()
	body := buildProbeBody(probeBodyBytes, sse)
	response, err := probe.post(ctx, body, sse, requestID)
	if err != nil || response.status != 200 {
		t.Fatalf("relay POST sse=%v: status=%d err=%v", sse, response.status, err)
	}
	pendingAtReturn := probe.queue.PendingCount()
	drained, ok := waitQueueDrained(probe.queue, probeDrainLimit)
	t.Logf("PROBE request id=%s sse=%v bodyBytes=%d status=%d responseBytes=%d clientLatency=%s pendingAtReturn=%d drainAfterReturn=%s drained=%v",
		requestID, sse, len(body), response.status, response.bytes, response.duration, pendingAtReturn, drained, ok)
}

func logGaps(t *testing.T, phase string, queue *realtime.RelayQueue) {
	t.Helper()
	byReason := map[string]uint64{}
	for _, gap := range queue.IrrecoverableGaps() {
		byReason[gap.Reason] += gap.SequenceEnd - gap.SequenceStart + 1
	}
	t.Logf("PROBE gaps phase=%s envelopesByReason=%v", phase, byReason)
}

// probeRunConsumer 启动生产进程内运行时(与 BindUsageService 第一步相同),
// 轮询健康直到 ack 推进到最大序号且 backlog 归零。
func probeRunConsumer(t *testing.T, ctx context.Context, probe *probeRelay, maxSequence uint64) {
	t.Helper()
	started := time.Now()
	probe.desktop.usageRuntime.Start(ctx)
	runtime, err := probe.desktop.usageRuntime.Await(ctx)
	if err != nil {
		t.Logf("PROBE consumer unavailable after %s: %v (no ack possible)", time.Since(started), err)
		return
	}
	t.Logf("PROBE consumer ready after %s", time.Since(started))
	ackStarted := time.Now()
	var last usage.AgentHealth
	for time.Since(ackStarted) < probeConsumerLimit {
		health, err := runtime.Service().GetHealth(ctx)
		if err == nil {
			last = health.Agent
			if uint64(last.PersistedSequence) >= maxSequence && last.CaptureBacklog == 0 {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Logf("PROBE consumer ack wait=%s persistedSequence=%d maxSequence=%d captureBacklog=%d lastError=%q",
		time.Since(ackStarted), last.PersistedSequence, maxSequence, last.CaptureBacklog, last.LastError)
}
