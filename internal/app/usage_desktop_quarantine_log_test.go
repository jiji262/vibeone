package app

import (
	"strings"
	"testing"

	"cursor/internal/usage/realtime"
)

// 组名来自磁盘文件名,和 schema 一样由外来内容决定(Unix 文件名可以含换行与控制字符),
// 两条日志的口径必须一致:先限长、再 %q 转义,不能有一条裸着写进 app.log。
func TestQuarantineLogLinesEscapeEveryUserControlledField(t *testing.T) {
	injected := "schema-x\n用量捕获隔离外来 schema: spool=capture group=forged"
	lines := map[string]string{}
	for _, kind := range []string{realtime.QuarantineKindQuarantined, realtime.QuarantineKindEvicted,
		realtime.QuarantineKindRetained, realtime.QuarantineKindBlocked} {
		lines[kind] = desktopUsageQuarantineLogLine(realtime.QuarantineEvent{
			Spool: "capture", Group: injected, Schema: injected, Files: 2, Bytes: 4096, Kind: kind})
	}
	for name, line := range lines {
		if strings.ContainsAny(line, "\n\r") {
			t.Fatalf("%s line must not carry raw newlines: %q", name, line)
		}
		if strings.Contains(line, "forged") && !strings.Contains(line, `\n`) {
			t.Fatalf("%s line must escape the injected group: %q", name, line)
		}
	}
}

// 超长字段必须被裁掉:隔离组名与 schema 都可能很长,app.log 不能被单条事件撑爆。
func TestQuarantineLogLineTruncatesLongFields(t *testing.T) {
	long := strings.Repeat("g", 4096)
	line := desktopUsageQuarantineLogLine(realtime.QuarantineEvent{
		Spool: "capture", Group: long, Bytes: 1, Kind: realtime.QuarantineKindEvicted})
	if len(line) > 256 {
		t.Fatalf("log line = %d bytes, want it truncated", len(line))
	}
}

// 淘汰跑完仍超上限、以及淘汰被权限拒掉,都是「数据留着、没人察觉」的状态,
// 必须各自与普通淘汰区分开并写成告警(spec §4.1)。
func TestQuarantineLogLineWarnsOnEveryRetainingOutcome(t *testing.T) {
	line := func(kind string) string {
		return desktopUsageQuarantineLogLine(realtime.QuarantineEvent{
			Spool: "capture", Group: "schema-keep", Bytes: 200 << 20, Kind: kind})
	}
	evicted := line(realtime.QuarantineKindEvicted)
	for _, kind := range []string{realtime.QuarantineKindRetained, realtime.QuarantineKindBlocked} {
		warned := line(kind)
		if warned == evicted {
			t.Fatalf("%s must read differently from an eviction: %q", kind, warned)
		}
		if !strings.HasPrefix(warned, "警告") || !strings.Contains(warned, "209715200") {
			t.Fatalf("%s line must warn and name the size: %q", kind, warned)
		}
	}
}
