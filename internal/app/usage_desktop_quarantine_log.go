package app

import (
	"fmt"

	"cursor/internal/logger"
	"cursor/internal/usage/realtime"
)

// desktopUsageQuarantineLogLimit 限制写进 app.log 的外来字段长度。
// event.Schema 来自外来文件的首帧 JSON,内容任意、上界是整份隔离文件(最大 256MiB);
// event.Group 来自磁盘上的隔离文件名,Unix 文件名同样可以含换行与控制字符——
// app.log 是本仓唯一的线上诊断载体,原样写入等于 log injection(换行/控制字符)
// 加日志爆量,两者必须先限长再 %q 转义,不能只防住其中一个。
const desktopUsageQuarantineLogLimit = 64

// registerDesktopUsageQuarantineLogging 把 WAL 隔离/淘汰事件接进 app.log。只应在
// 导出构造器 NewDesktopUsage 里调用一次:realtime.SetQuarantineObserver 背后是单个
// 可覆盖的包级变量,重复调用不会累积旧的观察者,但内部测试路径不应触碰这个全局状态。
func registerDesktopUsageQuarantineLogging() {
	realtime.SetQuarantineObserver(func(event realtime.QuarantineEvent) {
		logger.Infof("%s", desktopUsageQuarantineLogLine(event))
	})
}

// desktopUsageQuarantineLogLine 渲染一条隔离事件。retained(仍超上限)与 blocked
// (权限删不掉)都是「数据留着、没人察觉」的状态,按 spec §4.1 必须各留一条可见告警。
func desktopUsageQuarantineLogLine(event realtime.QuarantineEvent) string {
	group := truncateForLog(event.Group, desktopUsageQuarantineLogLimit)
	switch event.Kind {
	case realtime.QuarantineKindRetained:
		return fmt.Sprintf("警告: 用量捕获隔离区仍超出上限,保留不删: spool=%s group=%q bytes=%d",
			event.Spool, group, event.Bytes)
	case realtime.QuarantineKindBlocked:
		return fmt.Sprintf("警告: 用量捕获隔离区淘汰被拒(无权限),保留不删: spool=%s group=%q files=%d bytes=%d",
			event.Spool, group, event.Files, event.Bytes)
	case realtime.QuarantineKindEvicted:
		return fmt.Sprintf("用量捕获隔离区淘汰: spool=%s group=%q files=%d bytes=%d",
			event.Spool, group, event.Files, event.Bytes)
	}
	return fmt.Sprintf("用量捕获隔离外来 schema: spool=%s group=%q schema=%q files=%d",
		event.Spool, group, truncateForLog(event.Schema, desktopUsageQuarantineLogLimit), event.Files)
}

// truncateForLog 把可能任意长、任意内容(含换行/控制字符)的外来字符串裁到 limit 个
// 字符以内,交给调用方用 %q 转义输出。先按字节粗剪,避免对整份隔离文件内容做 rune 解码。
func truncateForLog(value string, limit int) string {
	if limit <= 0 || value == "" {
		return ""
	}
	const byteGuard = 4 * 1024
	if len(value) > byteGuard {
		value = value[:byteGuard]
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}
