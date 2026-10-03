package app

import (
	"context"
	"strconv"
	"testing"
	"time"

	"cursor/internal/usage/realtime"
)

const benchDrainLimit = 3 * time.Minute

// BenchmarkRelayCaptureHotPath 对比 relay 在 observer=nil 与生产 observer 下的每请求代价。
// 普通 go test 不会运行;所有写盘都落在临时 HOME。
//
//	go test -run '^$' -bench BenchmarkRelayCaptureHotPath -benchmem -count=3 -timeout 60m ./internal/app/
//
// 口径:
//   - ns/op、allocs/op、B/op:客户端经 loopback HTTP 打 relay 到收完响应的墙钟;内存统计是进程级
//     (含 httptest 上游、relay 服务端、以及计时期间并发运行的 relay worker 编码分配)。
//   - SubmitDurable 在后台 worker 上串行执行,不在请求 goroutine 里。因此另报:
//     durable-ns/op = (计时循环 + 计时停止后等队列排空) / N,即「所有已接收 envelope 落盘」的端到端成本;
//     drain-ms = 排空耗时;envelopes/op、persisted/op、dropped-queue-full/op、dropped-other/op。
//   - 无消费者(不启动 usage runtime),与 relay 热路径解耦;1MB 档会撞 128MiB 追加上限,
//     之后 worker 走 capture_irrecoverable 丢弃,这是被测系统在无 ack 时的真实行为。
func BenchmarkRelayCaptureHotPath(b *testing.B) {
	isolateProbeHome(b)
	guardRealData(b)
	for _, size := range []int{1 << 10, 100 << 10, 1 << 20} {
		for _, mode := range []string{"nil", "production"} {
			name := "observer=" + mode + "/body=" + benchSizeLabel(size)
			b.Run(name, func(b *testing.B) { benchRelayForward(b, size, mode == "production") })
		}
	}
}

func benchSizeLabel(size int) string {
	if size >= 1<<20 {
		return strconv.Itoa(size>>20) + "MB"
	}
	return strconv.Itoa(size>>10) + "KB"
}

func benchRelayForward(b *testing.B, size int, withObserver bool) {
	isolateProbeHome(b)
	ctx := context.Background()
	upstream := newProbeUpstream(b)
	probe := startProbeRelay(b, ctx, upstream.URL, withObserver)
	body := buildProbeBody(size, false)
	if response, err := probe.post(ctx, body, false, "bench-warmup"); err != nil || response.status != 200 {
		b.Fatalf("warmup: status=%d err=%v", response.status, err)
	}
	if withObserver {
		if _, ok := waitQueueDrained(probe.queue, benchDrainLimit); !ok {
			b.Fatalf("warmup drain timed out")
		}
	}
	gapsBefore, persistedBefore := map[string]uint64{}, int64(0)
	if withObserver {
		gapsBefore, persistedBefore = benchGapTotals(probe.queue), benchPersistedCount(b)
	}
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	loopStarted := time.Now()
	for index := 0; index < b.N; index++ {
		response, err := probe.post(ctx, body, false, "bench-"+strconv.Itoa(index))
		if err != nil || response.status != 200 {
			b.Fatalf("iteration %d: status=%d err=%v", index, response.status, err)
		}
	}
	loop := time.Since(loopStarted)
	b.StopTimer()
	if withObserver {
		reportDurableCost(b, probe, loop, gapsBefore, persistedBefore)
	}
}

func reportDurableCost(b *testing.B, probe *probeRelay, loop time.Duration, gapsBefore map[string]uint64, persistedBefore int64) {
	b.Helper()
	pendingAtStop := probe.queue.PendingCount()
	drain, ok := waitQueueDrained(probe.queue, benchDrainLimit)
	gaps := benchGapTotals(probe.queue)
	queueFull := gaps["relay_queue_full"] - gapsBefore["relay_queue_full"]
	var other uint64
	for reason, count := range gaps {
		if reason != "relay_queue_full" {
			other += count - gapsBefore[reason]
		}
	}
	persisted := benchPersistedCount(b) - persistedBefore
	n := float64(b.N)
	b.ReportMetric(float64((loop+drain).Nanoseconds())/n, "durable-ns/op")
	b.ReportMetric(float64(drain.Milliseconds()), "drain-ms")
	b.ReportMetric(float64(uint64(persisted)+queueFull+other)/n, "envelopes/op")
	b.ReportMetric(float64(persisted)/n, "persisted/op")
	b.ReportMetric(float64(queueFull)/n, "dropped-queue-full/op")
	b.ReportMetric(float64(other)/n, "dropped-other/op")
	b.Logf("BENCH N=%d loop=%s pendingAtStop=%d drain=%s drained=%v persisted=%d queueFull=%d other=%d gaps=%v",
		b.N, loop, pendingAtStop, drain, ok, persisted, queueFull, other, gaps)
}

func benchGapTotals(queue *realtime.RelayQueue) map[string]uint64 {
	totals := map[string]uint64{}
	for _, gap := range queue.IrrecoverableGaps() {
		totals[gap.Reason] += gap.SequenceEnd - gap.SequenceStart + 1
	}
	return totals
}

// benchPersistedCount 打开一个新实例读 PendingCount;无 ack 时 staleBytes=0,不触发 compaction。
func benchPersistedCount(b *testing.B) int64 {
	b.Helper()
	spool, err := realtime.OpenCaptureSpool()
	if err != nil {
		b.Logf("BENCH OpenCaptureSpool(count): %v", err)
		return -1
	}
	defer func() { _ = spool.Close() }()
	count, err := spool.PendingCount()
	if err != nil {
		b.Logf("BENCH PendingCount: %v", err)
		return -1
	}
	return count
}
