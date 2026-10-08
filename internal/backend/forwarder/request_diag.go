package forwarder

import (
	"strings"
	"time"

	"cursor/internal/reqdiag"
)

// recordRequestDiag 把一次 provider 调用的摘要交给 reqdiag。只做内存 O(1) 记录与非阻塞
// 投递,不写盘、不等锁,不改变适配器 goroutine 的任何控制流与超时(BidiAppend 预算链)。
// Cursor 侧没有 Provider.ID,只记渠道 ID,界面经配置投影反查 Provider。
func (recorder *artifactRecorder) recordRequestDiag(requestID string, session artifactSession, payload map[string]any) {
	if recorder == nil || recorder.diag == nil {
		return
	}
	prefix := session.requestPrefix
	summary := reqdiag.Summary{
		At:        readTimeValue(payload["started_at"]),
		Client:    reqdiag.ClientCursor,
		Route:     strings.TrimSpace(prefix.Endpoint),
		RequestID: strings.TrimSpace(requestID),
		ChannelID: strings.TrimSpace(prefix.ResolvedChannelID),
		Model:     firstNonEmpty(readStringValue(payload["model"]), prefix.Model),
		Status:    int(readInt64Value(payload["http_status"])),
		Class:     reqdiag.Class(readStringValue(payload["failure_class"])),
		TTFBMs:    readInt64Value(payload["ttft_ms"]),
		TotalMs:   readInt64Value(payload["duration_ms"]),
		Stream:    true,
		Error:     readStringValue(payload["error"]),
	}
	if summary.Class == "" {
		summary.Class = reqdiag.ClassUnknown
	}
	if summary.At.IsZero() {
		summary.At = time.Now().UTC()
	}
	summary.Origin = reqdiag.DefaultOrigin(summary.Class)
	recorder.diag.Record(summary)
}
