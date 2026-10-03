package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cursor/internal/appdata"
	"cursor/internal/usage/realtime"
)

// 这里读的全部是探针自己在临时 HOME 下产生的文件。

type markerCounts struct {
	plainBody   int // 明文标记串(payload 未 base64 时才会命中)
	base64Body  int // 三种 base64 对齐方式下的标记周期串
	upstreamKey int // 真实上游 key(假值)明文出现次数
	clientKey   int // 客户端占位 key(假值)明文出现次数
}

func (counts markerCounts) add(other markerCounts) markerCounts {
	return markerCounts{counts.plainBody + other.plainBody, counts.base64Body + other.base64Body,
		counts.upstreamKey + other.upstreamKey, counts.clientKey + other.clientKey}
}

func (counts markerCounts) any() bool { return counts != markerCounts{} }

// base64MarkerNeedles:标记长度是 3 的倍数,任一对齐下连续标记的 base64 都是
// 某个旋转版本的固定 28 字符周期串;三种旋转求和即覆盖 payload 任意起始偏移。
func base64MarkerNeedles() [][]byte {
	doubled := probeBodyMarker + probeBodyMarker
	needles := make([][]byte, 0, 3)
	for shift := range 3 {
		chunk := doubled[shift : shift+len(probeBodyMarker)]
		needles = append(needles, []byte(base64.StdEncoding.EncodeToString([]byte(chunk))))
	}
	return needles
}

func countMarkers(data []byte) markerCounts {
	counts := markerCounts{
		plainBody:   bytes.Count(data, []byte(probeBodyMarker)),
		upstreamKey: bytes.Count(data, []byte(probeUpstreamKey)),
		clientKey:   bytes.Count(data, []byte(probeClientKey)),
	}
	for _, needle := range base64MarkerNeedles() {
		counts.base64Body += bytes.Count(data, needle)
	}
	return counts
}

type spoolMeasurement struct {
	totalBytes int64
	files      map[string]int64
	walFiles   int
	wal        markerCounts
	state      markerCounts
}

func measureSpool(tb testing.TB) spoolMeasurement {
	tb.Helper()
	root := appdata.UsageCaptureSpoolRootPath()
	total, files := dirTotalBytes(root)
	measurement := spoolMeasurement{totalBytes: total, files: files}
	for name := range files {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			tb.Fatalf("read probe spool file %s: %v", name, err)
		}
		switch filepath.Ext(name) {
		case ".wal":
			measurement.walFiles++
			measurement.wal = measurement.wal.add(countMarkers(data))
		case ".state":
			measurement.state = measurement.state.add(countMarkers(data))
		}
	}
	return measurement
}

func logSpool(tb testing.TB, phase string) spoolMeasurement {
	tb.Helper()
	m := measureSpool(tb)
	tb.Logf("PROBE spool phase=%s totalBytes=%d walFiles=%d files=%v", phase, m.totalBytes, m.walFiles, sortedSizes(m.files))
	tb.Logf("PROBE spool phase=%s wal{plainMarker=%d base64Marker=%d upstreamKey=%d clientKey=%d} state{plainMarker=%d base64Marker=%d upstreamKey=%d clientKey=%d}",
		phase, m.wal.plainBody, m.wal.base64Body, m.wal.upstreamKey, m.wal.clientKey,
		m.state.plainBody, m.state.base64Body, m.state.upstreamKey, m.state.clientKey)
	return m
}

func sortedSizes(files map[string]int64) []string {
	out := make([]string, 0, len(files))
	for _, name := range slices.Sorted(maps.Keys(files)) {
		out = append(out, name+"="+formatInt(files[name]))
	}
	return out
}

type kindSummary struct {
	count, payloadBytes, recordBytes, bodyMarkers, withUpstreamKey, withClientKey, records int
	headerKeys                                                                             map[string]struct{}
}

type spoolInspection struct {
	kinds       map[string]*kindSummary
	pending     int64
	maxSequence uint64
}

// inspectSpool 用生产 OpenCaptureSpool 打开一个新实例做 Replay(不 ack)并统计。
// 未 ack 时 staleBytes=0,打开实例不会触发 compaction。
func inspectSpool(tb testing.TB, ctx context.Context) spoolInspection {
	tb.Helper()
	spool, err := realtime.OpenCaptureSpool()
	if err != nil {
		tb.Fatalf("OpenCaptureSpool(inspect): %v", err)
	}
	defer func() { _ = spool.Close() }()
	result := spoolInspection{kinds: map[string]*kindSummary{}}
	err = spool.Replay(ctx, func(_ context.Context, envelope realtime.CaptureEnvelope) error {
		summary := result.kinds[envelope.Source+"/"+envelope.Kind]
		if summary == nil {
			summary = &kindSummary{headerKeys: map[string]struct{}{}}
			result.kinds[envelope.Source+"/"+envelope.Kind] = summary
		}
		summary.add(envelope)
		result.maxSequence = max(result.maxSequence, envelope.Sequence)
		return nil
	})
	if err != nil {
		tb.Fatalf("spool replay(inspect): %v", err)
	}
	result.pending, _ = spool.PendingCount()
	return result
}

func (summary *kindSummary) add(envelope realtime.CaptureEnvelope) {
	summary.count++
	summary.payloadBytes += len(envelope.Payload)
	// 近似单条 WAL 记录体积:与 encodeCaptureRecord 同结构的 json.Marshal(CRC 位数差异 <10 字节,
	// 另有 frame 头尾 8 字节与 schema 外壳约 45 字节未计入)。
	if encoded, err := json.Marshal(realtime.CaptureRecord{Envelope: envelope}); err == nil {
		summary.recordBytes += len(encoded)
	}
	summary.bodyMarkers += bytes.Count(envelope.Payload, []byte(probeBodyMarker))
	summary.records += len(envelope.Records)
	headerText := strings.Join(flattenHeaders(envelope), "\n")
	if strings.Contains(headerText, probeUpstreamKey) {
		summary.withUpstreamKey++
	}
	if strings.Contains(headerText, probeClientKey) {
		summary.withClientKey++
	}
	for key := range envelope.Headers {
		summary.headerKeys[key] = struct{}{}
	}
}

func flattenHeaders(envelope realtime.CaptureEnvelope) []string {
	values := []string{}
	for key, list := range envelope.Headers {
		values = append(values, key+": "+strings.Join(list, ","))
	}
	return values
}

func logInspection(tb testing.TB, phase string, inspection spoolInspection) {
	tb.Helper()
	tb.Logf("PROBE inspect phase=%s pending=%d maxSequence=%d kinds=%d", phase, inspection.pending, inspection.maxSequence, len(inspection.kinds))
	for _, kind := range slices.Sorted(maps.Keys(inspection.kinds)) {
		s := inspection.kinds[kind]
		tb.Logf("PROBE inspect kind=%s count=%d payloadBytes=%d approxRecordBytes=%d bodyMarkersInPayload=%d withUpstreamKeyHeader=%d withClientKeyHeader=%d semanticRecords=%d headerKeys=%v",
			kind, s.count, s.payloadBytes, s.recordBytes, s.bodyMarkers, s.withUpstreamKey, s.withClientKey, s.records, slices.Sorted(maps.Keys(s.headerKeys)))
	}
}

// scanHomeForMarkers 遍历临时 HOME,记录哪些文件仍含标记(facts-only 应只剩 spool)。
func scanHomeForMarkers(tb testing.TB, home string) {
	tb.Helper()
	var total markerCounts
	_ = filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		counts := countMarkers(data)
		relative, _ := filepath.Rel(home, path)
		if counts.any() {
			tb.Logf("PROBE home-scan file=%s bytes=%d plainMarker=%d base64Marker=%d upstreamKey=%d clientKey=%d",
				relative, len(data), counts.plainBody, counts.base64Body, counts.upstreamKey, counts.clientKey)
		}
		total = total.add(counts)
		return nil
	})
	usageTotal, usageFiles := dirTotalBytes(appdata.UsageDataRootPath())
	tb.Logf("PROBE home-scan total plainMarker=%d base64Marker=%d upstreamKey=%d clientKey=%d usageDataBytes=%d usageFiles=%v",
		total.plainBody, total.base64Body, total.upstreamKey, total.clientKey, usageTotal, sortedSizes(usageFiles))
}

// watchSpoolFiles 每 10ms 列一次探针 spool 目录(只看文件名与大小),文件集合变化时记一行,
// 用于定位 ack 期间 segment 何时被改写 / 删除。返回的 stop 会等采样 goroutine 退出。
func watchSpoolFiles(tb testing.TB, phase string) (stop func()) {
	tb.Helper()
	root := appdata.UsageCaptureSpoolRootPath()
	done, exited := make(chan struct{}), make(chan struct{})
	started := time.Now()
	go func() {
		defer close(exited)
		last := ""
		for {
			entries, _ := os.ReadDir(root)
			names := make([]string, 0, len(entries))
			for _, entry := range entries {
				if strings.HasSuffix(entry.Name(), ".wal") || strings.HasSuffix(entry.Name(), ".state") {
					info, _ := entry.Info()
					if info != nil {
						names = append(names, entry.Name()+"="+formatInt(info.Size()))
					}
				}
			}
			if current := strings.Join(names, ","); current != last {
				tb.Logf("PROBE watch phase=%s t=+%s files=[%s]", phase, time.Since(started).Round(time.Millisecond), current)
				last = current
			}
			select {
			case <-done:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	return func() { close(done); <-exited }
}

// logProbeAppLogIssues 输出临时 HOME 下 app.log 的 ERR/WRN 行(探针自己的日志)。
func logProbeAppLogIssues(tb testing.TB) {
	tb.Helper()
	data, err := os.ReadFile(filepath.Join(appdata.LogsRootPath(), "app.log"))
	if err != nil {
		tb.Logf("PROBE temp app.log unreadable: %v", err)
		return
	}
	lines := strings.Split(string(data), "\n")
	tb.Logf("PROBE temp app.log lines=%d", len(lines))
	for _, line := range lines {
		if strings.Contains(line, "ERR") || strings.Contains(line, "WRN") || strings.Contains(line, "失败") {
			tb.Logf("PROBE temp app.log: %s", line)
		}
	}
}
